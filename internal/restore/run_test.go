package restore

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestCheckState(t *testing.T) {
	plan := Plan{Through: Segment{1, 5}} // begins at 0/5000000
	for _, c := range []struct {
		name, printed string
		target        *time.Time
		ok            bool
	}{
		{"latest", `{"recovery_ended":true,"last_commit":"2026-12-27T10:05:00.5+00:00","replayed_to":"0/5000100"}`, nil, true},
		{"latest, whole segment replayed", `{"recovery_ended":true,"last_commit":null,"replayed_to":"0/6000000"}`, nil, true},
		{"latest, ended a segment early", `{"recovery_ended":true,"last_commit":null,"replayed_to":"0/5000000"}`, nil, false},
		{"latest, no position", `{"recovery_ended":true,"last_commit":null,"replayed_to":null}`, nil, false},
		{"still in recovery", `{"recovery_ended":false,"replayed_to":"0/6000000"}`, nil, false},
		{"at", `{"recovery_ended":true,"last_commit":"2026-12-27T10:05:00+00:00","replayed_to":"0/4000000"}`, at(5), true},
		{"at, in another zone", `{"recovery_ended":true,"last_commit":"2026-12-27T11:05:00+01:00","replayed_to":"0/4000000"}`, at(5), true},
		{"at, one microsecond late", `{"recovery_ended":true,"last_commit":"2026-12-27T10:05:00.000001+00:00","replayed_to":"0/4000000"}`, at(5), false},
		{"at, nothing replayed", `{"recovery_ended":true,"last_commit":null,"replayed_to":"0/4000000"}`, at(5), true},
		{"not JSON", `psql: error`, nil, false},
	} {
		s, err := parseState("some notice\n" + c.printed + "\n")
		if err == nil {
			err = checkState(s, plan, c.target)
		}
		if (err == nil) != c.ok {
			t.Errorf("%s: %v", c.name, err)
		}
	}
}

func TestExplain(t *testing.T) {
	logs := "LOG:  starting\nFATAL:  the database system is starting up\nakuda-wal: fetch failed\nFATAL:  recovery ended before configured recovery target was reached\nLOG:  down\n"
	if got := explain(logs); strings.Contains(got, "LOG") || strings.Contains(got, "starting up") || !strings.Contains(got, "FATAL") {
		t.Errorf("%s", got)
	}
	if got := explain("one\ntwo\n"); got != "one\ntwo" {
		t.Errorf("%q", got)
	}
}

func TestNotReached(t *testing.T) {
	gap := &GapError{"lin_A", "b1", Segment{1, 7}}
	short := fmt.Errorf("%w:\nFATAL", ErrNotReached)
	other := errors.New("the recovery failed: no disk")
	for _, c := range []struct {
		name  string
		err   error
		plan  Plan
		isGap bool
		idle  bool
	}{
		{"gap", short, Plan{Gap: gap}, true, false},
		{"no gap", short, Plan{}, false, true},
		{"another fault, and a gap", other, Plan{Gap: gap}, false, false},
	} {
		got := notReached(c.err, c.plan)
		if errors.As(got, new(*GapError)) != c.isGap || strings.Contains(got.Error(), "--latest") != c.idle {
			t.Errorf("%s: %v", c.name, got)
		}
	}
}

func TestPlanNamesTheGapAfterIt(t *testing.T) {
	b := backup("b1", 10, 11)
	plan, err := Choose(archive(1, 30, []uint64{18}, b), at(15))
	if err != nil || plan.Gap == nil || plan.Gap.Missing != (Segment{1, 18}) {
		t.Errorf("%+v, %v", plan, err)
	}
	for _, target := range []*time.Time{nil, at(15)} {
		if plan, err = Choose(archive(1, 30, nil, b), target); err != nil || plan.Gap != nil {
			t.Errorf("no gap: %+v, %v", plan, err)
		}
	}
}

func TestLastWritten(t *testing.T) {
	const done = "LOG:  checkpoint complete: wrote 12 buffers (0.1%), wrote 1 SLRU buffers; 0 WAL file(s) added; write=0.1 s; distance=16384 kB, estimate=16384 kB; lsn=1/7000028, redo lsn=1/7000028\n"
	const down = "LOG:  database system is shut down\n"
	early := strings.ReplaceAll(done, "1/7000028", "0/2000028")
	for _, c := range []struct {
		name, logs string
		number     uint64
		ok         bool
	}{
		{"clean", early + "LOG:  shutting down\n" + done + down, 256 + 6, true},
		{"killed", early + "LOG:  shutting down\n", 0, false},
		{"stopped once before, and now killed", early + down + "LOG:  starting\n" + done, 0, false},
		{"nothing", "", 0, false},
	} {
		if s, ok := lastWritten(c.logs); ok != c.ok || s.Number != c.number {
			t.Errorf("%s: %d %v", c.name, s.Number, ok)
		}
	}
}
