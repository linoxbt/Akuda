package standby

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/linoxbt/akuda/internal/standbyfiles"
	"github.com/linoxbt/akuda/internal/vx"
)

// newPlace is a standby's folder with these files, all as long as a segment. sudo is a
// program that does nothing.
func newPlace(t *testing.T, files ...string) Place {
	p := Place{t.TempDir()}
	if err := os.Mkdir(p.wal(), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		sized(t, p, f, segmentSize)
	}
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "sudo"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	return p
}

func sized(t *testing.T, p Place, name string, size int64) {
	t.Helper()
	f, err := os.Create(filepath.Join(p.wal(), name))
	if err == nil {
		err = errors.Join(f.Truncate(size), f.Close())
	}
	if err != nil {
		t.Fatal(err)
	}
}

const seg = "0000000100000000000000"

func TestFenceStopsEveryLaterReceiver(t *testing.T) {
	p := newPlace(t, seg+"05", seg+"06.partial")
	last, err := p.fence(context.Background(), "shop")
	if err != nil || last != seg+"06" {
		t.Fatalf("fence = %q, %v", last, err)
	}
	if err := p.Receive(); !errors.Is(err, ErrFenced) {
		t.Errorf("a receiver after the fence: %v", err)
	}
	if ok, _ := exists(p.file("wal/" + standbyfiles.Stopped)); !ok {
		t.Error("the partial file was not released to the standby")
	}
	if again, err := p.fence(context.Background(), "shop"); err != nil || again != last {
		t.Errorf("a second fence = %q, %v", again, err)
	}
}

// A receiver that does not die could still confirm commits.
func TestFenceFailsWhileAReceiverLives(t *testing.T) {
	defer func(d time.Duration) { lockPatience = d }(lockPatience)
	lockPatience = 50 * time.Millisecond
	p := newPlace(t, seg+"05.partial")
	held, err := p.lock(receiverLock, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.fence(context.Background(), "shop"); err == nil {
		t.Error("the fence was reported while the receiver has its lock")
	}
	if ok, _ := exists(p.file("wal/" + standbyfiles.Stopped)); ok {
		t.Error("the partial file was released while the receiver lives")
	}
	if fenced, _ := p.Fenced(); !fenced {
		t.Error("the fence must be on the disk before the receiver is waited for")
	}
	held.Close()
	if _, err := p.fence(context.Background(), "shop"); err != nil {
		t.Errorf("run again: %v", err)
	}
}

func TestDropTorn(t *testing.T) {
	p := newPlace(t, seg+"05")
	sized(t, p, seg+"06.partial", 4096)
	if err := p.dropTorn(); err != nil {
		t.Fatal(err)
	}
	if _, last, _ := p.received(); last != seg+"05" {
		t.Errorf("the torn file is still there: %s", last)
	}
	sized(t, p, seg+"06.partial", segmentSize)
	if err := p.dropTorn(); err != nil {
		t.Fatal(err)
	}
	if _, last, _ := p.received(); last != seg+"06" {
		t.Error("a whole partial file was dropped, and it can hold confirmed commits")
	}
}

func TestWaiting(t *testing.T) {
	if got := segmentAt(0x1_05000028); got != "0000000100000005" {
		t.Errorf("segmentAt = %s", got)
	}
	complete := []string{seg + "03", seg + "04", seg + "05"}
	for replayed, want := range map[string]int{"0000000000000003": 3, "0000000000000005": 1, "0000000000000006": 0, "": 3} {
		if got := len(waiting(complete, replayed)); got != want {
			t.Errorf("waiting after %q = %d, want %d", replayed, got, want)
		}
	}
}

// fakeMachines is one standby machine. What it is not asked for panics.
type fakeMachines struct {
	vx.Machines
	phase, lsn, redo string
	recovering       string
	room             vx.Room
	did              []string
	wakeErr          error
}

func (f *fakeMachines) Phase(context.Context, string) (string, error) { return f.phase, nil }
func (f *fakeMachines) Room(context.Context) (vx.Room, error)         { return f.room, nil }
func (f *fakeMachines) Hibernate(context.Context, string) error {
	f.did, f.phase = append(f.did, "hibernate"), "hibernated"
	return nil
}
func (f *fakeMachines) Kill(context.Context, string) error {
	f.did, f.phase = append(f.did, "kill"), "stopped"
	return nil
}
func (f *fakeMachines) Start(context.Context, string) error {
	f.did, f.phase = append(f.did, "start"), "running"
	return nil
}
func (f *fakeMachines) Wake(context.Context, string) error {
	f.did = append(f.did, "wake")
	if f.wakeErr == nil {
		f.phase = "running"
	}
	return f.wakeErr
}
func (f *fakeMachines) Exec(_ context.Context, _, _ string, command ...string) (string, int, error) {
	switch sql := command[len(command)-1]; {
	case strings.Contains(sql, "pg_is_in_recovery"):
		return f.recovering + " " + f.lsn, 0, nil
	case strings.Contains(sql, "redo_wal_file"):
		return f.redo, 0, nil
	case sql == "checkpoint":
		return "", 0, nil
	}
	return "unknown", 1, nil
}

func newKeeper(t *testing.T, f *fakeMachines, files ...string) *keeper {
	p := newPlace(t, files...)
	if err := write(p.file("ready"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	return &keeper{
		Runner: Runner{Machines: f, Log: t.Logf}, place: p, trimmed: time.Now(), awake: time.Now().Add(-time.Hour),
		setup: Setup{WakeEvery: WakeEvery, SleepEvery: SleepEvery, WakeAt: 2},
	}
}

func roomy() vx.Room { return vx.Room{Pool: 100, PoolFree: 90, MemoryFree: 100} }

func TestKeeperSleepsAndKeepsWhatIsNeeded(t *testing.T) {
	f := &fakeMachines{phase: "running", recovering: "true", lsn: "0/6000028", redo: seg + "04", room: roomy()}
	k := newKeeper(t, f, seg+"03", seg+"04", seg+"05", seg+"06.partial")
	if err := k.round(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(f.did, []string{"hibernate"}) || k.notes.Sleeps != 1 {
		t.Errorf("did %v, %d sleeps", f.did, k.notes.Sleeps)
	}
	complete, last, _ := k.place.received()
	if !slices.Equal(complete, []string{seg + "04", seg + "05"}) || last != seg+"06" {
		t.Errorf("left %v and %s: the standby needs all from 04 on", complete, last)
	}
}

func TestKeeperStaysAwake(t *testing.T) {
	now := time.Now()
	for name, change := range map[string]func(*fakeMachines, *keeper){
		"behind":       func(f *fakeMachines, _ *keeper) { f.lsn = "0/5000028" },
		"slept lately": func(_ *fakeMachines, k *keeper) { k.notes.LastSleep = &now },
		"pool is low":  func(f *fakeMachines, _ *keeper) { f.room.PoolFree = 34 },
		"not ready":    func(_ *fakeMachines, k *keeper) { os.Remove(k.place.file("ready")) },
	} {
		f := &fakeMachines{phase: "running", recovering: "true", lsn: "0/6000028", redo: seg + "05", room: roomy()}
		k := newKeeper(t, f, seg+"05")
		change(f, k)
		if err := k.round(context.Background()); err != nil || len(f.did) != 0 {
			t.Errorf("%s: did %v, %v", name, f.did, err)
		}
	}
}

func TestKeeperWakes(t *testing.T) {
	now := time.Now()
	f := &fakeMachines{phase: "hibernated", room: roomy()}
	k := newKeeper(t, f, seg+"05")
	k.notes.LastSleep, k.notes.Replayed = &now, segmentAt(0x5000000)
	if err := k.round(context.Background()); err != nil || len(f.did) != 0 {
		t.Errorf("one segment waits: did %v, %v", f.did, err)
	}
	sized(t, k.place, seg+"06", segmentSize)
	f.wakeErr = errors.New("no memory")
	if err := k.round(context.Background()); err == nil {
		t.Error("a failed wake was not reported")
	} else {
		k.notes.Problem = err.Error()
	}
	if err := k.round(context.Background()); err == nil || len(f.did) != 1 {
		t.Errorf("the problem must stay until the next try: did %v, %v", f.did, err)
	}
	f.wakeErr, k.retry = nil, time.Time{}
	if err := k.round(context.Background()); err != nil || f.phase != "running" {
		t.Errorf("%s, %v", f.phase, err)
	}
}

func TestKeeperReportsAPromotedStandby(t *testing.T) {
	f := &fakeMachines{phase: "running", recovering: "false", lsn: "0/6000028", room: roomy()}
	if err := newKeeper(t, f, seg+"05").round(context.Background()); err == nil {
		t.Error("a standby that takes writes was not reported")
	}
}

// It takes seconds, and after a power cut in the middle of it virtax never finishes it. A
// takeover does not wait for it.
func TestAStandbyOnItsWayToSleep(t *testing.T) {
	f := &fakeMachines{phase: vx.ToBeHibernated, room: roomy()}
	if err := (Runner{Machines: f, Log: t.Logf}).bringUp(context.Background(), "m"); err != nil || !slices.Equal(f.did, []string{"kill", "start"}) {
		t.Errorf("a takeover did %v, %v", f.did, err)
	}
	f = &fakeMachines{phase: vx.ToBeHibernated, room: roomy()}
	k := newKeeper(t, f, seg+"05")
	if err := k.round(context.Background()); err != nil || len(f.did) != 0 {
		t.Errorf("too early: did %v, %v", f.did, err)
	}
	k.falling = time.Now().Add(-stuckAfter)
	for range 2 {
		if err := k.round(context.Background()); err == nil {
			t.Error("it was not reported")
		}
	}
	if !slices.Equal(f.did, []string{"kill", "start"}) {
		t.Errorf("the keeper did %v", f.did)
	}
}

// A takeover that was interrupted after its fence is finished, whatever the first server does.
func TestAutoFinishesATakeoverThatHadBegun(t *testing.T) {
	p := autoPlace(t, "auto", "fence")
	tries := 0
	err := (Runner{Log: t.Logf}).auto(context.Background(), p, "shop", silent, func(context.Context, func() error) error {
		tries++
		return write(p.file("taken"), nil, 0o600)
	})
	if err != nil || tries != 1 {
		t.Errorf("%d tries, %v", tries, err)
	}
}

func TestAutoLeavesAServerThatAnswersAlone(t *testing.T) {
	p := autoPlace(t, "auto")
	ctx, stop := context.WithTimeout(context.Background(), 1500*time.Millisecond)
	defer stop()
	err := (Runner{Log: t.Logf}).auto(ctx, p, "shop", answering, func(_ context.Context, lastLook func() error) error {
		t.Error("it took over")
		return lastLook()
	})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Error(err)
	}
	for _, files := range [][]string{{}, {"auto", "fence", "taken"}} {
		if err := (Runner{Log: t.Logf}).auto(context.Background(), autoPlace(t, files...), "shop", silent, nil); !errors.Is(err, ErrNotAuto) {
			t.Errorf("%v: %v", files, err)
		}
	}
}

// The standby is made ready before it is sure that the first server is gone.
func TestAutoMakesTheStandbyReady(t *testing.T) {
	f := &fakeMachines{phase: "hibernated"}
	ctx, stop := context.WithTimeout(context.Background(), 3500*time.Millisecond)
	defer stop()
	p := autoPlace(t, "auto")
	if err := writeJSON(p.file("setup.json"), Setup{Link: Link{Host: "127.0.0.1", Port: neverAnswers(t)}}); err != nil {
		t.Fatal(err)
	}
	err := (Runner{Machines: f, Log: t.Logf}).auto(ctx, p, "shop", silent, func(context.Context, func() error) error {
		t.Error("it took over")
		return nil
	})
	if !errors.Is(err, context.DeadlineExceeded) || !slices.Equal(f.did, []string{"wake"}) {
		t.Errorf("did %v, %v", f.did, err)
	}
}

// neverAnswers is a port of this computer at which no connection is accepted or refused: the
// queue of its listener is full. So no test needs an address elsewhere, where another
// network can refuse for it, which counts as an answer.
func neverAnswers(t *testing.T) int {
	fd, err := syscall.Socket(syscall.AF_INET, syscall.SOCK_STREAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { syscall.Close(fd) })
	if err := errors.Join(syscall.Bind(fd, &syscall.SockaddrInet4{Addr: [4]byte{127, 0, 0, 1}}), syscall.Listen(fd, 0)); err != nil {
		t.Fatal(err)
	}
	name, err := syscall.Getsockname(fd)
	if err != nil {
		t.Fatal(err)
	}
	port := name.(*syscall.SockaddrInet4).Port
	address := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	for silent := 0; silent < 2; {
		conn, err := net.DialTimeout("tcp", address, 300*time.Millisecond)
		if err == nil {
			t.Cleanup(func() { conn.Close() })
			continue
		}
		if e, ok := err.(net.Error); !ok || !e.Timeout() {
			t.Fatalf("a full queue must not answer: %v", err)
		}
		silent++
	}
	return port
}

func TestPulse(t *testing.T) {
	p := newPulse()
	ctx, stop := context.WithTimeout(context.Background(), 700*time.Millisecond)
	defer stop()
	p.watch(ctx, answering, "127.0.0.1", 1)
	if s := p.silence(); !s.Seen || s.For > 500*time.Millisecond || s.Unanswered > 2 {
		t.Errorf("this computer does not answer itself: %+v", s)
	}
	if !knock(context.Background(), "127.0.0.1:1") {
		t.Error("a refusal is an answer")
	}
}

func autoPlace(t *testing.T, files ...string) Place {
	p := newPlace(t)
	if err := writeJSON(p.file("setup.json"), Setup{Link: Link{Host: "127.0.0.1", Port: 1}}); err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if err := write(p.file(f), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return p
}

// socket stands in for the socket for pings, which needs a right that tests do not have.
type socket struct {
	answers chan []byte
	silent  bool
}

func answering() (pinger, error) { return &socket{answers: make(chan []byte, 100)}, nil }
func silent() (pinger, error)    { return &socket{answers: make(chan []byte), silent: true}, nil }

func (s *socket) WriteTo(b []byte, _ net.Addr) (int, error) {
	if !s.silent {
		b[0] = 0 // an echo reply
		s.answers <- b
	}
	return len(b), nil
}

func (s *socket) ReadFrom(b []byte) (int, net.Addr, error) {
	return copy(b, <-s.answers), &net.IPAddr{IP: net.IPv4(127, 0, 0, 1)}, nil
}

func (s *socket) Close() error { return nil }
