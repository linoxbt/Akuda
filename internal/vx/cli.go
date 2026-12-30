package vx

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	dataMount    = "/var/lib/postgresql/data"
	startTimeout = time.Minute
	undoTimeout  = time.Minute
	shutdownTime = "180s"           // Postgres archives what is left before it ends
	callPatience = 30 * time.Second // init starts a service that ended again within that
	keptLogs     = 1 << 20          // bytes for each machine
	notFound     = 3                // vx's exit code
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

// The marks on what Akuda makes. Names need not be unique in virtax.
const (
	lineageLabel  = "akuda-lineage"
	databaseLabel = "akuda-db"
)

// Create makes the machine with a network, a secret store and two disks of its
// own, all with the machine's name and its lineage's mark. If a step fails it
// removes what has the mark: a vx command that failed may still have made it.
func (c *cli) Create(ctx context.Context, spec MachineSpec) (id string, err error) {
	if spec.Lineage == "" {
		return "", errors.New("the machine has no lineage")
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, c.Remove(ctx, spec.Lineage))
		}
	}()
	mark := []string{"--label", lineageLabel + "=" + spec.Lineage}
	create := func(stdin string, args ...string) (string, error) {
		return c.make(ctx, stdin, append(args, mark...)...)
	}

	var secrets strings.Builder
	for name, value := range spec.Secrets {
		if strings.ContainsAny(value, "\r\n") {
			return "", fmt.Errorf("the secret %s has more than one line", name)
		}
		fmt.Fprintf(&secrets, "%s=%s\n", name, value)
	}
	// On standard input: other users can read a command line.
	store, err := create(secrets.String(), "secret", "store", "create", "--name", spec.Name, "--env-file", "/dev/stdin")
	if err != nil {
		return "", err
	}
	network, err := create("", "network", "create", "--name", spec.Name)
	if err != nil {
		return "", err
	}
	boot, err := create("", "disk", "copy", c.bootDisk, "--name", spec.Name+"-boot")
	if err != nil {
		return "", err
	}
	data, err := create("", "disk", "create", spec.DataDisk, "--name", spec.Name+"-data")
	if err != nil {
		return "", err
	}
	for _, disk := range []string{boot, data} {
		if _, err := c.run(ctx, "", "disk", "wait", disk); err != nil {
			return "", err
		}
	}

	args := append([]string{"machine", "create", boot, "--name", spec.Name,
		"--cpus", strconv.Itoa(spec.CPUs), "--memory", spec.Memory,
		"--net", "eth0=" + network, "--egress", "eth0=none",
		"--block", "data=" + data + ":" + dataMount,
		"--env-from", store, "--env", "PGDATA=" + dataMount + "/pgdata",
	}, mark...)
	for name, value := range spec.Env {
		args = append(args, "--env", name+"="+value)
	}
	for name, config := range spec.Services {
		raw, err := json.Marshal(config)
		if err != nil {
			return "", err
		}
		args = append(args, "--service", name, "--config", name+"="+string(raw))
	}
	id, err = c.make(ctx, "", append(args, "--command", "akuda-entrypoint", "--", "postgres")...)
	if err != nil {
		return "", err
	}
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

// Fork captures a point of the machine, copies the point's disks and starts a
// machine from both. If a step fails it removes what it made. The point goes in
// any case, because the copy does not need it once it runs.
func (c *cli) Fork(ctx context.Context, spec ForkSpec) (id string, err error) {
	if spec.Mark == "" {
		return "", errors.New("the fork has no ID")
	}
	defer func() {
		if err != nil {
			err = errors.Join(err, c.Remove(ctx, spec.Mark))
		}
	}()
	mark := []string{"--label", lineageLabel + "=" + spec.Mark}
	create := func(args ...string) (string, error) { return c.make(ctx, "", append(args, mark...)...) }

	network, err := create("network", "create", "--name", spec.Name)
	if err != nil {
		return "", err
	}
	point, err := create("machine", "capture", spec.Of, "--name", spec.Name)
	if err != nil {
		return "", err
	}
	if _, err := c.run(ctx, "", "point", "wait", point); err != nil {
		return "", err
	}
	out, err := c.run(ctx, "", "point", "get", point, "--json")
	if err != nil {
		return "", err
	}
	disks, err := parsePoint(out)
	if err != nil {
		return "", err
	}
	copies := map[string]string{}
	for name, disk := range disks {
		if copies[name], err = create("disk", "copy", disk, "--name", spec.Name+"-"+name); err != nil {
			return "", err
		}
	}
	for _, disk := range copies {
		if _, err := c.run(ctx, "", "disk", "wait", disk); err != nil {
			return "", err
		}
	}
	id, err = create("machine", "create", copies["boot"], "--point", point, "--name", spec.Name,
		"--net", "eth0="+network, "--egress", "eth0=none", "--block", "data="+copies["data"]+":"+dataMount)
	if err != nil {
		return "", err
	}
	if err := c.waitForStart(ctx, id); err != nil {
		return "", err
	}
	// Its variables come from the secret store of the machine it was copied from.
	// It could not start again without that store, and does not need the key.
	args := []string{"machine", "env", id}
	for name, value := range spec.Env {
		args = append(args, "--env", name+"="+value)
	}
	if _, err := c.run(ctx, "", append(args, "--env", "PGDATA="+dataMount+"/pgdata")...); err != nil {
		return "", err
	}
	if err := c.remove(ctx, "point", "remove", point); err != nil {
		return "", err
	}
	return id, nil
}

// parsePoint reads a point's disks by name. A database machine has these two.
func parsePoint(printed []byte) (map[string]string, error) {
	var point struct {
		Disks []struct {
			Name string `json:"name"`
			Disk string `json:"disk"`
		} `json:"disks"`
	}
	if err := json.Unmarshal(printed, &point); err != nil {
		return nil, fmt.Errorf("vx point get: %w", err)
	}
	disks := map[string]string{}
	for _, d := range point.Disks {
		disks[d.Name] = d.Disk
	}
	if len(disks) != 2 || disks["boot"] == "" || disks["data"] == "" {
		return nil, errors.New("the machine does not have the two disks boot and data, so it is not a database machine")
	}
	return disks, nil
}

func (c *cli) Call(ctx context.Context, id, service, method string, request, answer any) error {
	in, err := json.Marshal(request)
	if err != nil {
		return err
	}
	var out []byte
	for end := time.Now().Add(callPatience); ; {
		out, err = c.run(ctx, string(in), "machine", "call", id, service, method)
		if err == nil {
			break
		}
		// vx has one exit code for a service that is not there, or not yet, and for
		// one that refused. Only the words tell them apart.
		if !strings.Contains(err.Error(), "does not answer") || time.Now().After(end) || ctx.Err() != nil {
			return err
		}
		time.Sleep(500 * time.Millisecond)
	}
	if err := json.Unmarshal(out, answer); err != nil {
		return fmt.Errorf("the answer of %s to %s: %w", service, method, err)
	}
	return nil
}

// Remove also works after ctx has ended, and says which things are left.
func (c *cli) Remove(ctx context.Context, lineage string) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), undoTimeout)
	defer cancel()
	machines, err := c.marked(ctx, lineageLabel, lineage, "machine")
	for _, id := range machines {
		c.run(ctx, "", "machine", "stop", id, "--wait") // fails if it has stopped
		err = errors.Join(err, c.remove(ctx, "machine", "remove", id))
	}
	// Only a fork or a drill has a port under its own ID.
	ports, listErr := c.marked(ctx, databaseLabel, lineage, "port")
	err = errors.Join(err, listErr)
	for _, id := range ports {
		err = errors.Join(err, c.remove(ctx, "port", "release", id))
	}
	for _, kind := range [][]string{{"point"}, {"disk"}, {"network"}, {"secret", "store"}} {
		ids, listErr := c.marked(ctx, lineageLabel, lineage, kind...)
		err = errors.Join(err, listErr)
		for _, id := range ids {
			err = errors.Join(err, c.remove(ctx, append(kind, "remove", id)...))
		}
	}
	if err != nil {
		return fmt.Errorf("could not clean up: %w", err)
	}
	return nil
}

func (c *cli) remove(ctx context.Context, command ...string) error {
	// A worker lets go of a disk a moment after its machine is gone.
	for try := 1; ; try++ {
		_, err := c.run(ctx, "", command...)
		if err == nil || try == 10 || ctx.Err() != nil {
			return err
		}
		time.Sleep(time.Second)
	}
}

// marked returns the IDs of the things of a kind that have the label.
func (c *cli) marked(ctx context.Context, label, value string, kind ...string) ([]string, error) {
	out, err := c.run(ctx, "", append(kind, "list", "--json")...)
	if err != nil {
		return nil, err
	}
	things, err := parseMarked(out, label, value)
	if err != nil {
		return nil, fmt.Errorf("vx %s list: %w", strings.Join(kind, " "), err)
	}
	var ids []string
	for _, raw := range things {
		var thing struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(raw, &thing); err != nil || thing.ID == "" {
			return nil, fmt.Errorf("vx %s list printed a thing without an ID", strings.Join(kind, " "))
		}
		ids = append(ids, thing.ID)
	}
	return ids, nil
}

// parseMarked picks the things with the label from what a list command prints:
// an object with one list in it. An empty value matches nothing.
func parseMarked(printed []byte, label, value string) ([]json.RawMessage, error) {
	var lists map[string]json.RawMessage
	if err := json.Unmarshal(printed, &lists); err != nil {
		return nil, err
	}
	var found []json.RawMessage
	n := 0
	for _, list := range lists {
		var things []json.RawMessage
		if json.Unmarshal(list, &things) != nil {
			continue
		}
		n++
		for _, raw := range things {
			var thing struct {
				Labels map[string]string `json:"labels"`
			}
			if err := json.Unmarshal(raw, &thing); err != nil {
				return nil, err
			}
			if value != "" && thing.Labels[label] == value {
				found = append(found, raw)
			}
		}
	}
	if n != 1 {
		return nil, fmt.Errorf("it printed %d lists, not one", n)
	}
	return found, nil
}

func (c *cli) FindPort(ctx context.Context, db string) (Port, error) {
	out, err := c.run(ctx, "", "port", "list", "--json")
	if err != nil {
		return Port{}, err
	}
	found, err := parseMarked(out, databaseLabel, db)
	if err != nil || len(found) == 0 {
		return Port{}, err
	}
	if len(found) > 1 {
		return Port{}, fmt.Errorf("%s has %d public ports", db, len(found))
	}
	return parsePort(found[0])
}

func parsePort(raw []byte) (Port, error) {
	var p Port
	if err := json.Unmarshal(raw, &p); err != nil || p.ID == "" || p.Address == "" || p.Port == 0 {
		return Port{}, errors.New("vx printed no public port")
	}
	return p, nil
}

func (c *cli) ReservePort(ctx context.Context, db, name string, from []string) (Port, error) {
	port, err := c.FindPort(ctx, db)
	if err != nil || port.ID != "" {
		return port, err
	}
	args := []string{"port", "allocate", "ports", "tcp", "--json", "--name", name, "--label", databaseLabel + "=" + db}
	for _, block := range from {
		args = append(args, "--from", block)
	}
	_, failed := c.run(ctx, "", args...)
	// Look also if it failed, because it may still have been allocated.
	if port, err = c.FindPort(ctx, db); err != nil || port.ID == "" {
		return Port{}, errors.Join(failed, err)
	}
	return port, nil
}

func (c *cli) OpenPort(ctx context.Context, db, name, machine string, from []string) (Port, error) {
	to := machine + ":eth0:5432"
	port, err := c.ReservePort(ctx, db, name, from)
	if err != nil {
		return Port{}, err
	}
	if !sameCallers(port.From, from) {
		args := []string{"port", "allow", port.ID}
		for _, block := range from {
			args = append(args, "--from", block)
		}
		if _, err := c.run(ctx, "", args...); err != nil {
			return Port{}, err
		}
		id := port.ID
		if port, err = c.FindPort(ctx, db); err != nil {
			return Port{}, err
		}
		if !sameCallers(port.From, from) {
			return Port{}, fmt.Errorf("port %s lets in %s and not %s, although virtax was told to change that", id, port.Callers(), Port{From: from}.Callers())
		}
	}
	if port.To == nil || port.To.Machine != machine {
		if _, err := c.run(ctx, "", "port", "route", port.ID, "--to", to); err != nil {
			return Port{}, err
		}
		if port, err = c.FindPort(ctx, db); err != nil {
			return Port{}, err
		}
		if port.To == nil || port.To.Machine != machine {
			return Port{}, fmt.Errorf("port %s does not lead to %s", port.ID, machine)
		}
	}
	return port, nil
}

// sameCallers compares two lists of address blocks. The order does not matter.
func sameCallers(a, b []string) bool {
	set := func(blocks []string) []string {
		var all []string
		for _, text := range blocks {
			if block, err := netip.ParsePrefix(text); err == nil {
				text = block.Masked().String()
			}
			all = append(all, text)
		}
		slices.Sort(all)
		return slices.Compact(all)
	}
	return slices.Equal(set(a), set(b))
}

// machineState is the part of vx machine get that Akuda uses.
type machineState struct {
	Phase string `json:"phase"`
	// Wanted is what the machine becomes. It is still running while it goes to sleep.
	Wanted string `json:"wanted"`
	Ended  *struct {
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
	if exit := (*exec.ExitError)(nil); errors.As(err, &exit) && exit.ExitCode() == notFound {
		return false, nil
	}
	return s.Phase == "running", err
}

func (c *cli) Alive(ctx context.Context, id string) (bool, error) {
	s, err := c.state(ctx, id)
	if exit := (*exec.ExitError)(nil); errors.As(err, &exit) && exit.ExitCode() == notFound {
		return false, nil
	}
	return s.Phase != "stopped" && s.Ended == nil, err
}

// phase is running only for a machine that also stays so. virtax takes a wake for one
// that goes to sleep, says that it is done, and the machine sleeps all the same.
func (s machineState) phase() string {
	if s.Phase == "running" && s.Wanted != "" && s.Wanted != "running" {
		return "to be " + s.Wanted
	}
	return s.Phase
}

func (c *cli) Phase(ctx context.Context, id string) (string, error) {
	s, err := c.state(ctx, id)
	if exit := (*exec.ExitError)(nil); errors.As(err, &exit) && exit.ExitCode() == notFound {
		return "", nil
	}
	if s.Ended != nil {
		return "stopped", err
	}
	return s.phase(), err
}

func (c *cli) Hibernate(ctx context.Context, id string) error {
	_, err := c.run(ctx, "", "machine", "hibernate", id, "--wait")
	return err
}

func (c *cli) Wake(ctx context.Context, id string) error {
	_, err := c.run(ctx, "", "machine", "wake", id, "--wait")
	return err
}

func (c *cli) Kill(ctx context.Context, id string) error {
	_, err := c.run(ctx, "", "machine", "stop", id, "--force", "--wait")
	return err
}

func (c *cli) Room(ctx context.Context) (Room, error) {
	nodes, err := c.run(ctx, "", "node", "list", "--json")
	if err != nil {
		return Room{}, err
	}
	machines, err := c.run(ctx, "", "machine", "list", "--json")
	if err != nil {
		return Room{}, err
	}
	return parseRoom(nodes, machines)
}

func parseRoom(nodes, machines []byte) (r Room, err error) {
	var n struct {
		Members []struct {
			Kind        string  `json:"kind"`
			Pool        int64   `json:"pool"`
			PoolFree    int64   `json:"poolFree"`
			MemoryTotal int64   `json:"memoryTotal"`
			Overcommit  float64 `json:"overcommit"`
		} `json:"members"`
	}
	var m struct {
		Machines []struct {
			Phase string `json:"phase"`
			Shape struct {
				Memory int64 `json:"memory"`
			} `json:"shape"`
		} `json:"machines"`
	}
	if err := errors.Join(json.Unmarshal(nodes, &n), json.Unmarshal(machines, &m)); err != nil {
		return r, fmt.Errorf("vx node list or machine list: %w", err)
	}
	for _, w := range n.Members {
		if w.Kind == "worker" {
			r.Pool += w.Pool
			r.PoolFree += w.PoolFree
			r.MemoryFree += int64(float64(w.MemoryTotal) * max(1, w.Overcommit))
		}
	}
	if r.Pool == 0 {
		return r, errors.New("vx node list shows no worker with a pool")
	}
	for _, x := range m.Machines {
		if x.Phase != "stopped" && x.Phase != "hibernated" {
			r.MemoryFree -= x.Shape.Memory
		}
	}
	return r, nil
}

func (c *cli) ReleasePort(ctx context.Context, db string) error {
	port, err := c.FindPort(ctx, db)
	if err != nil || port.ID == "" {
		return err
	}
	return c.remove(ctx, "port", "release", port.ID)
}

func (c *cli) Shutdown(ctx context.Context, id string) (string, error) {
	// Before the stop, because virtax keeps no log of a machine that has stopped.
	f, err := follow(id)
	if err != nil {
		return "", err
	}
	defer func() { f.cmd.Process.Kill(); <-f.done }()
	if _, err := c.run(ctx, "", "machine", "stop", id, "--grace", shutdownTime, "--wait"); err != nil {
		return "", err
	}
	if alive, err := c.Alive(ctx, id); err != nil || alive {
		return "", errors.Join(fmt.Errorf("machine %s has not stopped", id), err)
	}
	select {
	case <-f.done:
	case <-time.After(5 * time.Second):
	}
	return f.text(), nil
}

func (c *cli) Start(ctx context.Context, id string) error {
	_, err := c.run(ctx, "", "machine", "start", id, "--wait")
	return err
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
