package standby

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strconv"
	"sync"
	"syscall"
	"time"

	"golang.org/x/net/icmp"
	"golang.org/x/net/ipv4"

	"github.com/linoxbt/akuda/internal/policy"
)

const (
	probeEvery = 250 * time.Millisecond
	knockAfter = time.Second     // of silence, a connection to the receiver's port is tried too
	autoRetry  = 5 * time.Second // after a takeover that did not work
)

// ErrAlive means that the first server has answered, so it is not taken over by itself.
var ErrAlive = errors.New("the first server has answered again, so nothing was changed")

// ErrNotAuto means that the automatic takeover is off, or that there is nothing left to do.
var ErrNotAuto = errors.New("the automatic takeover is off, or this server has taken over already")

func autoUnit(name string) string { return "akuda-auto-" + name + ".service" }

// pulse is what is known of the first server's answers.
type pulse struct {
	mu         sync.Mutex
	since      time.Time // the last answer, or when the watch began
	seen       bool      // it has answered at least once
	unanswered int       // probes sent after the last answer
}

func newPulse() *pulse { return &pulse{since: time.Now()} }

func (p *pulse) answered() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.since, p.seen, p.unanswered = time.Now(), true, 0
}

func (p *pulse) sent() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.unanswered++
}

func (p *pulse) silence() policy.Silence {
	p.mu.Lock()
	defer p.mu.Unlock()
	return policy.Silence{Seen: p.seen, For: time.Since(p.since), Unanswered: p.unanswered}
}

// pinger is the socket for pings. It needs the right CAP_NET_RAW, which the service has.
type pinger interface {
	ReadFrom([]byte) (int, net.Addr, error)
	WriteTo([]byte, net.Addr) (int, error)
	Close() error
}

func openPinger() (pinger, error) { return icmp.ListenPacket("ip4:icmp", "0.0.0.0") }

// watch asks the first server four times a second whether it is there, until ctx ends. Any
// answer counts, also a refusal: a server whose Postgres is away or busy still answers.
func (p *pulse) watch(ctx context.Context, open func() (pinger, error), host string, port int) error {
	ip := net.ParseIP(host)
	if ip == nil {
		return fmt.Errorf("%q is not the address of a server", host)
	}
	conn, err := open()
	if err != nil {
		return fmt.Errorf("this server may not send a ping: %w", err)
	}
	defer conn.Close()
	go func() {
		buffer := make([]byte, 1500)
		for {
			n, from, err := conn.ReadFrom(buffer)
			if err != nil {
				if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
					return
				}
				time.Sleep(probeEvery)
				continue
			}
			// Others can report that it cannot be reached. Only its own answer counts.
			m, err := icmp.ParseMessage(1, buffer[:n])
			if a, ok := from.(*net.IPAddr); ok && err == nil && m.Type == ipv4.ICMPTypeEchoReply && a.IP.Equal(ip) {
				p.answered()
			}
		}
	}()
	knocked := time.Time{}
	for n := 0; ; n++ {
		message, err := (&icmp.Message{Type: ipv4.ICMPTypeEcho, Body: &icmp.Echo{ID: os.Getpid() & 0xffff, Seq: n & 0xffff, Data: []byte("akuda")}}).Marshal(nil)
		if err != nil {
			return err
		}
		conn.WriteTo(message, &net.IPAddr{IP: ip}) // an error is an answer that does not come
		p.sent()
		if p.silence().For > knockAfter && time.Since(knocked) > knockAfter {
			knocked = time.Now()
			go func() {
				if knock(ctx, net.JoinHostPort(host, strconv.Itoa(port))) {
					p.answered()
				}
			}()
		}
		if err := sleep(ctx, probeEvery); err != nil {
			return err
		}
	}
}

// knock says whether anything answers at an address. A refusal is an answer of the server.
func knock(ctx context.Context, address string) bool {
	conn, err := (&net.Dialer{Timeout: 2 * time.Second}).DialContext(ctx, "tcp", address)
	if err == nil {
		conn.Close()
		return true
	}
	return errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.ECONNRESET)
}

// Auto takes the database over once the first server is gone, and goes on with a takeover
// that was interrupted. takeOver is the same as akuda takeover does, except that it asks
// lastLook right before the fence.
func (r Runner) Auto(ctx context.Context, name string, takeOver func(ctx context.Context, lastLook func() error) error) error {
	return r.auto(ctx, At(name), name, openPinger, takeOver)
}

func (r Runner) auto(ctx context.Context, p Place, name string, open func() (pinger, error), takeOver func(ctx context.Context, lastLook func() error) error) error {
	held, err := p.lock("auto.lock", 5*time.Second)
	if err != nil {
		return err
	}
	defer held.Close()
	s, err := p.Setup()
	if err != nil {
		return err
	}
	heart := newPulse()
	var early sync.WaitGroup
	defer early.Wait()
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	failed := make(chan error, 1)
	go func() { failed <- heart.watch(ctx, open, s.Link.Host, s.Link.Port) }()
	r.Log("watching the first server of %s, %s", name, s.Link.Host)
	lastLook := func() error {
		if policy.ServerGone(heart.silence()) {
			return nil
		}
		return ErrAlive
	}
	said, retry, roused := "", time.Time{}, false
	for {
		select {
		case err := <-failed:
			return err
		default:
		}
		on, err1 := p.Automatic()
		taken, err2 := p.Taken()
		fenced, err3 := p.Fenced()
		if err := errors.Join(err1, err2, err3); err != nil {
			return err
		}
		if taken || (!on && !fenced) {
			return ErrNotAuto
		}
		silence := heart.silence()
		if maybe := policy.MaybeGone(silence); maybe && !roused {
			r.Log("%s has not answered for %.1f s, so the standby is made ready", s.Link.Host, silence.For.Seconds())
			early.Go(func() {
				if err := r.bringUp(ctx, s.Machine); err != nil && ctx.Err() == nil {
					r.Log("the standby is not ready: %v", err) // a takeover tries again
				}
			})
			roused = true
		} else if !maybe {
			roused = false
		}
		if time.Now().After(retry) && (fenced || policy.ServerGone(silence)) {
			if fenced {
				r.Log("going on with the takeover of %s, which had begun", name)
			} else {
				r.Log("%s has not answered for %.1f s, to %d probes. Taking %s over", s.Link.Host, silence.For.Seconds(), silence.Unanswered, name)
			}
			err := takeOver(ctx, lastLook)
			if err == nil {
				return nil
			}
			if err.Error() != said {
				said = err.Error()
				r.Log("%s", said)
			}
			retry = time.Now().Add(autoRetry)
		}
		if err := sleep(ctx, probeEvery); err != nil {
			return err
		}
	}
}

// Automatic says whether this server takes over by itself.
func (p Place) Automatic() (bool, error) { return exists(p.file("auto")) }

// Taken says whether a takeover has come to its end.
func (p Place) Taken() (bool, error) { return exists(p.file("taken")) }

// SetAuto switches the automatic takeover on or off.
func (r Runner) SetAuto(ctx context.Context, name string, on bool) error {
	p := At(name)
	if there, err := p.Exists(); err != nil || !there {
		return errors.Join(fmt.Errorf("this server has no standby of %s", name), err)
	}
	if !on {
		// First the note: the service looks at it before it does anything.
		if err := os.Remove(p.file("auto")); err != nil && !os.IsNotExist(err) {
			return err
		}
		if err := syncFolder(p.folder); err != nil {
			return err
		}
		if fenced, err := p.Fenced(); err != nil || fenced {
			return errors.Join(errors.New("a takeover has begun already, and is not stopped"), err)
		}
		return stopUnit(ctx, autoUnit(name))
	}
	ready, err := p.Ready()
	if err != nil {
		return err
	}
	fenced, err := p.Fenced()
	if err != nil {
		return err
	}
	if !ready || fenced {
		return fmt.Errorf("the standby of %s is not finished, or has taken over already", name)
	}
	if err := installAuto(ctx, name); err != nil {
		return err
	}
	if err := write(p.file("auto"), nil, 0o600); err != nil {
		return err
	}
	if err := systemctl(ctx, "enable", "--now", autoUnit(name)); err != nil {
		return err
	}
	// It ends at once if it cannot do its work.
	if err := sleep(ctx, 2*time.Second); err != nil {
		return err
	}
	if !active(ctx, autoUnit(name)) {
		return fmt.Errorf("the service %s does not run: %s", autoUnit(name), lastWords(ctx, autoUnit(name)))
	}
	return nil
}

func active(ctx context.Context, unit string) bool {
	return exec.CommandContext(ctx, "systemctl", "is-active", "--quiet", unit).Run() == nil
}
