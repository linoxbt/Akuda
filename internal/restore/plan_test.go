package restore

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/linoxbt/akuda/internal/store"
)

var t0 = time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)

func at(minute int) *time.Time { t := t0.Add(time.Duration(minute) * time.Minute); return &t }

// archive has segment n archived at minute n, from first to last without gone.
func archive(first, last uint64, gone []uint64, backups ...Backup) Archive {
	a := Archive{Lineage: "lin_A", Backups: backups, Segments: map[Segment]time.Time{}}
	for n := first; n <= last; n++ {
		a.Segments[Segment{1, n}] = *at(int(n))
	}
	for _, n := range gone {
		delete(a.Segments, Segment{1, n})
	}
	return a
}

// backup needs the segments first to last and finished at the minute last.
func backup(name string, first, last uint64) Backup {
	return Backup{name, Segment{1, first}, Segment{1, last}, *at(int(last))}
}

func TestChoose(t *testing.T) {
	b1, b2 := backup("b1", 10, 11), backup("b2", 20, 21)
	for _, c := range []struct {
		name    string
		a       Archive
		target  *time.Time
		backup  string // "" if the restore is refused
		through uint64
		missing uint64 // for a GapError
		outside bool
	}{
		{"latest", archive(1, 30, nil, b1, b2), nil, "b2", 30, 0, false},
		{"latest, listed in another order", archive(1, 30, nil, b2, b1), nil, "b2", 30, 0, false},
		{"latest, gap before the backup", archive(1, 30, []uint64{15}, b1, b2), nil, "b2", 30, 0, false},
		{"latest, gap after the backup", archive(1, 30, []uint64{25}, b1, b2), nil, "", 0, 25, false},
		{"latest, two gaps", archive(1, 30, []uint64{15, 25}, b1, b2), nil, "", 0, 25, false},
		{"latest, gap inside the newest backup", archive(1, 30, []uint64{20}, b1, b2), nil, "", 0, 20, false},
		{"latest, newest backup's WAL did not arrive", archive(1, 20, nil, b1, b2), nil, "b1", 20, 0, false},
		{"latest, none of the newest backup's WAL arrived", archive(1, 19, nil, b1, b2), nil, "b1", 19, 0, false},
		{"latest, same with a gap before", archive(1, 19, []uint64{14}, b1, b2), nil, "", 0, 14, false},
		{"latest, no backup", archive(1, 30, nil), nil, "", 0, 0, false},
		{"latest, backup without WAL", archive(1, 0, nil, b1), nil, "", 0, 0, false},
		{"at, between the backups", archive(1, 30, nil, b1, b2), at(15), "b1", 30, 0, false},
		{"at, after both", archive(1, 30, nil, b1, b2), at(25), "b2", 30, 0, false},
		{"at, when a backup finished", archive(1, 30, nil, b1, b2), at(21), "b2", 30, 0, false},
		{"at, just before a backup finished", archive(1, 30, nil, b1, b2), at(20), "b1", 30, 0, false},
		{"at, the end of the archive", archive(1, 30, nil, b1, b2), at(30), "b2", 30, 0, false},
		{"at, past the end", archive(1, 30, nil, b1, b2), at(31), "", 0, 0, true},
		{"at, before the first backup finished", archive(1, 30, nil, b1, b2), at(10), "", 0, 0, true},
		{"at, gap after the target", archive(1, 30, []uint64{18}, b1, b2), at(15), "b1", 17, 0, false},
		{"at, gap before the target", archive(1, 30, []uint64{14}, b1, b2), at(15), "", 0, 14, false},
		{"at, gap in an older stretch", archive(1, 30, []uint64{14}, b1, b2), at(25), "b2", 30, 0, false},
		{"at, past the end and a gap", archive(1, 30, []uint64{25}, b1, b2), at(31), "", 0, 0, true},
		{"at, no backup", archive(1, 30, nil), at(15), "", 0, 0, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			p, err := Choose(c.a, c.target)
			var gap *GapError
			var outside *OutsideWindowError
			if p.Backup.Name != c.backup || (err == nil) != (c.backup != "") {
				t.Fatalf("backup %q, error %v; want backup %q", p.Backup.Name, err, c.backup)
			}
			if err == nil && p.Through != (Segment{1, c.through}) {
				t.Errorf("through %s, want %s", p.Through, Segment{1, c.through})
			}
			if errors.As(err, &gap) != (c.missing != 0) || gap != nil && gap.Missing.Number != c.missing {
				t.Errorf("error %v, want missing segment %d", err, c.missing)
			}
			if errors.As(err, &outside) != c.outside {
				t.Errorf("error %v, want outside the window: %v", err, c.outside)
			}
			if err != nil && c.missing == 0 && !c.outside && !errors.Is(err, ErrNoBackup) {
				t.Errorf("error %v, want ErrNoBackup", err)
			}
		})
	}
}

func TestWindow(t *testing.T) {
	_, err := Choose(archive(1, 30, nil, backup("b1", 10, 11), backup("b2", 20, 21)), at(99))
	var outside *OutsideWindowError
	if !errors.As(err, &outside) || outside.Window != (Window{*at(11), *at(30)}) {
		t.Errorf("got %v", err)
	}
}

func TestWindowIsPrintedInwards(t *testing.T) {
	w := Window{t0.Add(time.Microsecond), t0.Add(9*time.Second + time.Millisecond)}
	if got := w.String(); got != "2026-12-27T10:00:01Z to 2026-12-27T10:00:09Z" {
		t.Error(got)
	}
	if got := (Window{t0, t0}).String(); got != "2026-12-27T10:00:00Z to 2026-12-27T10:00:00Z" {
		t.Error(got)
	}
}

func TestSeveralTimelines(t *testing.T) {
	a := archive(1, 30, nil, backup("b1", 10, 11))
	a.Segments[Segment{2, 31}] = *at(31)
	for _, target := range []*time.Time{nil, at(15)} {
		if p, err := Choose(a, target); err == nil {
			t.Errorf("target %v: chose %+v", target, p)
		}
	}
}

func TestLineageAt(t *testing.T) {
	db := store.Database{Name: "shop", CurrentLineage: "C", History: []store.Tenure{{Lineage: "A", From: *at(0)}, {Lineage: "B", From: *at(10)}, {Lineage: "C", From: *at(20)}}}
	for minute, want := range map[int]string{-1: "", 0: "A", 9: "A", 10: "B", 19: "B", 20: "C", 99: "C"} {
		got, err := LineageAt(db, at(minute))
		if got != want || (err == nil) != (want != "") {
			t.Errorf("minute %d: %q, %v; want %q", minute, got, err, want)
		}
	}
	if got, _ := LineageAt(db, nil); got != "C" {
		t.Errorf("latest: %q", got)
	}
}

func TestSegmentNames(t *testing.T) {
	for name, next := range map[string]string{
		"000000010000000000000001": "000000010000000000000002",
		"0000000100000000000000FF": "000000010000000100000000",
		"0000000A0000000F000000FF": "0000000A0000001000000000",
	} {
		s, ok := ParseSegment(name)
		if !ok || s.String() != name || s.Next().String() != next {
			t.Errorf("%s: %s, next %s", name, s, s.Next())
		}
	}
	for _, name := range []string{"", "00000002.history", "00000001000000000000000", "000000010000000000000100", "00000001000000000000000g"} {
		if _, ok := ParseSegment(name); ok {
			t.Errorf("%q was accepted", name)
		}
	}
}

func TestWindowText(t *testing.T) {
	if got := (Window{t0, t0.Add(time.Minute)}).String(); !strings.Contains(got, " to ") {
		t.Error(got)
	}
	// A segment is archived just before its backup finishes, and nothing after it.
	if got := (Window{t0, t0.Add(-2 * time.Second)}).String(); strings.Contains(got, " to ") || !strings.Contains(got, "end of its backup") {
		t.Error(got)
	}
}

func TestReach(t *testing.T) {
	b1, b2 := backup("b1", 10, 11), backup("b2", 20, 21)
	for _, c := range []struct {
		name         string
		a            Archive
		through, gap uint64 // 0 for none
		noBackup     bool
	}{
		{"whole", archive(1, 30, nil, b1, b2), 30, 0, false},
		{"gap at the end", archive(1, 30, []uint64{25}, b1, b2), 24, 25, false},
		{"two gaps after the backup", archive(1, 30, []uint64{23, 25}, b1, b2), 22, 23, false},
		{"gap in the newest backup", archive(1, 30, []uint64{20}, b1, b2), 19, 20, false},
		{"gap that the newest backup is past", archive(1, 30, []uint64{15}, b1, b2), 30, 0, false},
		{"gap in the only backup", archive(1, 30, []uint64{10}, b1), 0, 10, true},
		{"no backup", archive(1, 30, nil), 0, 0, true},
		{"empty", archive(1, 0, nil), 0, 0, true},
	} {
		plan, gap, err := Reach(c.a)
		if errors.Is(err, ErrNoBackup) != c.noBackup || (gap == nil) != (c.gap == 0) || gap != nil && gap.Missing.Number != c.gap || plan.Through.Number != c.through {
			t.Errorf("%s: through %s, gap %v, error %v", c.name, plan.Through, gap, err)
		}
	}
}
