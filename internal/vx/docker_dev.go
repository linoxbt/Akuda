//go:build dev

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
	"syscall"
)

// DockerMachines makes containers in place of virtax machines, and tells
// FakeCallers about them. Like FakeCallers it is only in dev builds. It shows
// that the steps work, and nothing about how virtax behaves.
type DockerMachines struct {
	Network  string `json:"network"`
	Subnet   string `json:"subnet"` // its first three numbers, such as 172.31.20
	Image    string `json:"image"`
	Callers  string `json:"callers"`   // the file that FakeCallers reads
	Prefix   string `json:"prefix"`    // of container names
	IDPrefix string `json:"id_prefix"` // of machine IDs
}

func (d DockerMachines) container(id string) string {
	return d.Prefix + strings.TrimPrefix(id, d.IDPrefix)
}

func (d DockerMachines) Create(ctx context.Context, spec MachineSpec) (string, error) {
	id := d.IDPrefix + spec.Name
	address, err := d.addCaller(id)
	if err != nil {
		return "", err
	}
	args := []string{"run", "-d", "--init", "--name", d.Prefix + spec.Name, "--network", d.Network, "--ip", address}
	cmd := exec.CommandContext(ctx, "docker")
	cmd.Env = os.Environ()
	for _, vars := range []map[string]string{spec.Env, spec.Secrets} {
		for name, value := range vars {
			args = append(args, "-e", name) // the value stays off the command line
			cmd.Env = append(cmd.Env, name+"="+value)
		}
	}
	cmd.Args = append(cmd.Args, append(args, d.Image)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		return "", fmt.Errorf("docker run: %w: %s", err, out)
	}
	return id, nil
}

// addCaller gives a machine an address before it starts. The address is one that
// no machine had before: Docker would hand out that of a container that has
// ended, and the new machine could then start with the old one's identity.
func (d DockerMachines) addCaller(id string) (string, error) {
	lock, err := os.Create(d.Callers + ".lock")
	if err != nil {
		return "", err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return "", err
	}
	raw, err := os.ReadFile(d.Callers)
	if err != nil {
		return "", err
	}
	callers := map[string]string{}
	if err := json.Unmarshal(raw, &callers); err != nil {
		return "", err
	}
	for host := 100; host < 255; host++ {
		address := fmt.Sprintf("%s.%d", d.Subnet, host)
		if callers[address] != "" {
			continue
		}
		callers[address] = id
		if raw, err = json.Marshal(callers); err != nil {
			return "", err
		}
		tmp := d.Callers + ".tmp"
		if err := os.WriteFile(tmp, raw, 0o644); err != nil {
			return "", err
		}
		return address, os.Rename(tmp, d.Callers)
	}
	return "", errors.New("no address is left")
}

func (d DockerMachines) Exec(ctx context.Context, id, user string, command ...string) (string, int, error) {
	cmd := exec.CommandContext(ctx, "docker", append([]string{"exec", "-u", user, d.container(id)}, command...)...)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	if exit := (*exec.ExitError)(nil); errors.As(err, &exit) {
		return out.String(), exit.ExitCode(), nil
	}
	return out.String(), 0, err
}

func (d DockerMachines) Running(ctx context.Context, id string) (bool, error) {
	out, err := d.docker(ctx, "inspect", "-f", "{{.State.Running}}", d.container(id))
	return out == "true", err
}

func (d DockerMachines) Alive(ctx context.Context, id string) (bool, error) {
	out, err := exec.CommandContext(ctx, "docker", "ps", "-aq", "--filter", "name=^"+d.container(id)+"$").Output()
	if err != nil || len(out) == 0 {
		return false, err
	}
	return d.Running(ctx, id)
}

func (d DockerMachines) Shutdown(ctx context.Context, id string) (string, error) {
	if _, err := d.docker(ctx, "stop", "-t", "120", d.container(id)); err != nil {
		return "", err
	}
	return d.Logs(ctx, id, 50)
}

func (d DockerMachines) Start(ctx context.Context, id string) error {
	_, err := d.docker(ctx, "start", d.container(id))
	return err
}

func (d DockerMachines) Logs(ctx context.Context, id string, lines int) (string, error) {
	return d.docker(ctx, "logs", "--tail", strconv.Itoa(lines), d.container(id))
}

// Remove knows no marks: the tests remove their containers by name.
func (d DockerMachines) Remove(context.Context, string) error { return nil }

// ReservePort, OpenPort and FindPort: containers have no public ports.
func (d DockerMachines) ReservePort(context.Context, string, string, []string) (Port, error) {
	return Port{}, nil
}

func (d DockerMachines) OpenPort(context.Context, string, string, string, []string) (Port, error) {
	return Port{}, nil
}

func (d DockerMachines) FindPort(context.Context, string) (Port, error) { return Port{}, nil }

func (d DockerMachines) Fork(context.Context, ForkSpec) (string, error) {
	return "", errors.New("containers cannot be forked")
}

func (d DockerMachines) Phase(ctx context.Context, id string) (string, error) {
	alive, err := d.Alive(ctx, id)
	if alive {
		return "running", err
	}
	return "stopped", err
}

func (d DockerMachines) Hibernate(context.Context, string) error {
	return errors.New("containers cannot be hibernated")
}

func (d DockerMachines) Wake(context.Context, string) error {
	return errors.New("containers cannot be hibernated")
}

func (d DockerMachines) Kill(context.Context, string) error {
	return errors.New("containers are not stopped by force")
}

func (d DockerMachines) Room(context.Context) (Room, error) {
	return Room{}, errors.New("containers have no pool")
}

func (d DockerMachines) ReleasePort(context.Context, string) error { return nil }

func (d DockerMachines) Call(context.Context, string, string, string, any, any) error {
	return ErrNoGuestServices
}

func (d DockerMachines) Close() {}

func (d DockerMachines) docker(ctx context.Context, args ...string) (string, error) {
	out, err := exec.CommandContext(ctx, "docker", args...).CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("docker %s: %w: %s", args[0], err, out)
	}
	return strings.TrimSpace(string(out)), nil
}
