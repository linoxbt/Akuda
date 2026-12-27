package vx

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	dataMount    = "/var/lib/postgresql/data"
	startTimeout = time.Minute
	undoTimeout  = time.Minute
	keptLogs     = 1 << 20 // bytes for each machine
)

// cli works with the virtax cluster that the vx command is signed in to.
type cli struct {
	bootDisk string // the disk with the Postgres image, which each machine gets a copy of

	mu   sync.Mutex
	logs map[string]*follower
}

// NewMachines makes machines in the virtax cluster in VIRTAX_API, with copies of
// the boot disk in AKUDA_PG_DISK.
func NewMachines() (Machines, error) {
	disk := os.Getenv("AKUDA_PG_DISK")
	if disk == "" {
		return nil, errors.New("AKUDA_PG_DISK is not set: it is the ID that deploy/postgres-disk.sh prints")
	}
	if _, err := exec.LookPath("vx"); err != nil {
		return nil, err
	}
	return &cli{bootDisk: disk, logs: map[string]*follower{}}, nil
}

// Create makes the machine with a network, a secret store and two disks of its
// own, all with the machine's name. If a step fails it removes them again.
func (c *cli) Create(ctx context.Context, spec MachineSpec) (id string, err error) {
	var undo [][]string
	made := func(id string, remove ...string) { undo = append(undo, append(remove, id)) }
	defer func() {
		if err != nil {
			err = errors.Join(err, c.undo(ctx, undo))
		}
	}()

	var secrets strings.Builder
	for name, value := range spec.Secrets {
		if strings.ContainsAny(value, "\r\n") {
			return "", fmt.Errorf("the secret %s has more than one line", name)
		}
		fmt.Fprintf(&secrets, "%s=%s\n", name, value)
	}
	// On standard input: other users can read a command line.
	store, err := c.make(ctx, secrets.String(), "secret", "store", "create", "--name", spec.Name, "--env-file", "/dev/stdin")
	if err != nil {
		return "", err
	}
	made(store, "secret", "store", "remove")
	network, err := c.make(ctx, "", "network", "create", "--name", spec.Name)
	if err != nil {
		return "", err
	}
	made(network, "network", "remove")
	boot, err := c.make(ctx, "", "disk", "copy", c.bootDisk, "--name", spec.Name+"-boot")
	if err != nil {
		return "", err
	}
	made(boot, "disk", "remove")
	data, err := c.make(ctx, "", "disk", "create", spec.DataDisk, "--name", spec.Name+"-data")
	if err != nil {
		return "", err
	}
	made(data, "disk", "remove")
	for _, disk := range []string{boot, data} {
		if _, err := c.run(ctx, "", "disk", "wait", disk); err != nil {
			return "", err
		}
	}

	args := []string{"machine", "create", boot, "--name", spec.Name,
		"--cpus", strconv.Itoa(spec.CPUs), "--memory", spec.Memory,
		"--net", "eth0=" + network, "--egress", "eth0=none",
		"--block", "data=" + data + ":" + dataMount,
		"--env-from", store, "--env", "PGDATA=" + dataMount + "/pgdata",
	}
	for name, value := range spec.Env {
		args = append(args, "--env", name+"="+value)
	}
	id, err = c.make(ctx, "", append(args, "--command", "akuda-entrypoint", "--", "postgres")...)
	if err != nil {
		return "", err
	}
	made(id, "machine", "remove")
	made(id, "machine", "stop", "--wait")
	if err := c.waitForStart(ctx, id); err != nil {
		return "", err
	}
	// From now on, because virtax keeps no log of a machine that has stopped. The
	// machine does nothing that can fail before it finds its record in the bucket,
	// which nobody can write before Create returns.
	f, err := follow(id)
	if err != nil {
		return "", err
	}
	c.mu.Lock()
	c.logs[id] = f
	c.mu.Unlock()
	return id, nil
}

// undo runs the commands, last one first, and says which things are left. It
// also works after ctx has ended.
func (c *cli) undo(ctx context.Context, commands [][]string) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), undoTimeout)
	defer cancel()
	var left error
	for i := len(commands) - 1; i >= 0; i-- {
		// A worker lets go of a disk a moment after its machine is gone.
		for try := 1; ; try++ {
			_, err := c.run(ctx, "", commands[i]...)
			if err == nil {
				break
			}
			if try == 10 || ctx.Err() != nil {
				left = errors.Join(left, fmt.Errorf("could not clean up: %w", err))
				break
			}
			time.Sleep(time.Second)
		}
	}
	return left
}

// machineState is the part of vx machine get that Akuda uses.
type machineState struct {
	Phase string `json:"phase"`
	Ended *struct {
		Code int `json:"code"`
	} `json:"ended"`
}

func (c *cli) state(ctx context.Context, id string) (machineState, error) {
	var s machineState
	out, err := c.run(ctx, "", "machine", "get", id, "--json")
	if err != nil {
		return s, err
	}
	if err := json.Unmarshal(out, &s); err != nil || s.Phase == "" {
		return s, fmt.Errorf("vx machine get printed no phase: %w", err)
	}
	return s, nil
}

func (c *cli) waitForStart(ctx context.Context, id string) error {
	ctx, cancel := context.WithTimeout(ctx, startTimeout)
	defer cancel()
	for {
		s, err := c.state(ctx, id)
		switch {
		case err != nil:
			return err
		case s.Phase == "running":
			return nil
		case s.Ended != nil:
			return fmt.Errorf("machine %s ended with code %d as it started", id, s.Ended.Code)
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("machine %s is %s and does not run: %w", id, s.Phase, ctx.Err())
		case <-time.After(200 * time.Millisecond):
		}
	}
}

func (c *cli) Running(ctx context.Context, id string) (bool, error) {
	s, err := c.state(ctx, id)
	return s.Phase == "running", err
}

func (c *cli) Exec(ctx context.Context, id, user string, command ...string) (string, int, error) {
	args := append([]string{"machine", "exec", id, "--json", "--user", user, "--"}, command...)
	out, err := c.run(ctx, "", args...)
	output, code, ended := parseExec(out)
	if !ended {
		if err == nil {
			err = errors.New("vx machine exec did not say how the command ended")
		}
		return output, 0, err
	}
	return output, code, nil
}

// parseExec reads what vx machine exec --json prints. Only its last object says
// that the command ran to its end: vx's own exit code 125 can also be the
// command's. What the command wrote to standard error comes first, because the
// order between the two streams is not known.
func parseExec(printed []byte) (output string, code int, ended bool) {
	var stdout, stderr bytes.Buffer
	for d := json.NewDecoder(bytes.NewReader(printed)); ; {
		var event struct {
			Output []byte `json:"output"`
			Errors []byte `json:"errors"`
			Exited *struct {
				Code *int `json:"code"`
			} `json:"exited"`
		}
		if d.Decode(&event) != nil {
			return stderr.String() + stdout.String(), code, ended
		}
		stdout.Write(event.Output)
		stderr.Write(event.Errors)
		if event.Exited != nil && event.Exited.Code != nil {
			code, ended = *event.Exited.Code, true
		}
	}
}

func (c *cli) Logs(ctx context.Context, id string, lines int) (string, error) {
	c.mu.Lock()
	f := c.logs[id]
	c.mu.Unlock()
	if f == nil {
		return "", fmt.Errorf("the log of machine %s was not followed", id)
	}
	// The end of the log can still be on its way when the machine has stopped.
	select {
	case <-f.done:
	case <-time.After(5 * time.Second):
	case <-ctx.Done():
	}
	all := strings.Split(strings.TrimRight(f.text(), "\n"), "\n")
	return strings.Join(all[max(0, len(all)-lines):], "\n"), nil
}

func (c *cli) Close() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for id, f := range c.logs {
		f.cmd.Process.Kill()
		<-f.done
		delete(c.logs, id)
	}
}

// follower keeps the end of a machine's log.
type follower struct {
	cmd  *exec.Cmd
	done chan struct{}

	mu   sync.Mutex
	kept []byte
}

func follow(id string) (*follower, error) {
	f := &follower{cmd: exec.Command("vx", "machine", "logs", id, "--follow"), done: make(chan struct{})}
	f.cmd.Stdout, f.cmd.Stderr = f, f
	if err := f.cmd.Start(); err != nil {
		return nil, err
	}
	go func() {
		f.cmd.Wait()
		close(f.done)
	}()
	return f, nil
}

func (f *follower) Write(p []byte) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.kept = append(f.kept, p...)
	if extra := len(f.kept) - keptLogs; extra > 0 {
		f.kept = append([]byte(nil), f.kept[extra:]...)
	}
	return len(p), nil
}

func (f *follower) text() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return string(f.kept)
}

// make runs a vx command that creates something and returns its ID.
func (c *cli) make(ctx context.Context, stdin string, args ...string) (string, error) {
	// Before the arguments of the machine's command, if there are any.
	out, err := c.run(ctx, stdin, append([]string{args[0], "--json"}, args[1:]...)...)
	if err != nil {
		return "", err
	}
	var made struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(out, &made); err != nil || made.ID == "" {
		return "", fmt.Errorf("vx %s printed no ID: %w", strings.Join(args[:2], " "), err)
	}
	return made.ID, nil
}

// run returns what vx printed, also if it failed. Its error quotes vx's message.
func (c *cli) run(ctx context.Context, stdin string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "vx", args...)
	cmd.Stdin = strings.NewReader(stdin)
	var out, message bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &message
	if err := cmd.Run(); err != nil {
		return out.Bytes(), fmt.Errorf("vx %s: %w: %s", strings.Join(args[:min(3, len(args))], " "), err, strings.TrimSpace(message.String()))
	}
	return out.Bytes(), nil
}
