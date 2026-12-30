package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"

	"github.com/linoxbt/akuda/internal/status"
	"github.com/linoxbt/akuda/internal/store"
	"github.com/linoxbt/akuda/internal/vx"
)

const (
	remindEvery  = time.Hour
	alertTimeout = time.Minute
	secondLook   = 10 * time.Second
	statusTime   = 2 * time.Minute
)

// alarm is one thing that can be wrong. It says when somebody has to be told.
type alarm struct {
	kind   string // what AKUDA_ALERT says
	wrong  bool
	seen   int       // how often in a row it was wrong
	needs  int       // how often that must be before it counts
	told   time.Time // zero if nobody was told
	reason string
}

// look takes a result, and returns which alert is due, or "".
func (a *alarm) look(now time.Time, wrong bool, reason string) string {
	if !wrong {
		a.wrong, a.seen = false, 0
		if a.told.IsZero() {
			return ""
		}
		a.reason = reason
		return "recovered"
	}
	a.wrong, a.reason = true, reason
	if a.seen++; a.seen < a.needs || !a.told.IsZero() && now.Sub(a.told) < remindEvery {
		return ""
	}
	return a.kind
}

// done notes that the alert reached its command.
func (a *alarm) done(now time.Time) {
	if a.wrong {
		a.told = now
	} else {
		a.told = time.Time{}
	}
}

type watcher struct {
	name, kit, alert  string
	bucket, second    *store.Bucket
	machines          vx.Machines
	every, drillEvery time.Duration

	state, drills alarm
	database      string // ID, once it is known
	tried         time.Time
}

func runWatch(ctx context.Context, name string, args []string) {
	flags := flag.NewFlagSet("watch", flag.ContinueOnError)
	kit := flags.String("kit", "", "recovery kit `file`, for the drills")
	alert := flags.String("alert", "", "shell `command` to run when something is wrong")
	every := flags.Duration("every", time.Minute, "how often to look")
	drillEvery := flags.Duration("drill-every", 24*time.Hour, "how often to do a drill, or 0 for none")
	parse(flags, args)
	if *alert == "" || *kit == "" || *every < time.Second || *drillEvery < 0 {
		fail(exitBadInput, errors.New(usage))
	}
	options, err := readOptions(name, *kit, "", "")
	if err != nil {
		fail(exitBadInput, err)
	}
	w := &watcher{
		name: name, kit: *kit, alert: *alert, every: *every, drillEvery: *drillEvery,
		bucket: openBucket(), second: openCopy(), machines: openMachines(), database: options.DB,
		state: alarm{kind: "not-protected", needs: 2}, drills: alarm{kind: "drill-failed", needs: 1},
	}
	log("watching %s every %s, with a drill every %s", name, *every, *drillEvery)
	w.run(ctx)
}

func (w *watcher) run(ctx context.Context) {
	drill := make(chan error, 1)
	drilling := false
	for ctx.Err() == nil {
		w.look(ctx)
		if w.drills.wrong || !w.drills.told.IsZero() { // a reminder, or what the command did not take
			w.tell(ctx, &w.drills, w.drills.wrong, w.drills.reason)
		}
		if !drilling && w.drillDue(ctx) {
			drilling, w.tried = true, time.Now()
			go func() { drill <- w.drill(ctx) }()
		}
		pause := w.every
		if w.state.wrong && w.state.seen < w.state.needs {
			pause = min(pause, secondLook)
		}
		select {
		case <-ctx.Done():
		case <-time.After(pause):
		case err := <-drill:
			drilling = false
			w.drilled(ctx, err)
		}
	}
	if drilling {
		<-drill // it removes its machine first
	}
}

func (w *watcher) look(ctx context.Context) {
	ask, cancel := context.WithTimeout(ctx, statusTime)
	defer cancel()
	r, err := status.Get(ask, w.bucket, w.second, w.machines, w.name)
	if ctx.Err() != nil {
		return
	}
	wrong, reason := false, "is "+r.State+" again"
	switch {
	case err != nil:
		wrong, reason = true, "may not be protected, because its state cannot be read: "+err.Error()
	case r.State != status.Protected && r.State != status.StandbyReady:
		wrong, reason = true, "is "+r.State+": "+r.Reason
	case r.Copy != nil && len(r.Warnings) > 0 && strings.Contains(strings.Join(r.Warnings, " "), "the second bucket"):
		wrong, reason = true, "is PROTECTED, but "+strings.Join(r.Warnings, "; ")
	}
	if wrong {
		log("%s %s", w.name, reason)
	}
	w.tell(ctx, &w.state, wrong, reason)
}

// drillDue looks in the bucket, so that a restart does not begin the time again.
func (w *watcher) drillDue(ctx context.Context) bool {
	if w.drillEvery == 0 || time.Since(w.tried) < min(w.drillEvery, time.Hour) {
		return false
	}
	last, err := w.bucket.LastDrill(ctx, w.database)
	if err != nil {
		log("when the last drill was cannot be read: %v", err)
		return false // look reports the bucket
	}
	return time.Since(last) >= w.drillEvery
}

// drill runs akuda drill, so that nothing that goes wrong in it ends the watch.
func (w *watcher) drill(ctx context.Context) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, self, "drill", w.name, "--kit", w.kit)
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = 90 * time.Second
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("%w\n%s", err, strings.TrimSpace(out.String()))
	}
	return nil
}

func (w *watcher) drilled(ctx context.Context, err error) {
	if ctx.Err() != nil {
		return
	}
	reason := "passed a drill"
	if err != nil {
		reason = "FAILED a drill, so a restore may fail too: " + err.Error()
	}
	log("%s %s", w.name, reason)
	w.tell(ctx, &w.drills, err != nil, reason)
}

// tell runs the command if an alert is due. If the command fails, the next look tries
// again.
func (w *watcher) tell(ctx context.Context, a *alarm, wrong bool, reason string) {
	kind := a.look(time.Now(), wrong, reason)
	if kind == "" {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, alertTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/bin/sh", "-c", w.alert)
	for _, v := range os.Environ() {
		// The command has no business with the keys.
		if name, _, _ := strings.Cut(v, "="); !strings.HasPrefix(name, "R2_") && !strings.HasPrefix(name, "VIRTAX_") {
			cmd.Env = append(cmd.Env, v)
		}
	}
	cmd.Env = append(cmd.Env, "AKUDA_ALERT="+kind, "AKUDA_DATABASE="+w.name)
	cmd.Stdin = strings.NewReader("akuda: " + w.name + " " + a.reason + "\n")
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	cmd.WaitDelay = time.Second
	if err := cmd.Run(); err != nil {
		log("the alert command failed, and is tried again: %v", err)
		return
	}
	log("alert sent: %s", kind)
	a.done(time.Now())
}
