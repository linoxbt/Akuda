package standby

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/linoxbt/akuda/internal/standbyfiles"
	"github.com/linoxbt/akuda/internal/zeroloss"
)

// ErrFenced means that a takeover has begun, after which no receiver may run.
var ErrFenced = errors.New("this server has taken the database over, so it never confirms for the old one again")

// receivewal finds the newest pg_receivewal. It must not be older than the server's
// version, 17.
func receivewal() (string, error) {
	found, _ := filepath.Glob("/usr/lib/postgresql/*/bin/pg_receivewal")
	version := func(path string) int {
		n, _ := strconv.Atoi(strings.Split(path, "/")[4])
		return n
	}
	found = slices.DeleteFunc(found, func(path string) bool { return version(path) < 17 })
	if len(found) == 0 {
		return "", errors.New("pg_receivewal 17 or newer is not installed: sudo apt-get install postgresql-client-18")
	}
	return slices.MaxFunc(found, func(a, b string) int { return version(a) - version(b) }), nil
}

// Receive becomes the receiver. It takes the lock before it looks for the fence, and
// keeps it for as long as the receiver lives. So whoever has the lock after the fence was
// written knows that nothing on this server confirms commits, or ever will.
func (p Place) Receive() error {
	lock, err := p.lock(receiverLock, 0)
	if err != nil {
		return err
	}
	defer lock.Close() // after an error only. It also keeps the file open until Exec
	if fenced, err := p.Fenced(); err != nil {
		return err
	} else if fenced {
		return ErrFenced
	}
	program, err := receivewal()
	if err != nil {
		return err
	}
	s, err := p.Setup()
	if err != nil {
		return err
	}
	ready, err := p.Ready()
	if err != nil {
		return err
	}
	if err := p.dropTorn(); err != nil {
		return err
	}
	name := zeroloss.Preparing
	if ready {
		name = zeroloss.Receiver
	}
	// The next program keeps the lock.
	if _, _, errno := syscall.Syscall(syscall.SYS_FCNTL, lock.Fd(), syscall.F_SETFD, 0); errno != 0 {
		return errno
	}
	info := fmt.Sprintf("host=%s port=%d user=%s application_name=%s sslmode=verify-full sslrootcert=%s connect_timeout=3 keepalives_idle=5 keepalives_interval=2 keepalives_count=3 tcp_user_timeout=10000",
		s.Link.Host, s.Link.Port, zeroloss.Receiver, name, p.file("root.crt"))
	args := []string{program, "-d", info, "--slot", zeroloss.Receiver, "--synchronous", "--no-loop", "--no-password", "--status-interval", "2", "-D", p.wal(), "--verbose"}
	return syscall.Exec(program, args, append(os.Environ(), "PGPASSFILE="+p.file("pgpass")))
}

// dropTorn removes a last file that is not as long as a segment. The receiver makes a file
// with its full length before it writes to it, so nothing in such a file was confirmed. A
// full disk leaves one, and pg_receivewal would refuse to start because of it.
func (p Place) dropTorn() error {
	_, partial, err := standbyfiles.Segments(p.wal())
	if err != nil || partial == "" {
		return err
	}
	name := filepath.Join(p.wal(), partial)
	info, err := os.Stat(name)
	if err != nil || info.Size() == segmentSize {
		return err
	}
	return os.Remove(name)
}

// Units are the systemd services for one standby.
func receiverUnit(name string) string { return "akuda-receiver-" + name + ".service" }
func keeperUnit(name string) string   { return "akuda-keeper-" + name + ".service" }

// installUnits makes both services and starts neither.
func installUnits(ctx context.Context, name string) error {
	return errors.Join(
		installUnit(ctx, receiverUnit(name), "receives the WAL of", "receiver", name, false),
		installUnit(ctx, keeperUnit(name), "keeps the standby of", "keeper", name, true),
		systemctl(ctx, "daemon-reload"))
}

func installAuto(ctx context.Context, name string) error {
	return errors.Join(installUnit(ctx, autoUnit(name), "takes over by itself", "auto", name, true, "AmbientCapabilities=CAP_NET_RAW", fmt.Sprintf("SuccessExitStatus=%d", ExitFenced)), systemctl(ctx, "daemon-reload"))
}

// installUnit makes the service that runs akuda COMMAND NAME, with the settings of this
// server if it needs them. They stay where they are, among them the API key of virtax.
func installUnit(ctx context.Context, unit, what, command, name string, settings bool, more ...string) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	me, err := user.Current()
	if err != nil {
		return err
	}
	line := fmt.Sprintf("%q %s %s", self, command, name)
	if settings {
		line = fmt.Sprintf(`/bin/bash -c '[ ! -e ~/akuda-env.sh ] || . ~/akuda-env.sh; exec "%s" %s %s'`, self, command, name)
	}
	cmd := exec.CommandContext(ctx, "sudo", "-n", "tee", "/etc/systemd/system/"+unit)
	cmd.Stdin = strings.NewReader(fmt.Sprintf(`# Made by akuda standby.
[Unit]
Description=Akuda %s the zero-loss database %s
After=network-online.target
Wants=network-online.target
StartLimitIntervalSec=0

[Service]
User=%s
ExecStart=%s
Restart=always
RestartSec=1
RestartPreventExitStatus=%d
%s
[Install]
WantedBy=multi-user.target
`, what, name, me.Username, line, ExitFenced, strings.Join(append(more, ""), "\n")))
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("write %s: %w: %s", unit, err, out)
	}
	return nil
}

// stopUnit ends a service for good. It is not an error if there is none.
func stopUnit(ctx context.Context, unit string) error {
	err := systemctl(ctx, "disable", "--now", unit)
	if err != nil && (strings.Contains(err.Error(), "does not exist") || strings.Contains(err.Error(), "not loaded")) {
		return nil
	}
	return err
}

// ExitFenced is the exit code of a receiver or a keeper that must not be started again.
const ExitFenced = 12

func systemctl(ctx context.Context, args ...string) error {
	out, err := exec.CommandContext(ctx, "sudo", append([]string{"-n", "systemctl"}, args...)...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("systemctl %s: %w: %s", args[0], err, strings.TrimSpace(string(out)))
	}
	if args[0] == "enable" { // what was promised must also hold after a loss of power
		const folder = "/etc/systemd/system"
		out, err := exec.CommandContext(ctx, "sudo", "-n", "sync", folder+"/"+args[len(args)-1], folder, folder+"/multi-user.target.wants").CombinedOutput()
		if err != nil {
			return fmt.Errorf("flush the service %s: %w: %s", args[len(args)-1], err, strings.TrimSpace(string(out)))
		}
	}
	return nil
}

// receiving says for how long the receiver has run without a break, or zero. It ends as
// soon as its connection does, so after some seconds this means that it is connected.
func receiving(ctx context.Context, name string) (time.Duration, error) {
	out, err := exec.CommandContext(ctx, "systemctl", "show", receiverUnit(name), "-p", "ActiveState", "-p", "ActiveEnterTimestampMonotonic").Output()
	if err != nil {
		return 0, err
	}
	var state string
	var since int64
	for line := range strings.Lines(string(out)) {
		key, value, _ := strings.Cut(strings.TrimSpace(line), "=")
		switch key {
		case "ActiveState":
			state = value
		case "ActiveEnterTimestampMonotonic":
			since, _ = strconv.ParseInt(value, 10, 64)
		}
	}
	if state != "active" || since == 0 {
		return 0, nil
	}
	raw, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return 0, err
	}
	up, err := strconv.ParseFloat(strings.Fields(string(raw))[0], 64)
	if err != nil {
		return 0, err
	}
	return max(0, time.Duration(up*float64(time.Second))-time.Duration(since)*time.Microsecond), nil
}

// connected is how long a receiver must have run to count as connected.
const connected = 3 * time.Second

// lastWords are the last lines of a service's log, for a reason.
func lastWords(ctx context.Context, unit string) string {
	out, _ := exec.CommandContext(ctx, "sudo", "-n", "journalctl", "-u", unit, "-n", "8", "-o", "cat", "--no-pager").Output()
	var said []string
	for line := range strings.Lines(string(out)) {
		if strings.Contains(line, "error:") || strings.Contains(line, "could not") {
			said = append(said, strings.TrimSpace(line))
		}
	}
	if len(said) == 0 {
		return ""
	}
	return said[len(said)-1]
}

// openToGateway lets the gateway, which has a user of its own, read what was received.
// pg_receivewal makes files that only their owner can read.
func (p Place) openToGateway() error {
	complete, partial, err := standbyfiles.Segments(p.wal())
	if err != nil {
		return err
	}
	if partial != "" {
		complete = append(complete, partial)
	}
	histories, _ := filepath.Glob(filepath.Join(p.wal(), "*.history"))
	for _, h := range histories {
		complete = append(complete, filepath.Base(h))
	}
	for _, name := range complete {
		name = filepath.Join(p.wal(), name)
		info, err := os.Stat(name)
		if err == nil && info.Mode().Perm() != 0o640 {
			err = os.Chmod(name, 0o640)
		}
		if err != nil && !os.IsNotExist(err) { // renamed when it was full
			return err
		}
	}
	return nil
}

// makeFolders makes the standby's folder, and the one that the gateway may read.
func (p Place) makeFolders(ctx context.Context) error {
	group, err := gatewayGroup()
	if err != nil {
		return err
	}
	me := strconv.Itoa(os.Getuid())
	run := func(args ...string) error {
		if out, err := exec.CommandContext(ctx, "sudo", append([]string{"-n"}, args...)...).CombinedOutput(); err != nil {
			return fmt.Errorf("%s: %w: %s", args[0], err, out)
		}
		return nil
	}
	return errors.Join(
		run("install", "-d", "-m", "755", filepath.Dir(standbyfiles.Root)),
		run("install", "-d", "-o", me, "-m", "711", standbyfiles.Root, standbyfiles.Received, p.folder),
		run("install", "-d", "-o", me, "-g", group, "-m", "2750", p.wal()))
}

// gatewayGroup is the group of the gateway's process.
func gatewayGroup() (string, error) {
	all, err := os.ReadDir("/proc")
	if err != nil {
		return "", err
	}
	for _, e := range all {
		if _, err := strconv.Atoi(e.Name()); err != nil {
			continue
		}
		raw, err := os.ReadFile("/proc/" + e.Name() + "/cmdline")
		if err != nil || !strings.HasSuffix(strings.Split(string(raw), "\x00")[0], "akuda-gateway") {
			continue
		}
		if info, err := os.Stat("/proc/" + e.Name()); err == nil {
			return strconv.Itoa(int(info.Sys().(*syscall.Stat_t).Gid)), nil
		}
	}
	return "", errors.New("the gateway does not run on this server")
}

func systemctlRemove(ctx context.Context, name string) error {
	out, err := exec.CommandContext(ctx, "sudo", "-n", "rm", "-f", "/etc/systemd/system/"+receiverUnit(name), "/etc/systemd/system/"+keeperUnit(name), "/etc/systemd/system/"+autoUnit(name)).CombinedOutput()
	if err != nil {
		return fmt.Errorf("remove the services: %w: %s", err, out)
	}
	return systemctl(ctx, "daemon-reload")
}
