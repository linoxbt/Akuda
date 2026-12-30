package main

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	statusDir = "/var/lib/postgresql/data/pgdata/pg_wal/archive_status"
	ticks     = 100 // of the kernel's clock in /proc, in a second
)

// sample is one line of the watch.
type sample struct {
	at        float64 // seconds since 1970
	busy, all float64 // CPU seconds of the machine
	push      float64 // CPU seconds of all pushes that have ended
	running   int     // WAL-G processes
	memory    float64 // MB of memory that the pushes have for themselves
	available float64 // MB that the machine has left
	waiting   int     // finished segments that are not archived
	oldest    float64 // seconds since the oldest of them was finished
	written   float64 // MB written to the machine's disks
}

const format = "%.3f %.2f %.2f %.2f %d %.1f %.1f %d %.1f %.1f\n"

// cpu returns what a process has used itself and what its ended children have used.
func cpu(pid int) (own, children float64) {
	raw, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return 0, 0
	}
	f := strings.Fields(string(raw[strings.LastIndexByte(string(raw), ')')+1:]))
	at := func(i int) float64 { v, _ := strconv.ParseFloat(f[i], 64); return v / ticks }
	return at(11) + at(12), at(13) + at(14)
}

func number(text, name string) float64 {
	_, rest, _ := strings.Cut(text, name)
	f := strings.Fields(rest)
	if len(f) == 0 {
		return 0
	}
	v, _ := strconv.ParseFloat(f[0], 64)
	return v
}

func take() (s sample) {
	s.at = float64(time.Now().UnixMicro()) / 1e6
	raw, _ := os.ReadFile("/proc/stat")
	line, _, _ := strings.Cut(string(raw), "\n")
	for i, f := range strings.Fields(line)[1:] {
		v, _ := strconv.ParseFloat(f, 64)
		s.all += v / ticks
		if i != 3 && i != 4 { // idle and waiting for a disk
			s.busy += v / ticks
		}
	}
	// A push that ended counts for its parent. That is the archiver, or process 1 if
	// the push went on in the background.
	_, s.push = cpu(1)
	procs, _ := filepath.Glob("/proc/[0-9]*")
	for _, p := range procs {
		pid, _ := strconv.Atoi(filepath.Base(p))
		raw, _ := os.ReadFile(p + "/cmdline")
		command, _, _ := strings.Cut(string(raw), "\x00")
		switch {
		case strings.HasPrefix(command, "postgres: archiver"):
			_, children := cpu(pid)
			s.push += children
		case filepath.Base(command) == "wal-g", filepath.Base(command) == "akuda-wal":
			if filepath.Base(command) == "wal-g" {
				s.running++
			}
			raw, _ := os.ReadFile(p + "/status")
			s.memory += number(string(raw), "RssAnon:") / 1024
		}
	}
	raw, _ = os.ReadFile("/proc/meminfo")
	s.available = number(string(raw), "MemAvailable:") / 1024
	entries, _ := os.ReadDir(statusDir)
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".ready") {
			continue
		}
		if info, err := e.Info(); err == nil {
			s.waiting++
			s.oldest = max(s.oldest, time.Since(info.ModTime()).Seconds())
		}
	}
	disks, _ := filepath.Glob("/sys/block/vd*/stat")
	for _, d := range disks {
		raw, _ := os.ReadFile(d)
		v, _ := strconv.ParseFloat(strings.Fields(string(raw))[6], 64)
		s.written += v * 512 / 1e6
	}
	return s
}

func watch(file string) error {
	out, err := os.Create(file)
	if err != nil {
		return err
	}
	for {
		s := take()
		if _, err := fmt.Fprintf(out, format, s.at, s.busy, s.all, s.push, s.running, s.memory, s.available, s.waiting, s.oldest, s.written); err != nil {
			return err
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func sum(file string, args []string) error {
	var v [4]float64
	for i := range v {
		var err error
		if v[i], err = strconv.ParseFloat(args[i], 64); err != nil {
			return err
		}
	}
	from, mid, to, segment := v[0], v[1], v[2], v[3]
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	var in []sample
	for lines := bufio.NewScanner(f); lines.Scan(); {
		var s sample
		if n, _ := fmt.Sscan(lines.Text(), &s.at, &s.busy, &s.all, &s.push, &s.running, &s.memory, &s.available, &s.waiting, &s.oldest, &s.written); n == 10 && s.at >= from && s.at <= to {
			in = append(in, s)
		}
	}
	if len(in) < 3 {
		return fmt.Errorf("%s has %d samples between these times", file, len(in))
	}
	first, last, loaded := in[0], in[len(in)-1], in[0]
	var memory, oldest, running, waiting float64
	available := in[0].available
	for _, s := range in {
		if s.at <= mid {
			loaded = s
		}
		memory, oldest, available = max(memory, s.memory), max(oldest, s.oldest), min(available, s.available)
		running, waiting = max(running, float64(s.running)), max(waiting, float64(s.waiting))
	}
	mb := func(segments int) float64 { return float64(segments) * segment / 1e6 }
	percent := func(a, b sample) float64 { return 100 * (b.busy - a.busy) / (b.all - a.all) }
	fmt.Printf("backlog_end=%.0f backlog_max=%.0f oldest_max=%.1f push_cpu=%.1f cpu_load=%.0f cpu_after=%.0f memory=%.0f available=%.0f running=%.0f written=%.0f\n",
		mb(loaded.waiting), waiting*segment/1e6, oldest, last.push-first.push, percent(first, loaded), percent(loaded, last), memory, available, running, last.written-first.written)
	return nil
}
