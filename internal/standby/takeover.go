package standby

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/linoxbt/akuda/internal/policy"
	"github.com/linoxbt/akuda/internal/restore"
	"github.com/linoxbt/akuda/internal/standbyfiles"
	"github.com/linoxbt/akuda/internal/store"
	"github.com/linoxbt/akuda/internal/vx"
	"github.com/linoxbt/akuda/internal/zeroloss"
)

const (
	wakePatience   = 2 * time.Minute
	replayPatience = time.Minute // without any progress
)

// sleepPatience is how long a standby may take to go to sleep when a takeover needs it. It
// takes some seconds. If the server lost its power in the middle, virtax waits for ever.
var sleepPatience = 10 * time.Second

// lockPatience is how long a killed receiver or keeper may take to end.
var lockPatience = 10 * time.Second

// ErrIncomplete means that the standby cannot reach the end of what was received.
var ErrIncomplete = errors.New("the standby does not reach the end of the received WAL, so it was not promoted")

// Taken is the result of a takeover.
type Taken struct {
	Database string  `json:"database"`
	From     string  `json:"from_lineage"`
	Lineage  string  `json:"lineage"`
	Machine  string  `json:"machine"`
	Port     vx.Port `json:"port"`
	// ReplayedTo is the end of the received WAL.
	ReplayedTo string `json:"replayed_to,omitempty"`
	// Waited is true if commits waited for this server at the end of that WAL. If not, the
	// mode was not on, and confirmed writes can be missing.
	Waited  bool      `json:"commits_waited"`
	Again   bool      `json:"again"` // an earlier takeover had got further than the fence
	Seconds StepTimes `json:"seconds"`
}

// StepTimes are the steps' times.
type StepTimes struct {
	Check   float64 `json:"check"`
	Fence   float64 `json:"fence"`
	Wake    float64 `json:"wake"`
	Replay  float64 `json:"replay"`
	Promote float64 `json:"promote"`
	Records float64 `json:"records"`
	Port    float64 `json:"port"`
	Total   float64 `json:"total"`
}

// Step is called before each step, for the tests that kill a takeover there.
var Step = func(name string) {}

// Takeover makes this server's standby the database. It can be killed at any moment and
// run again.
func (r Runner) Takeover(ctx context.Context, name string, signer store.Signer, acceptLoss bool) (t Taken, err error) {
	start := time.Now()
	p := At(name)
	mark := func(seconds *float64) { *seconds = time.Since(start).Seconds() }
	s, err := p.Setup()
	if err != nil {
		return t, fmt.Errorf("this server has no standby of %s: %w", name, err)
	}
	t = Taken{Database: s.Link.Database, From: s.Link.Lineage, Lineage: s.Lineage, Machine: s.Machine}
	busy, err := p.lock(takeoverLock, 0)
	if err != nil {
		return t, fmt.Errorf("another akuda command works on this standby: %w", err)
	}
	defer busy.Close()

	// Nothing has changed until the fence is there, so what can fail without it comes first.
	Step("check")
	ready, err := p.Ready()
	if err != nil {
		return t, err
	}
	if !ready {
		return t, errors.New("the standby was never ready, so commits did not wait for this server. akuda restore gets the database from the bucket")
	}
	db, version, notes, err := r.Bucket.LoadDatabase(ctx, s.Link.Database, signer)
	if err != nil {
		return t, fmt.Errorf("the record of %s cannot be read, so nothing was changed: %w", name, err)
	}
	for _, n := range notes {
		r.Log("warning: %s", n)
	}
	switch err := policy.MayTakeOver(db.CurrentLineage, s.Link.Lineage, s.Lineage, db.ZeroLoss); {
	case errors.Is(err, policy.ErrMayLose) && acceptLoss:
		r.Log("warning: %v", err)
	case errors.Is(err, policy.ErrMayLose):
		return t, fmt.Errorf("%s: %w. The mode was not finished, or was switched off. Nothing was changed. --accept-loss takes over all the same", name, err)
	case err != nil:
		return t, fmt.Errorf("%s: %w. Nothing was changed", name, err)
	}
	noted := db.ZeroLoss == s.Link.Lineage || db.CurrentLineage == s.Lineage
	if t.Again, err = p.Fenced(); err != nil {
		return t, err
	}
	mark(&t.Seconds.Check)

	if !t.Again && r.LastLook != nil {
		if err := r.LastLook(); err != nil {
			return t, err
		}
	}

	Step("fence")
	last, err := p.fence(ctx, name)
	if err != nil {
		return t, fmt.Errorf("it is not sure that this server never confirms for the old one again, so the takeover stops here: %w", err)
	}
	r.Log("from now on this server confirms nothing for the old one. The last WAL is in %s", last)
	mark(&t.Seconds.Fence)

	Step("wake")
	if err := r.bringUp(ctx, s.Machine); err != nil {
		return t, fmt.Errorf("the standby does not run: %w", err)
	}
	mark(&t.Seconds.Wake)

	Step("replay")
	recovering, err := r.replayAll(ctx, s.Machine, last, &t.ReplayedTo)
	if err != nil {
		return t, err
	}
	mark(&t.Seconds.Replay)

	Step("promote")
	if recovering {
		r.Log("the standby has everything up to %s, and is promoted", t.ReplayedTo)
		if out, err := r.sql(ctx, s.Machine, "select pg_promote(true, 60)"); err != nil || out != "t" {
			return t, fmt.Errorf("the standby was not promoted: %s, %v", out, err)
		}
		at, err := r.replayedTo(ctx, s.Machine)
		if err != nil {
			return t, err
		}
		if at.recovering || at.text != t.ReplayedTo {
			return t, fmt.Errorf("the promoted database ends at %s and not at %s", at.text, t.ReplayedTo)
		}
	}
	out, err := r.sql(ctx, s.Machine, zeroloss.MarkerQuery)
	if err != nil {
		return t, err
	}
	t.Waited = out == "t" && noted
	mark(&t.Seconds.Promote)

	Step("records")
	if err := r.records(ctx, db, version, s, signer); err != nil {
		return t, err
	}
	// So that Postgres archives into the new lineage.
	if out, code, err := r.Machines.Exec(ctx, s.Machine, "root", "akuda-wal", "identity"); err != nil || code != 0 {
		return t, fmt.Errorf("tell the machine what it owns: %s, %v", out, err)
	}
	mark(&t.Seconds.Records)

	Step("port")
	if t.Port, err = r.Machines.OpenPort(ctx, db.ID, db.Name, s.Machine, s.From); err != nil {
		return t, fmt.Errorf("%s runs on machine %s, but its public port does not lead there: %w", name, s.Machine, err)
	}
	mark(&t.Seconds.Port)
	mark(&t.Seconds.Total)
	if err := write(p.file("taken"), nil, 0o600); err != nil {
		return t, err
	}
	Step("done")
	return t, nil
}

// fence makes sure that this server never confirms a commit of the old primary again, and
// returns the last file that was received. The receiver is killed first, so that it confirms
// nothing after the fence. systemd starts it again a second later, so only the fence and the
// lock make it final: once the fence is on the disk no new receiver starts, and once the
// lock is ours the old one is dead.
func (p Place) fence(ctx context.Context, name string) (last string, err error) {
	if fenced, err := p.Fenced(); err != nil {
		return "", err
	} else if !fenced {
		// If this fails, the lock below still has the last word.
		if err := systemctl(ctx, "kill", "-s", "KILL", receiverUnit(name)); err != nil {
			log.Printf("the receiver was not stopped before the fence: %v", err)
		}
		if err := write(p.file("fence"), []byte(time.Now().UTC().Format(time.RFC3339Nano)+"\n"), 0o600); err != nil {
			return "", err
		}
	}
	Step("fenced")
	// What it has not written is not confirmed either, so it need not end in good order.
	stopErr := errors.Join(
		systemctl(ctx, "kill", "-s", "KILL", receiverUnit(name)),
		systemctl(ctx, "disable", "--now", receiverUnit(name), keeperUnit(name)))
	receiver, err := p.lock(receiverLock, lockPatience)
	if err != nil {
		return "", errors.Join(err, stopErr)
	}
	defer receiver.Close()
	keeper, err := p.lock(keeperLock, lockPatience)
	if err != nil {
		return "", errors.Join(err, stopErr)
	}
	defer keeper.Close()
	if err := p.dropTorn(); err != nil {
		return "", err
	}
	if err := p.openToGateway(); err != nil {
		return "", err
	}
	_, last, err = p.received()
	if err == nil && last == "" {
		err = errors.New("nothing was received")
	}
	if err != nil {
		return "", err
	}
	Step("stopped")
	return last, write(p.file("wal/"+standbyfiles.Stopped), nil, 0o644)
}

// bringUp returns once the machine runs, whatever it did before.
func (r Runner) bringUp(ctx context.Context, machine string) error {
	ctx, cancel := context.WithTimeout(ctx, wakePatience)
	defer cancel()
	var last error
	var falling time.Time // asleep, since then
	for {
		phase, err := r.Machines.Phase(ctx, machine)
		if phase != vx.ToBeHibernated {
			falling = time.Time{}
		} else if falling.IsZero() {
			falling = time.Now()
		}
		switch {
		case err != nil:
			last = err
		case phase == "running":
			return nil
		case phase == "hibernated":
			last = r.Machines.Wake(ctx, machine)
		case phase == "stopped":
			last = r.Machines.Start(ctx, machine)
		case !falling.IsZero() && time.Since(falling) > sleepPatience:
			r.Log("the standby does not finish going to sleep, so it is stopped and started")
			last = r.Machines.Kill(ctx, machine)
		case phase == "":
			return fmt.Errorf("machine %s is gone", machine)
		}
		if err := sleep(ctx, 100*time.Millisecond); err != nil {
			return errors.Join(last, err)
		}
	}
}

// replayAll waits until the standby has replayed all that was received. It returns false
// if the standby was promoted already, which only happens after that.
func (r Runner) replayAll(ctx context.Context, machine, last string, to *string) (recovering bool, err error) {
	place, moved := "", time.Now()
	for {
		at, err := r.replayedTo(ctx, machine)
		if err == nil && !at.recovering {
			*to = at.text
			return false, nil
		}
		if err == nil {
			if at.text != place {
				place, moved = at.text, time.Now()
			}
			var out string
			var code int
			out, code, err = r.Machines.Exec(ctx, machine, "root", "akuda-wal", "replayed", last)
			if err == nil && code != 0 {
				err = errors.New(strings.TrimSpace(out))
			}
			if where, answer, _ := strings.Cut(strings.TrimSpace(out), " "); err == nil && answer == "yes" {
				*to = where
				return true, nil
			}
		}
		if time.Since(moved) > replayPatience {
			return true, fmt.Errorf("%w. It stands at %s, and the last file is %s. %v\nWhat was received stays in %s", ErrIncomplete, place, last, err, standbyfiles.Root)
		}
		if err := sleep(ctx, 100*time.Millisecond); err != nil {
			return true, err
		}
	}
}

// records gives the machine its lineage and makes that the database's current one.
func (r Runner) records(ctx context.Context, db store.Database, version string, s Setup, signer store.Signer) error {
	err := r.Bucket.CreateLineage(ctx, store.Lineage{
		ID: s.Lineage, DB: db.ID, OwnerMachine: s.Machine, Reason: "takeover", Parent: &s.Link.Lineage, CreatedAt: time.Now().UTC(),
	}, signer)
	if errors.Is(err, store.ErrConflict) {
		var l store.Lineage
		if l, err = r.Bucket.GetLineage(ctx, s.Lineage); err == nil && l.OwnerMachine != s.Machine {
			err = fmt.Errorf("it belongs to machine %s", l.OwnerMachine)
		}
	}
	if err != nil {
		return fmt.Errorf("write the lineage record %s: %w", s.Lineage, err)
	}
	Step("lineage")
	if db.CurrentLineage != s.Lineage {
		db.CurrentLineage, db.ZeroLoss = s.Lineage, ""
		db.History = append(db.History, store.Tenure{Lineage: s.Lineage, From: time.Now().UTC()})
		if err := r.Bucket.ReplaceDatabase(ctx, db, version); err != nil {
			return fmt.Errorf("switch the database record: %w", err)
		}
	}
	Step("switched")
	if err := r.Bucket.SignHistory(ctx, db, signer); err != nil {
		r.Log("warning: the signed history could not be written: %v", err)
	}
	return nil
}

// Backup takes the first base backup into the new lineage.
func (r Runner) Backup(ctx context.Context, t Taken) error {
	return restore.FirstBackup(ctx, r.Machines, t.Machine)
}
