package status

import (
	"errors"
	"strings"
	"testing"

	"github.com/linoxbt/akuda/internal/guest"
	"github.com/linoxbt/akuda/internal/restore"
)

func TestJudge(t *testing.T) {
	gap := &restore.GapError{Lineage: "lin_A", Backup: "b", Missing: restore.Segment{Timeline: 1, Number: 7}}
	s := func(v float64) *float64 { return &v }
	for _, c := range []struct {
		name    string
		covered bool
		gap     *restore.GapError
		running bool
		atRisk  *float64
		err     error
		want    string
		reason  string
	}{
		{"all is archived", true, nil, true, s(0), nil, Protected, ""},
		{"a minute old", true, nil, true, s(60), nil, Protected, ""},
		{"over a minute old", true, nil, true, s(60.1), nil, Lagging, "60 s old"},
		{"no backup", false, nil, true, nil, nil, Unprotected, "no complete base backup"},
		{"no backup with its WAL", false, gap, true, nil, nil, Unprotected, gap.Missing.String()},
		{"a gap after the backup", true, gap, true, s(0), nil, Lagging, gap.Missing.String()},
		{"machine gone", true, nil, false, nil, nil, Lagging, "does not run"},
		{"no answer", true, nil, true, nil, errors.New("timeout"), Lagging, "timeout"},
		{"not known", true, nil, true, nil, nil, Lagging, "not known"},
	} {
		state, reason := judge(c.covered, c.gap, c.running, c.atRisk, c.err)
		if state != c.want || !strings.Contains(reason, c.reason) || (reason == "") != (state == Protected) {
			t.Errorf("%s: %s %q", c.name, state, reason)
		}
	}
}

func TestParseAtRisk(t *testing.T) {
	if s, err := parseAtRisk("{\"seconds\" : 3.25}\n"); err != nil || *s != 3.25 {
		t.Errorf("%v %v", s, err)
	}
	if s, err := parseAtRisk(`{"seconds" : -0.1}`); err != nil || *s != 0 {
		t.Errorf("%v %v", s, err)
	}
	for _, bad := range []string{"", `{"seconds" : null}`, "ERROR"} {
		if s, err := parseAtRisk(bad); err == nil {
			t.Errorf("%q gave %v", bad, *s)
		}
	}
}

func TestWarnings(t *testing.T) {
	for _, c := range []struct {
		status guest.Status
		want   int
	}{
		{guest.Status{DiskFree: 20, DiskSize: 100}, 0},
		{guest.Status{DiskFree: 19, DiskSize: 100}, 1},
		{guest.Status{}, 0}, // not known
		{guest.Status{DiskFree: 1, DiskSize: 100, Backup: guest.Backup{Error: "x"}}, 2},
	} {
		if got := warnings(c.status); len(got) != c.want {
			t.Errorf("%+v: %q", c.status, got)
		}
	}
}
