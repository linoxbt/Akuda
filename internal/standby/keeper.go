package standby

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/linoxbt/akuda/internal/vx"
)

// The defaults of akuda standby.
const (
	WakeEvery  = 6 * time.Hour
	SleepEvery = 4 * time.Hour // each sleep costs space in the pool
	// WakeAt is in segments. A takeover replays what waits first, at about 0.3 s each.
	WakeAt = 8
)

const (
	trimEvery  = 5 * time.Minute
	afterWake  = 10 * time.Second // awake for at least this long
	retryAfter = time.Minute
	noteEvery  = 5 * time.Second
	stuckAfter = 2 * time.Minute // on the way to sleep

	// Below these the standby does not sleep any more, and status warns. virtax keeps a
	// quarter of the pool for itself, and lets writes wait when it gets there.
	poolShare = 0.35
)

type replay struct {
	recovering bool
	lsn        uint64
	text       string
}

// replayedTo asks the standby how far it is.
func (r Runner) replayedTo(ctx context.Context, machine string) (replay, error) {
	out, err := r.sql(ctx, machine, "select pg_is_in_recovery() || ' ' || coalesce(pg_last_wal_replay_lsn(), '0/0')")
	if err != nil {
		return replay{}, err
	}
	state, text, ok := strings.Cut(out, " ")
	high, low, ok2 := strings.Cut(text, "/")
	h, err1 := strconv.ParseUint(high, 16, 32)
	l, err2 := strconv.ParseUint(low, 16, 32)
	if !ok || !ok2 || err1 != nil || err2 != nil {
		return replay{}, fmt.Errorf("the standby says %q", out)
	}
	return replay{state == "true", h<<32 | l, text}, nil
}

func (r Runner) sql(ctx context.Context, machine, statement string) (string, error) {
	out, code, err := r.Machines.Exec(ctx, machine, "postgres", "psql", "-U", "postgres", "-XAtqc", statement)
	out = strings.TrimSpace(out)
	if err == nil && code != 0 {
		err = fmt.Errorf("psql returned %d: %s", code, out)
	}
	return out, err
}

// segmentAt is the place of the segment that comes next after what was replayed up to lsn.
func segmentAt(lsn uint64) string {
	n := lsn / segmentSize
	return fmt.Sprintf("%08X%08X", n>>8, n&0xff)
}

// waiting returns the complete segments that the standby has not replayed.
func waiting(complete []string, replayed string) []string {
	for i, name := range complete {
		if place(name) >= replayed {
			return complete[i:]
		}
	}
	return nil
}

type keeper struct {
	Runner
	place   Place
	setup   Setup
	notes   Notes
	noted   time.Time
	trimmed time.Time
	awake   time.Time // since then
	retry   time.Time
	away    time.Time // since when the receiver has no connection
	falling time.Time // asleep, since then
}

// Keep lets the standby sleep, wakes it, and drops WAL that it does not need any more. If
// it dies, commits go on, and the WAL waits.
func (r Runner) Keep(ctx context.Context, name string) error {
	p := At(name)
	held, err := p.lock(keeperLock, 5*time.Second)
	if err != nil {
		return err
	}
	defer held.Close()
	k := &keeper{Runner: r, place: p, trimmed: time.Now()}
	if k.setup, err = p.Setup(); err != nil {
		return err
	}
	if k.notes, err = p.Notes(); err != nil {
		return err
	}
	for {
		if fenced, err := p.Fenced(); err != nil {
			return err
		} else if fenced {
			return ErrFenced
		}
		problem := ""
		if err := k.round(ctx); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			problem = err.Error()
		}
		if problem != k.notes.Problem || time.Since(k.noted) >= noteEvery {
			if problem != "" && problem != k.notes.Problem {
				r.Log("%s", problem)
			}
			k.notes.At, k.notes.Problem, k.noted = time.Now().UTC(), problem, time.Now()
			if err := writeJSON(p.file("notes.json"), k.notes); err != nil {
				r.Log("%v", err) // a full disk is not the end
			}
		}
		if err := sleep(ctx, time.Second); err != nil {
			return err
		}
	}
}

func (k *keeper) round(ctx context.Context) error {
	if err := k.place.openToGateway(); err != nil {
		return err
	}
	complete, _, err := k.place.received()
	if err != nil {
		return err
	}
	phase, err := k.Machines.Phase(ctx, k.setup.Machine)
	if err != nil {
		return err
	}
	ready, err := k.place.Ready()
	if err != nil {
		return err
	}
	if phase != "running" {
		k.awake = time.Time{}
	}
	if phase != vx.ToBeHibernated {
		k.falling = time.Time{}
	} else if k.falling.IsZero() {
		k.falling = time.Now()
	}
	switch phase {
	case vx.ToBeHibernated:
		if time.Since(k.falling) < stuckAfter {
			return nil
		}
		k.falling = time.Time{}
		if err := k.Machines.Kill(ctx, k.setup.Machine); err != nil {
			return fmt.Errorf("the standby does not finish going to sleep, and cannot be stopped: %w", err)
		}
		return errors.New("the standby did not finish going to sleep, and is started again")
	case "running":
		if k.awake.IsZero() {
			k.awake = time.Now()
		}
		return k.whileAwake(ctx, complete, ready)
	case "hibernated":
		n := len(waiting(complete, k.notes.Replayed))
		due := n >= k.setup.WakeAt || k.notes.LastSleep == nil || time.Since(*k.notes.LastSleep) >= k.setup.WakeEvery
		if !due {
			if k.notes.Problem != "" && time.Now().Before(k.retry) {
				return errors.New(k.notes.Problem)
			}
			return nil
		}
		if time.Now().Before(k.retry) {
			return errors.New(k.notes.Problem)
		}
		k.Log("waking the standby: %d segments wait", n)
		if err := k.Machines.Wake(ctx, k.setup.Machine); err != nil {
			k.retry = time.Now().Add(retryAfter)
			return fmt.Errorf("the standby does not wake: %w", err)
		}
		now := time.Now().UTC()
		k.notes.LastWake = &now
		return nil
	case "stopped":
		if time.Now().Before(k.retry) {
			return errors.New("the standby has ended, and is started again")
		}
		k.retry = time.Now().Add(retryAfter)
		if err := k.Machines.Start(ctx, k.setup.Machine); err != nil {
			return fmt.Errorf("the standby has ended and does not start: %w", err)
		}
		return errors.New("the standby has ended, and is started again")
	case "":
		return errors.New("the standby's machine is gone. akuda standby NAME --remove, and then make it again")
	}
	return nil // on its way from one to another
}

func (k *keeper) whileAwake(ctx context.Context, complete []string, ready bool) error {
	at, err := k.replayedTo(ctx, k.setup.Machine)
	if err != nil {
		if time.Since(k.awake) < time.Minute {
			return nil // Postgres starts
		}
		return fmt.Errorf("the standby's Postgres does not answer: %w", err)
	}
	if !at.recovering {
		return errors.New("the standby is no standby any more: its Postgres takes writes")
	}
	k.notes.Replayed = segmentAt(at.lsn)
	caughtUp := len(waiting(complete, k.notes.Replayed)) == 0
	if caughtUp {
		k.notes.CaughtUp = time.Now().UTC()
	}
	if time.Since(k.trimmed) >= trimEvery {
		k.trimmed = time.Now()
		if err := k.trim(ctx, complete); err != nil {
			return err
		}
	}
	rested := k.notes.LastSleep == nil || time.Since(*k.notes.LastSleep) >= k.setup.SleepEvery
	if !ready || !caughtUp || !rested || time.Since(k.awake) < afterWake || time.Now().Before(k.retry) {
		return nil
	}
	room, err := k.Machines.Room(ctx)
	if err != nil {
		return err
	}
	if low(room) {
		return nil // status says so
	}
	if err := k.trim(ctx, complete); err != nil {
		return err
	}
	k.Log("the standby has all complete segments and goes to sleep")
	now := time.Now().UTC()
	k.notes.LastSleep = &now
	k.notes.Sleeps++
	if err := writeJSON(k.place.file("notes.json"), k.notes); err != nil {
		return err
	}
	if err := k.Machines.Hibernate(ctx, k.setup.Machine); err != nil {
		k.retry = time.Now().Add(retryAfter)
		return fmt.Errorf("the standby does not go to sleep: %w", err)
	}
	return nil
}

func low(room vx.Room) bool { return float64(room.PoolFree) < poolShare*float64(room.Pool) }

// trim deletes the segments before the one that the standby would begin with after a
// crash. It is asked for a restartpoint first.
func (k *keeper) trim(ctx context.Context, complete []string) error {
	if _, err := k.sql(ctx, k.setup.Machine, "checkpoint"); err != nil {
		return fmt.Errorf("a restartpoint in the standby: %w", err)
	}
	keep, err := k.sql(ctx, k.setup.Machine, "select redo_wal_file from pg_control_checkpoint()")
	if err != nil {
		return err
	}
	if len(keep) != 24 {
		return fmt.Errorf("the standby needs the WAL from %q on, which is no segment", keep)
	}
	for _, name := range complete {
		if place(name) < place(keep) {
			if err := os.Remove(filepath.Join(k.place.wal(), name)); err != nil {
				return err
			}
		}
	}
	return nil
}
