package main

import (
	"math/rand/v2"
	"os/exec"
	"testing"
	"time"
)

// Akuda kills the vx that follows a log. The fake must not lose its state to that.
func TestTheFakeSurvivesAKill(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	for range 200 {
		cmd := exec.Command(r.path("bin/vx"), "machine", "list", "--json")
		cmd.Env = r.env
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		time.Sleep(time.Duration(rand.IntN(20000)) * time.Microsecond)
		cmd.Process.Kill()
		cmd.Wait()
		r.world(func(*world) {}) // panics if the file is not whole
	}
}
