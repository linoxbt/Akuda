package standby

import (
	"context"
	"fmt"
	"syscall"
	"time"

	"github.com/linoxbt/akuda/internal/vx"
)

// Report is what akuda status says about a standby on this server.
type Report struct {
	Ready bool `json:"ready"` // it can take over
	// Receiving is how long the receiver has been connected, in seconds. 0 means it is not.
	Receiving float64    `json:"receiving_seconds"`
	Last      string     `json:"last_received"` // segment
	Waiting   int        `json:"segments_to_replay"`
	Phase     string     `json:"phase"` // of the standby's machine
	Sleeps    int        `json:"sleeps"`
	LastSleep *time.Time `json:"last_sleep"`
	LastWake  *time.Time `json:"last_wake"`
	Room      vx.Room    `json:"room"`
	DiskFree  uint64     `json:"disk_free_bytes"` // of the folder with the received WAL
	Taken     bool       `json:"takeover_begun"`
	Automatic bool       `json:"automatic_takeover"` // once the first server is gone
	// Problems keep it from taking over in time, or stop the primary's writes.
	Problems []string `json:"problems,omitempty"`
}

const (
	keeperSilence = 30 * time.Second
	lowDisk       = 2 << 30
)

// Look says how the standby is. It returns nil if this server has none.
func (r Runner) Look(ctx context.Context, name string, memory int64) (*Report, error) {
	p := At(name)
	if there, err := p.Exists(); err != nil || !there {
		return nil, err
	}
	s, err := p.Setup()
	if err != nil {
		return nil, err
	}
	notes, err := p.Notes()
	if err != nil {
		return nil, err
	}
	l := &Report{Sleeps: notes.Sleeps, LastSleep: notes.LastSleep, LastWake: notes.LastWake}
	problem := func(format string, args ...any) { l.Problems = append(l.Problems, fmt.Sprintf(format, args...)) }
	if l.Taken, err = p.Fenced(); err != nil {
		return nil, err
	}
	if l.Ready, err = p.Ready(); err != nil {
		return nil, err
	}
	if l.Taken {
		problem("a takeover has begun. If it did not end, run akuda takeover %s again", name)
		return l, nil
	}
	if !l.Ready {
		problem("the standby was not finished. Run akuda standby %s again", name)
	}
	var disk syscall.Statfs_t
	if err := syscall.Statfs(p.wal(), &disk); err != nil {
		return nil, err
	}
	l.DiskFree = disk.Bavail * uint64(disk.Bsize)
	since, err := receiving(ctx, name)
	if err != nil {
		return nil, err
	}
	if since >= connected {
		l.Receiving = since.Seconds()
	} else {
		why := lastWords(ctx, receiverUnit(name))
		if why == "" {
			why = "its service " + receiverUnit(name) + " does not run, or has only just started"
		}
		if l.DiskFree < segmentSize {
			why = "the disk with the received WAL is full"
		}
		problem("the receiver is not connected, so writes on the primary stop: %s", why)
	}
	if l.DiskFree < lowDisk {
		problem("only %d MiB are free for received WAL. When it is full, writes on the primary stop", l.DiskFree>>20)
	}
	complete, last, err := p.received()
	if err != nil {
		return nil, err
	}
	l.Last, l.Waiting = last, len(waiting(complete, notes.Replayed))
	if l.Automatic, err = p.Automatic(); err != nil {
		return nil, err
	}
	if l.Automatic && !active(ctx, autoUnit(name)) {
		problem("the automatic takeover is on, but its service %s does not run", autoUnit(name))
	}
	if notes.Problem != "" {
		problem("%s", notes.Problem)
	}
	if time.Since(notes.At) > keeperSilence {
		problem("the keeper has not looked since %s, so the standby neither sleeps nor wakes", notes.At.Format(time.RFC3339))
	}
	if l.Phase, err = r.Machines.Phase(ctx, s.Machine); err != nil {
		return nil, err
	}
	if l.Waiting > 2*s.WakeAt {
		problem("the standby is %d segments behind, so a takeover takes longer", l.Waiting)
	}
	if l.Room, err = r.Machines.Room(ctx); err != nil {
		return nil, err
	}
	if l.Phase == "hibernated" && l.Room.MemoryFree < memory {
		problem("only %d MiB of memory are free, and the standby needs %d MiB to wake", l.Room.MemoryFree>>20, memory>>20)
	}
	if low(l.Room) {
		problem("only %d%% of the pool is free, so the standby stays awake: each sleep costs space there", l.Room.PoolFree*100/l.Room.Pool)
	}
	return l, nil
}
