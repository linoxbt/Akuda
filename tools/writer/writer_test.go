package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

var t0 = time.Date(2026, 12, 27, 10, 0, 0, 123456000, time.UTC)

// rows returns the rows first to last. Row n is of second n.
func rows(first, last int64) []Row {
	var r []Row
	for n := first; n <= last; n++ {
		r = append(r, Row{n, t0.Add(time.Duration(n) * time.Second)})
	}
	return r
}

func at(second float64) *time.Time {
	t := t0.Add(time.Duration(second * float64(time.Second)))
	return &t
}

func TestCompare(t *testing.T) {
	changed := rows(1, 10)
	changed[4].At = changed[4].At.Add(time.Microsecond)
	for _, c := range []struct {
		name   string
		log    []Row
		table  []Row
		target *time.Time
		want   Result // the times are not compared
	}{
		{"all there", rows(1, 10), rows(1, 10), nil, Result{OK: true, Confirmed: 10, Restored: 10}},
		{"lost at the end", rows(1, 10), rows(1, 7), nil, Result{OK: true, Confirmed: 10, Restored: 7, RowsLost: 3, SecondsLost: 3}},
		{"one under way", rows(1, 10), rows(1, 11), nil, Result{OK: true, Confirmed: 10, Restored: 11, Unconfirmed: 1}},
		{"two not in the log", rows(1, 10), rows(1, 12), nil, Result{Confirmed: 10, Restored: 12, Unconfirmed: 2}},
		{"hole", rows(1, 10), slices.Delete(rows(1, 10), 3, 5), nil, Result{Confirmed: 10, Restored: 8, RowsLost: 2, Holes: 2}},
		{"hole at the start", rows(1, 10), rows(2, 10), nil, Result{Confirmed: 10, Restored: 9, RowsLost: 1, Holes: 1}},
		{"hole and lost at the end", rows(1, 10), slices.Delete(rows(1, 8), 3, 4), nil, Result{Confirmed: 10, Restored: 7, RowsLost: 3, Holes: 1, SecondsLost: 2}},
		{"changed", rows(1, 10), changed, nil, Result{Confirmed: 10, Restored: 10, Changed: 1}},
		{"empty table", rows(1, 10), nil, nil, Result{OK: true, Confirmed: 10, RowsLost: 10, SecondsLost: 9}},

		// Row 7 is of second 7, and row 6 was confirmed before that.
		{"at", rows(1, 10), rows(1, 7), at(7.5), Result{OK: true, Confirmed: 6, Restored: 7}},
		{"at, row in between not there", rows(1, 10), rows(1, 6), at(7.5), Result{OK: true, Confirmed: 6, Restored: 6}},
		{"at, one row short", rows(1, 10), rows(1, 5), at(7.5), Result{Confirmed: 6, Restored: 5, RowsLost: 1, SecondsLost: 1}},
		{"at, one row too new", rows(1, 10), rows(1, 8), at(7.5), Result{Confirmed: 6, Restored: 8, TooNew: 1}},
		{"at, on a row's time", rows(1, 10), rows(1, 7), at(7), Result{OK: true, Confirmed: 6, Restored: 7}},
		{"at, before every row", rows(1, 10), nil, at(0), Result{OK: true}},
		{"at, after every row", rows(1, 10), rows(1, 10), at(99), Result{OK: true, Confirmed: 9, Restored: 10}},
	} {
		got := compare(c.log, c.table, c.target)
		got.NewestConfirmed, got.NewestRestored, got.Target = nil, nil, nil
		if got != c.want {
			t.Errorf("%s:\n got %+v\nwant %+v", c.name, got, c.want)
		}
	}
}

func TestLog(t *testing.T) {
	file := filepath.Join(t.TempDir(), "log")
	text := ""
	for _, r := range rows(1, 3) {
		text += r.String()
	}
	for name, c := range map[string]struct {
		text string
		rows int // -1 for an error
	}{
		"whole":                  {text, 3},
		"part of a line":         {text + "4 2026-12-27T10", 3},
		"whole line without end": {text[:len(text)-1], 2},
		"empty":                  {"", 0},
		"number missing":         {text + Row{5, t0}.String(), -1},
		"number twice":           {text + Row{3, t0}.String(), -1},
		"not a log":              {"hello\n", -1},
		"broken line in between": {"1 2026-12-27T10\n" + text, -1},
	} {
		os.WriteFile(file, []byte(c.text), 0o600)
		got, length, err := readLog(file)
		if (err != nil) != (c.rows < 0) || err == nil && len(got) != c.rows {
			t.Errorf("%s: %d rows, %v", name, len(got), err)
			continue
		}
		if err == nil && (!slices.EqualFunc(got, rows(1, 3)[:c.rows], func(a, b Row) bool { return a.N == b.N && a.At.Equal(b.At) }) || int(length) > len(c.text)) {
			t.Errorf("%s: %v, length %d", name, got, length)
		}
	}
}
