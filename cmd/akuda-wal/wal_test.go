package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/linoxbt/akuda/internal/gateway"
)

type result struct {
	code  int
	err   error
	write string // what WAL-G leaves at the destination
}

// script plays WAL-G: one result for each attempt, the last one for ever.
func script(t *testing.T, attempts *int, results ...result) runner {
	return func(_ context.Context, args ...string) (int, error) {
		r := results[min(*attempts, len(results)-1)]
		*attempts++
		if args[0] == "wal-fetch" {
			if _, err := os.Stat(args[2]); err == nil {
				t.Error("the destination was not cleared, which WAL-G refuses")
			}
			if r.write != "" {
				os.WriteFile(args[2], []byte(r.write), 0o600)
			}
		}
		return r.code, r.err
	}
}

func TestFetchExitCodes(t *testing.T) {
	good := result{0, nil, "wal"}
	for _, c := range []struct {
		name     string
		results  []result
		want     int
		attempts int
	}{
		{"success", []result{good}, 0, 1},
		{"not in the archive", []result{{74, nil, ""}}, 1, 1},
		{"general error", []result{{1, nil, ""}}, 255, 6},
		{"WAL-G returns 255", []result{{255, nil, ""}}, 255, 6},
		{"killed", []result{{-1, nil, ""}}, 255, 6},
		{"WAL-G is not installed", []result{{-1, errors.New("not found"), ""}}, 255, 6},
		{"error together with 74", []result{{74, errors.New("odd"), ""}}, 255, 6},
		{"success without a file", []result{{0, nil, ""}}, 255, 6},
		{"breaks off, then works", []result{{1, nil, "wa"}, {1, nil, "wa"}, good}, 0, 3},
		{"works on the last attempt", []result{{1, nil, ""}, {1, nil, ""}, {1, nil, ""}, {1, nil, ""}, {1, nil, ""}, good}, 0, 6},
		{"error, then not in the archive", []result{{1, nil, ""}, {74, nil, ""}}, 1, 2},
	} {
		t.Run(c.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "RECOVERYXLOG")
			os.WriteFile(path, []byte("left over"), 0o600)
			attempts := 0
			got := fetch(script(t, &attempts, c.results...), func(time.Duration) {}, "000000010000000000000003", path)
			if got != c.want || attempts != c.attempts {
				t.Errorf("exit %d after %d attempts, want %d after %d", got, attempts, c.want, c.attempts)
			}
			if _, err := os.Stat(path); (err == nil) != (c.want == 0) {
				t.Errorf("exit %d, but the file is there: %v", got, err == nil)
			}
		})
	}
}

func TestPushExitCodes(t *testing.T) {
	for _, c := range []struct {
		r    result
		want int
	}{{result{0, nil, ""}, 0}, {result{1, nil, ""}, 1}, {result{74, nil, ""}, 1}, {result{255, nil, ""}, 1}, {result{-1, nil, ""}, 1}, {result{0, errors.New("odd"), ""}, 1}} {
		attempts := 0
		if got := push(script(t, &attempts, c.r), "pg_wal/x"); got != c.want {
			t.Errorf("%+v: exit %d, want %d", c.r, got, c.want)
		}
	}
}

func TestLineageChoice(t *testing.T) {
	own := "lin_own"
	for _, c := range []struct {
		id          gateway.Identity
		push, fetch string
	}{
		{gateway.Identity{}, "", ""},
		{gateway.Identity{Own: &own}, "lin_own", ""},
		{gateway.Identity{Own: &own, Read: []string{"lin_old"}}, "lin_own", "lin_old"},
		{gateway.Identity{Read: []string{"lin_old"}}, "", "lin_old"},
		{gateway.Identity{Read: []string{"lin_1", "lin_2"}}, "", ""},
	} {
		p, _ := pushLineage(c.id)
		f, _ := fetchLineage(c.id)
		if p != c.push || f != c.fetch {
			t.Errorf("%+v: push %q, fetch %q", c.id, p, f)
		}
	}
}
