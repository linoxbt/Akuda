package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Outside of the data directory, so that no base backup has it. It is gone after a
// restart, and then every segment that is still .ready is pushed again.
const stateDir = "/tmp/walbench"

// push makes Postgres's archiver, which asks for one file at a time, push up to n at
// once: while it waits for the file it was asked for, it also starts later ones that
// are ready. Their results wait in stateDir until Postgres asks for them.
func push(n int, path string) error {
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return err
	}
	name := filepath.Base(path)
	for {
		if raw, err := os.ReadFile(filepath.Join(stateDir, name+".code")); err == nil {
			os.Remove(filepath.Join(stateDir, name+".code"))
			os.Remove(filepath.Join(stateDir, name))
			if string(raw) != "0" {
				return errors.New("the push of " + name + " returned " + string(raw))
			}
			return nil
		}
		if err := top(n, name, filepath.Dir(path)); err != nil {
			return err
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// top starts pushes until n are under way: first of name, then of what comes later.
func top(n int, name, dir string) error {
	started, err := os.ReadDir(stateDir)
	if err != nil {
		return err
	}
	known, running := map[string]bool{}, 0
	for _, e := range started {
		if segment, ended := strings.CutSuffix(e.Name(), ".code"); ended {
			running--
			known[segment] = true
		} else if !strings.HasSuffix(e.Name(), ".part") {
			running++
			known[segment] = true
		}
	}
	want := []string{name}
	if running < n {
		ready, _ := filepath.Glob(filepath.Join(dir, "archive_status", "*.ready"))
		slices.Sort(ready)
		for _, r := range ready {
			if s := strings.TrimSuffix(filepath.Base(r), ".ready"); s > name {
				want = append(want, s)
			}
		}
	}
	for _, s := range want {
		if known[s] || running >= n && s != name {
			continue
		}
		if err := os.WriteFile(filepath.Join(stateDir, s), nil, 0o600); err != nil {
			return err
		}
		cmd := exec.Command(os.Args[0], "one", s, filepath.Join(dir, s))
		cmd.Stderr = os.Stderr
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		if err := cmd.Start(); err != nil {
			return err
		}
		running++
	}
	return nil
}

// one pushes a file as Akuda does today and leaves the exit code for push.
func one(name, path string) {
	cmd := exec.Command("akuda-wal", "push", path)
	cmd.Stderr = os.Stderr
	cmd.Run()
	part := filepath.Join(stateDir, name+".part")
	os.WriteFile(part, []byte(strconv.Itoa(cmd.ProcessState.ExitCode())), 0o600)
	os.Rename(part, filepath.Join(stateDir, name+".code"))
}
