package standby

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/linoxbt/akuda/internal/certs"
	"github.com/linoxbt/akuda/internal/guest"
	"github.com/linoxbt/akuda/internal/restore"
	"github.com/linoxbt/akuda/internal/standbyfiles"
	"github.com/linoxbt/akuda/internal/store"
	"github.com/linoxbt/akuda/internal/vx"
)

// Runner makes standbys and lets them take over.
type Runner struct {
	Bucket   *store.Bucket
	Machines vx.Machines
	Gateway  string // the gateway's URL, as machines reach it
	Log      func(format string, args ...any)
	// Host is where clients reach a port: a name or an IP address.
	Host func(vx.Port) string
	// LastLook is asked right before the fence. If it returns an error, nothing is changed.
	LastLook func() error
}

const (
	receiverPatience = 60 * time.Second
	archivePatience  = 3 * time.Minute
	readGrant        = 24 * time.Hour // for the base backup and the WAL up to the receiver's
)

// Options are for Make.
type Options struct {
	Setup     Setup
	Kit       []byte // the recovery kit's file
	Key       string
	Authority certs.Authority
	Replace   bool // stop an old original on this server first
}

// Make sets up the standby, or goes on where an earlier try ended. When it returns, the
// standby has what the receiver has, and the receiver has its final name: from then on the
// primary may make its commits wait.
func (r Runner) Make(ctx context.Context, o Options) (Setup, vx.Port, error) {
	p, s, port := At(o.Setup.Link.Name), o.Setup, vx.Port{}
	defer r.Machines.Close()
	if _, err := receivewal(); err != nil {
		return s, port, err
	}
	signer, err := store.NewSigner(o.Key)
	if err != nil {
		return s, port, err
	}
	db, _, notes, err := r.Bucket.LoadDatabase(ctx, s.Link.Database, signer)
	if err != nil {
		return s, port, fmt.Errorf("database %s: %w", s.Link.Database, err)
	}
	for _, n := range notes {
		r.Log("warning: %s", n)
	}
	if db.CurrentLineage != s.Link.Lineage {
		return s, port, fmt.Errorf("the link is for %s, and %s has gone on in %s since. Run akuda zero-loss on again and take the new link", s.Link.Lineage, db.Name, db.CurrentLineage)
	}
	if err := r.stopOriginals(ctx, db, o.Replace); err != nil {
		return s, port, err
	}

	if err := p.makeFolders(ctx); err != nil {
		return s, port, err
	}
	busy, err := p.lock(takeoverLock, 0)
	if err != nil {
		return s, port, fmt.Errorf("another akuda command works on this standby: %w", err)
	}
	defer busy.Close()
	if there, err := p.Exists(); err != nil {
		return s, port, err
	} else if there {
		old, err := p.Setup()
		if err != nil {
			return s, port, err
		}
		if fenced, err := p.Fenced(); err != nil || fenced {
			return s, port, errors.Join(err, fmt.Errorf("%w. akuda standby %s --remove clears what is left of the old standby", ErrFenced, s.Link.Name))
		}
		if old.Link.Lineage != s.Link.Lineage || old.Link.Database != s.Link.Database {
			return s, port, fmt.Errorf("this server has a standby for %s of %s already. akuda standby %s --remove removes it", old.Link.Lineage, old.Link.Database, s.Link.Name)
		}
		s.Lineage, s.Machine = old.Lineage, old.Machine
		r.Log("going on with the standby that was begun before")
	} else {
		s.Lineage = store.NewLineageID(time.Now())
	}
	files := map[string][]byte{
		"root.crt": o.Authority.Root(), "kit.json": o.Kit,
		"pgpass": fmt.Appendf(nil, "%s:%d:*:*:%s\n", s.Link.Host, s.Link.Port, s.Link.Password),
	}
	s.Kit = p.file("kit.json")
	for name, content := range files {
		if err := write(p.file(name), content, 0o600); err != nil {
			return s, port, err
		}
	}
	if err := writeJSON(p.file("setup.json"), s); err != nil {
		return s, port, err
	}

	if err := installUnits(ctx, s.Link.Name); err != nil {
		return s, port, err
	}
	if err := systemctl(ctx, "enable", receiverUnit(s.Link.Name)); err != nil {
		return s, port, err
	}
	if err := systemctl(ctx, "restart", receiverUnit(s.Link.Name)); err != nil {
		return s, port, err
	}
	first, err := r.firstReceived(ctx, p, s)
	if err != nil {
		return s, port, err
	}
	r.Log("the receiver has the WAL from segment %s on", first)

	if s.Machine == "" {
		if err := r.makeMachine(ctx, p, &s, db, o.Key, first); err != nil {
			return s, port, err
		}
	}
	until := time.Now().UTC().Add(readGrant)
	if err := r.Bucket.CreateMachine(ctx, store.Machine{Machine: s.Machine, Own: &s.Lineage, Read: []string{s.Link.Lineage}, ReadUntil: &until}); err != nil && !errors.Is(err, store.ErrConflict) {
		return s, port, fmt.Errorf("write the machine record: %w", err)
	}
	link := filepath.Join(standbyfiles.Received, s.Machine)
	if err := os.Symlink(p.wal(), link); err != nil && !os.IsExist(err) {
		return s, port, err
	}
	if err := systemctl(ctx, "enable", "--now", keeperUnit(s.Link.Name)); err != nil {
		return s, port, err
	}
	if err := r.catchUp(ctx, p, s, first); err != nil {
		return s, port, err
	}

	if port, err = r.Machines.ReservePort(ctx, db.ID, db.Name, s.From); err != nil {
		return s, port, fmt.Errorf("the public port: %w", err)
	}
	if err := certs.Install(ctx, r.Machines, s.Machine, o.Authority, r.Host(port)); err != nil {
		return s, port, err
	}
	if err := write(p.file("ready"), nil, 0o600); err != nil {
		return s, port, err
	}
	// With its final name now.
	if err := systemctl(ctx, "restart", receiverUnit(s.Link.Name)); err != nil {
		return s, port, err
	}
	return s, port, nil
}

func (r Runner) stopOriginals(ctx context.Context, db store.Database, replace bool) error {
	originals, err := restore.Runner{Bucket: r.Bucket, Machines: r.Machines, Log: r.Log}.Living(ctx, db)
	if err != nil {
		return err
	}
	if len(originals) > 0 && !replace {
		return fmt.Errorf("%w on this server: machine %s. If it is an old copy, --replace shuts it down. If it is the primary, the standby belongs on another server", restore.ErrOriginalRuns, strings.Join(originals, ", "))
	}
	for _, id := range originals {
		r.Log("stopping the old copy, machine %s. Its disks stay", id)
		if _, err := r.Machines.Shutdown(ctx, id); err != nil {
			return err
		}
	}
	return nil
}

func (r Runner) firstReceived(ctx context.Context, p Place, s Setup) (string, error) {
	for end := time.Now().Add(receiverPatience); ; {
		complete, last, err := p.received()
		if err != nil {
			return "", err
		}
		since, err := receiving(ctx, s.Link.Name)
		if err != nil {
			return "", err
		}
		if last != "" && since >= connected {
			if len(complete) > 0 {
				return complete[0], nil
			}
			return last, nil
		}
		if time.Now().After(end) {
			why := lastWords(ctx, receiverUnit(s.Link.Name))
			return "", fmt.Errorf("the receiver gets no WAL from %s:%d. %s\nThe port must be reachable from this server, and only from it", s.Link.Host, s.Link.Port, why)
		}
		if err := sleep(ctx, 500*time.Millisecond); err != nil {
			return "", err
		}
	}
}

// makeMachine starts the standby from the newest base backup, once the bucket has all WAL
// from there to the first segment of the receiver.
func (r Runner) makeMachine(ctx context.Context, p Place, s *Setup, db store.Database, key, first string) error {
	var plan restore.Plan
	for end := time.Now().Add(archivePatience); ; {
		archive, err := restore.ReadArchive(ctx, r.Bucket, s.Link.Lineage)
		if err != nil {
			return err
		}
		if plan, err = restore.Choose(archive, nil); err != nil {
			return fmt.Errorf("the base backup for the standby: %w", err)
		}
		next := plan.Through
		next.Number++
		if place(next.String()) >= place(first) {
			break
		}
		if time.Now().After(end) {
			return fmt.Errorf("the bucket has the WAL up to %s and the receiver from %s on, so some is missing between them", plan.Through, first)
		}
		if err := sleep(ctx, time.Second); err != nil {
			return err
		}
	}
	// What a try has left that was killed before it could note the machine.
	if err := r.Machines.Remove(ctx, s.Lineage); err != nil {
		return err
	}
	r.Log("making the standby from %s", plan.Backup.Name)
	machine, err := r.Machines.Create(ctx, vx.MachineSpec{
		Name: s.Link.Name + "-standby", Lineage: s.Lineage, CPUs: db.CPUs, Memory: db.Memory, DataDisk: db.DataDisk,
		Env:      map[string]string{"AKUDA_GATEWAY": r.Gateway, "AKUDA_BUCKET": r.Bucket.Name(), "AKUDA_RESTORE_BACKUP": plan.Backup.Name, "AKUDA_STANDBY": "1"},
		Secrets:  map[string]string{"WALG_LIBSODIUM_KEY": key},
		Services: guest.For(r.Gateway, r.Bucket.Name()),
	})
	if err != nil {
		return fmt.Errorf("create the machine: %w", err)
	}
	s.Machine = machine
	return writeJSON(p.file("setup.json"), *s)
}

// catchUp waits until the standby replays what the receiver has.
func (r Runner) catchUp(ctx context.Context, p Place, s Setup, first string) error {
	r.Log("machine %s is the standby. Waiting until it has caught up", s.Machine)
	for {
		at, err := r.replayedTo(ctx, s.Machine)
		if err == nil && at.recovering && segmentAt(at.lsn) >= place(first) {
			return nil
		}
		phase, err := r.Machines.Phase(ctx, s.Machine)
		if err != nil {
			return err
		}
		if phase == "stopped" || phase == "" {
			logs, _ := r.Machines.Logs(ctx, s.Machine, 20)
			return fmt.Errorf("the standby has ended:\n%s", logs)
		}
		if err := p.openToGateway(); err != nil {
			return err
		}
		if err := sleep(ctx, time.Second); err != nil {
			return err
		}
	}
}

// Remove takes a standby away. After a takeover its machine is the database, and stays.
func (r Runner) Remove(ctx context.Context, name string) error {
	p := At(name)
	s, err := p.Setup()
	if err != nil {
		return err
	}
	busy, err := p.lock(takeoverLock, 0)
	if err != nil {
		return fmt.Errorf("another akuda command works on this standby: %w", err)
	}
	defer busy.Close()
	taken := false
	if s.Machine != "" {
		// Only the bucket says so for sure, and a takeover writes this before its end.
		if _, err := r.Bucket.GetLineage(ctx, s.Lineage); err == nil {
			taken = true
		} else if !errors.Is(err, store.ErrNotFound) {
			return fmt.Errorf("whether the standby has taken over: %w", err)
		}
	}
	for _, unit := range []string{autoUnit(name), keeperUnit(name), receiverUnit(name)} {
		if err := stopUnit(ctx, unit); err != nil {
			return err
		}
	}
	if !taken {
		if err := r.Machines.Remove(ctx, s.Lineage); err != nil {
			return err
		}
		if s.Machine != "" {
			if err := r.Bucket.DeleteMachine(ctx, s.Machine); err != nil {
				return err
			}
		}
		if port, err := r.Machines.FindPort(ctx, s.Link.Database); err != nil {
			return err
		} else if port.ID != "" && port.To == nil {
			if err := r.Machines.ReleasePort(ctx, s.Link.Database); err != nil {
				return err
			}
		}
	}
	if s.Machine != "" {
		if err := os.Remove(filepath.Join(standbyfiles.Received, s.Machine)); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	if err := systemctlRemove(ctx, name); err != nil {
		return err
	}
	return os.RemoveAll(p.folder)
}

func sleep(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}
