package main

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/linoxbt/akuda/internal/gateway"
	"github.com/linoxbt/akuda/internal/guest"
	"github.com/linoxbt/akuda/internal/identity"
	"github.com/linoxbt/akuda/internal/zeroloss"
)

const (
	defaultBackupEvery = 6 * time.Hour
	tick               = 15 * time.Second
	quickTick          = 2 * time.Second
	afterFailure       = 5 * time.Minute
	hookTime           = 4500 * time.Millisecond // virtax waits 5 seconds
	checkpointTime     = 4 * time.Second
	keptHooks          = 5

	// noArchiving is what a fork's archive_command becomes: it says that every
	// segment is safe, so Postgres reuses its space.
	noArchiving = "/bin/true"
)

type service struct {
	settling sync.Mutex // one settle at a time

	mu         sync.Mutex
	config     guest.Config
	every      time.Duration
	backup     guest.Backup
	hooks      []guest.Hook
	notBefore  time.Time // the next backup by schedule, after a failure
	lastBackup time.Time // of lineage, zero if not known
	lineage    string
}

func newService() *service { return &service{} }

func (s *service) configure(text string) error {
	c, every := guest.Config{}, defaultBackupEvery
	if err := json.Unmarshal([]byte(text), &c); err != nil {
		return fmt.Errorf("the config is not valid: %w", err)
	}
	if c.Gateway == "" || c.Bucket == "" {
		return errors.New("the config needs gateway and bucket")
	}
	if c.BackupEvery != "" {
		var err error
		if every, err = time.ParseDuration(c.BackupEvery); err != nil || every < 10*time.Second {
			return fmt.Errorf("backup_every must be at least 10s, and is %q", c.BackupEvery)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.config, s.every = c, every
	logf("configured: a base backup every %s", every)
	return nil
}

func (s *service) gateway() (guest.Config, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.config.Gateway == "" {
		return s.config, errors.New("the service has no config yet")
	}
	return s.config, nil
}

// hook answers virtax. An error only gets logged there: the capture or the start
// goes on.
func (s *service) hook(ctx context.Context, moment uint64) error {
	ctx, cancel := context.WithTimeout(ctx, hookTime)
	defer cancel()
	start, name, result := time.Now(), "", "ok"
	var err error
	switch moment {
	case hookBeforeCapture:
		// So that the fork has little WAL to replay.
		name, err = "before-capture", s.checkpoint(ctx)
	case hookAfterStartFromPoint:
		name = "after-start-from-point"
		result, err = s.settle(ctx)
	default:
		return nil
	}
	if err != nil {
		result = err.Error()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.hooks = append(s.hooks, guest.Hook{Moment: name, At: start.UTC(), Millis: time.Since(start).Milliseconds(), Result: result})
	s.hooks = s.hooks[max(0, len(s.hooks)-keptHooks):]
	logf("%s: %s, %d ms", name, result, time.Since(start).Milliseconds())
	return err
}

// settle finds out whether this machine is a copy of another one, and if so stops
// it from archiving. It is a copy if the gateway gives it another ID than it had
// when Postgres started. A lineage that is only missing is not enough: the true
// owner must go on trying for as long as its record cannot be found.
func (s *service) settle(ctx context.Context) (string, error) {
	s.settling.Lock()
	defer s.settling.Unlock()
	was, err := identity.Read()
	if errors.Is(err, fs.ErrNotExist) {
		return "Postgres has not started yet", nil
	}
	if err != nil {
		return "", err
	}
	now, err := s.ask(ctx)
	if err != nil {
		return "", err
	}
	if !isCopy(was, now) {
		return "the same machine as before", nil
	}
	// A copy of a zero-loss database woke with the setting that makes commits wait, and
	// with the receiver's connection, on which nobody answers. This comes first, because
	// even the statement below can wait for a commit.
	mode, err := zeroloss.Read(ctx, psql)
	if err != nil {
		return "", err
	}
	if mode.On || mode.Prepared {
		if err := zeroloss.Disable(ctx, psql); err != nil {
			return "", fmt.Errorf("commits still wait for the receiver of %s: %w", was.Machine, err)
		}
	}
	if _, err := psql(ctx, "alter system set archive_command = '"+noArchiving+"'", "select pg_reload_conf()"); err != nil {
		return "", err
	}
	for {
		setting, err := psql(ctx, "show archive_command")
		if err == nil && setting == noArchiving {
			break
		}
		if ctx.Err() != nil {
			return "", fmt.Errorf("archive_command is still %q: %w", setting, errors.Join(err, ctx.Err()))
		}
		time.Sleep(20 * time.Millisecond)
	}
	// An upload that ran in the parent runs here too, on a connection that this
	// machine never had. Postgres does not look at the new setting before it ends.
	ended, err := endUploads("/proc", func(pid int) error { return syscall.Kill(pid, syscall.SIGKILL) })
	if err != nil {
		return "", err
	}
	// Last, because the next settle looks at it.
	if err := identity.Write(now); err != nil {
		return "", err
	}
	waits := ""
	if mode.On {
		waits = ", commits do not wait for a second server"
	}
	return fmt.Sprintf("a copy of %s, now %s: archiving is off, uploads ended: %d%s", was.Machine, now.Machine, ended, waits), nil
}

// endUploads ends each wal-g that writes to the archive, and returns how many. It
// leaves akuda-wal alone, which then says that the upload failed.
func endUploads(proc string, kill func(pid int) error) (ended int, err error) {
	processes, err := os.ReadDir(proc)
	if err != nil {
		return 0, err
	}
	for _, p := range processes {
		pid, err := strconv.Atoi(p.Name())
		if err != nil {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(proc, p.Name(), "cmdline"))
		if err != nil {
			continue // it has ended
		}
		args := strings.Split(string(raw), "\x00")
		if len(args) < 2 || filepath.Base(args[0]) != "wal-g" || (args[1] != "wal-push" && args[1] != "backup-push") {
			continue
		}
		if err := kill(pid); err != nil && !errors.Is(err, syscall.ESRCH) {
			return ended, fmt.Errorf("end wal-g %s: %w", args[1], err)
		}
		ended++
	}
	return ended, nil
}

func isCopy(was, now gateway.Identity) bool {
	return was.Machine != "" && now.Machine != "" && was.Machine != now.Machine && now.Own == nil
}

// ask asks who this machine is until it gets an answer or the time is up.
func (s *service) ask(ctx context.Context) (gateway.Identity, error) {
	for {
		c, err := s.gateway()
		if err == nil {
			var id gateway.Identity
			try, cancel := context.WithTimeout(ctx, 2*time.Second)
			id, err = identity.Ask(try, c.Gateway)
			cancel()
			if err == nil {
				return id, nil
			}
		}
		select {
		case <-ctx.Done():
			return gateway.Identity{}, err
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func (s *service) checkpoint(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, checkpointTime)
	defer cancel()
	_, err := psql(ctx, "checkpoint")
	return err
}

// loop does what no hook or call asks for: the backups by schedule, and settling
// a fork whose hook did not get done.
func (s *service) loop(ctx context.Context) {
	last := ""
	for {
		if err := s.round(ctx); err != nil && err.Error() != last {
			last = err.Error()
			logf("%v", err)
		}
		for next := time.Now().Add(tick); time.Now().Before(next); {
			select {
			case <-ctx.Done():
				return
			case <-time.After(min(quickTick, time.Until(next))):
			}
			if err := s.unconfirmed(ctx); err != nil && err.Error() != last {
				last = err.Error()
				logf("%v", err)
			}
		}
	}
}

// unconfirmed looks at once whether another server has taken over when the second server
// of a zero-loss database stops confirming. Clients that find this server read-only go on
// to the other one.
func (s *service) unconfirmed(ctx context.Context) error {
	if on, err := zeroloss.Configured(); err != nil || !on {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	state, err := zeroloss.Read(ctx, psql)
	if err != nil || !state.On || state.Confirms() {
		return err
	}
	return s.oldPrimary(ctx)
}

func (s *service) round(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	if _, err := s.gateway(); err != nil {
		return err
	}
	if _, err := s.settle(ctx); err != nil {
		return err
	}
	if err := s.oldPrimary(ctx); err != nil {
		return err
	}
	if state, err := psql(ctx, "select pg_is_in_recovery()"); err != nil || state != "f" {
		return nil // nothing to back up yet
	}
	id, err := s.ask(ctx)
	if err != nil || id.Own == nil {
		return err
	}
	last, err := s.newestBackup(ctx, *id.Own)
	if err != nil {
		return err
	}
	s.mu.Lock()
	due := !s.backup.Running && time.Now().After(s.notBefore) && time.Since(last) >= s.every
	s.mu.Unlock()
	if due {
		_, err = s.start(*id.Own)
	}
	return err
}

// oldPrimary looks again whether another server has taken a zero-loss database over.
func (s *service) oldPrimary(ctx context.Context) error {
	if on, err := zeroloss.Configured(); err != nil || !on {
		return err
	}
	before, _ := os.ReadFile(zeroloss.ReadOnly)
	env, err := databaseEnv("/proc")
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, "/usr/local/bin/akuda-wal", "old-primary")
	cmd.Env = env
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%s: %w", last(string(out), 2), err)
	}
	if after, _ := os.ReadFile(zeroloss.ReadOnly); string(after) != string(before) {
		_, err = psql(ctx, "select pg_reload_conf()")
	}
	return err
}

// newestBackup returns when the newest complete base backup of a lineage was
// stored, or zero if there is none. The archive says so, not a note on the
// machine: a copy would have that too.
func (s *service) newestBackup(ctx context.Context, lineage string) (time.Time, error) {
	s.mu.Lock()
	if s.lineage == lineage && !s.lastBackup.IsZero() {
		defer s.mu.Unlock()
		return s.lastBackup, nil
	}
	s.mu.Unlock()
	c, err := s.gateway()
	if err != nil {
		return time.Time{}, err
	}
	var newest time.Time
	query := url.Values{"list-type": {"2"}, "delimiter": {"/"}, "prefix": {"akuda/v1/lineages/" + lineage + "/walg/basebackups_005/"}}
	for {
		body, err := identity.Get(ctx, c.Gateway+"/"+c.Bucket+"?"+query.Encode())
		if err != nil {
			return time.Time{}, err
		}
		found, next, err := newestIn(body)
		if err != nil {
			return time.Time{}, err
		}
		if found.After(newest) {
			newest = found
		}
		if next == "" {
			break
		}
		query.Set("continuation-token", next)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.lineage, s.lastBackup = lineage, newest
	return newest, nil
}

// newestIn finds the newest sentinel in a page of a listing. WAL-G writes a
// backup's sentinel last.
func newestIn(page []byte) (newest time.Time, next string, err error) {
	var list struct {
		XMLName  xml.Name `xml:"ListBucketResult"`
		Contents []struct {
			Key          string
			LastModified time.Time
		}
		IsTruncated           bool
		NextContinuationToken string
	}
	if err := xml.Unmarshal(page, &list); err != nil {
		return newest, "", fmt.Errorf("cannot read the archive's listing: %w", err)
	}
	for _, o := range list.Contents {
		if strings.HasSuffix(o.Key, "_backup_stop_sentinel.json") && o.LastModified.After(newest) {
			newest = o.LastModified
		}
	}
	if list.IsTruncated {
		if list.NextContinuationToken == "" {
			return newest, "", errors.New("the bucket cut the listing off and did not say how to go on")
		}
		next = list.NextContinuationToken
	}
	return newest, next, nil
}

func (s *service) backupNow(ctx context.Context, ifNone bool) (guest.Backup, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	s.mu.Lock()
	now := s.backup
	s.mu.Unlock()
	if now.Running {
		return now, nil
	}
	id, err := s.ask(ctx)
	if err != nil {
		return now, err
	}
	if id.Own == nil {
		return now, errors.New("this machine owns no lineage, so it has nowhere to put a backup")
	}
	if ifNone {
		if last, err := s.newestBackup(ctx, *id.Own); err != nil || !last.IsZero() {
			return now, err
		}
	}
	return s.start(*id.Own)
}

// start begins a base backup, or returns the one that runs.
func (s *service) start(lineage string) (guest.Backup, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.backup.Running {
		return s.backup, nil
	}
	env, err := databaseEnv("/proc")
	if err != nil {
		return s.backup, err
	}
	now := time.Now().UTC()
	s.backup = guest.Backup{ID: s.backup.ID + 1, Running: true, Started: &now}
	logf("base backup %d into %s", s.backup.ID, lineage)
	go func() {
		out, err := asPostgres(context.Background(), env, "akuda-wal", "backup")
		s.mu.Lock()
		defer s.mu.Unlock()
		end := time.Now().UTC()
		s.backup.Running, s.backup.Finished = false, &end
		if err != nil {
			s.backup.Error = last(out, 5) + ": " + err.Error()
			s.notBefore = end.Add(afterFailure)
			logf("base backup %d failed: %s", s.backup.ID, s.backup.Error)
			return
		}
		s.lineage, s.lastBackup, s.notBefore = lineage, end, time.Time{}
		logf("base backup %d done in %.1f s", s.backup.ID, end.Sub(now).Seconds())
	}()
	return s.backup, nil
}

func (s *service) status(ctx context.Context) guest.Status {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	r := guest.Status{Role: "none"}
	problem := func(err error) {
		if err != nil {
			r.Problems = append(r.Problems, err.Error())
		}
	}
	if id, err := s.ask(ctx); err != nil {
		r.Role = "unknown"
		problem(err)
	} else {
		r.Machine = id.Machine
		if id.Own != nil {
			r.Role, r.Lineage = "owner", *id.Own
			newest, err := s.newestBackup(ctx, *id.Own)
			problem(err)
			if !newest.IsZero() {
				r.LastBackup = &newest
			}
		}
	}
	out, err := psql(ctx, `select json_build_object('command', current_setting('archive_command'), 'wal', last_archived_wal, 'time', last_archived_time) from pg_stat_archiver`)
	problem(err)
	if err == nil {
		var a struct {
			Command string
			WAL     *string
			Time    *time.Time
		}
		problem(json.Unmarshal([]byte(out), &a))
		r.ArchiveCommand, r.LastWALTime = a.Command, a.Time
		if a.WAL != nil {
			r.LastWAL = *a.WAL
		}
	}
	var disk syscall.Statfs_t
	if err := syscall.Statfs(dataMount, &disk); err != nil {
		problem(err)
	} else {
		r.DiskFree, r.DiskSize = disk.Bavail*uint64(disk.Bsize), disk.Blocks*uint64(disk.Bsize)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	r.Backup, r.Hooks = s.backup, append([]guest.Hook{}, s.hooks...)
	return r
}

const dataMount = "/var/lib/postgresql/data"

// path is that of the Postgres image. virtax starts the service with its own.
const path = "PATH=/usr/local/bin:/usr/lib/postgresql/17/bin:/usr/sbin:/usr/bin:/sbin:/bin"

// databaseEnv is the environment of the machine's command. It has the encryption
// key, which must not be in the service's config, because everyone who sees the
// machine sees that. The service sees the machine from outside, where process 1 is
// virtax's init, so it looks for the command, which runs as root.
func databaseEnv(proc string) ([]string, error) {
	processes, err := os.ReadDir(proc)
	if err != nil {
		return nil, err
	}
	for _, p := range processes {
		if p.Name()[0] < '0' || p.Name()[0] > '9' {
			continue
		}
		info, err := os.Stat(filepath.Join(proc, p.Name()))
		if err != nil || info.Sys().(*syscall.Stat_t).Uid != uint32(os.Getuid()) {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(proc, p.Name(), "environ"))
		if err != nil {
			continue // it has ended
		}
		env := strings.Split(strings.TrimRight(string(raw), "\x00"), "\x00")
		for _, v := range env {
			if strings.HasPrefix(v, "WALG_LIBSODIUM_KEY=") {
				return append(env, path), nil
			}
		}
	}
	return nil, errors.New("no process of the machine has the encryption key")
}

// psql runs each statement on its own over the local socket.
func psql(ctx context.Context, statements ...string) (string, error) {
	args := []string{"psql", "-h", "/var/run/postgresql", "-U", "postgres", "-XAtq", "-v", "ON_ERROR_STOP=1"}
	for _, statement := range statements {
		args = append(args, "-c", statement)
	}
	out, err := asPostgres(ctx, []string{path}, args...)
	if err != nil {
		return "", fmt.Errorf("%s: %w", last(out, 2), err)
	}
	return strings.TrimSpace(out), nil
}

func asPostgres(ctx context.Context, env []string, command ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "/usr/local/bin/gosu", append([]string{"postgres"}, command...)...)
	var out bytes.Buffer
	cmd.Env, cmd.Dir, cmd.Stdout, cmd.Stderr = env, "/", &out, &out
	cmd.WaitDelay = time.Second
	err := cmd.Run()
	return out.String(), err
}

func last(text string, lines int) string {
	all := strings.Split(strings.TrimSpace(text), "\n")
	return strings.Join(all[max(0, len(all)-lines):], "\n")
}
