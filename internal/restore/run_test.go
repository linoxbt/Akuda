package restore

import (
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

func TestLineageIDs(t *testing.T) {
	a, b := newLineageID(t0), newLineageID(t0)
	later := newLineageID(t0.Add(time.Millisecond))
	if a == b || a[:14] != b[:14] || later <= a[:14] || strings.Compare(later, a) <= 0 {
		t.Errorf("%s %s %s", a, b, later)
	}
}

func TestExplain(t *testing.T) {
	logs := "LOG:  starting\nakuda-wal: fetch failed\nFATAL:  recovery ended before configured recovery target was reached\nLOG:  down\n"
	if got := explain(logs); strings.Contains(got, "LOG") || !strings.Contains(got, "FATAL") || !strings.Contains(got, "--latest") {
		t.Errorf("%s", got)
	}
	if got := explain("one\ntwo\n"); got != "one\ntwo" {
		t.Errorf("%q", got)
	}
}
