package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// Result compares the table with the log.
type Result struct {
	OK bool `json:"ok"`

	Confirmed   int64   `json:"confirmed"`    // rows that the database must have
	Restored    int64   `json:"restored"`     // rows that it has
	RowsLost    int64   `json:"rows_lost"`    // confirmed and not there
	SecondsLost float64 `json:"seconds_lost"` // from the newest restored row to the newest confirmed one
	Holes       int64   `json:"holes"`        // not there, below the newest restored row
	Changed     int64   `json:"changed"`      // there, with another time than in the log
	TooNew      int64   `json:"too_new"`      // there, and inserted after the target
	Unconfirmed int64   `json:"unconfirmed"`  // there and not in the log

	NewestConfirmed *time.Time `json:"newest_confirmed"`
	NewestRestored  *time.Time `json:"newest_restored"`
	Target          *time.Time `json:"target"`
}

func verify(ctx context.Context, url, file string, target *time.Time) (Result, error) {
	log, _, err := readLog(file)
	if err != nil {
		return Result{}, err
	}
	if len(log) == 0 {
		return Result{}, errors.New("the log has no rows")
	}
	if _, err := pgx.ParseConfig(url); err != nil {
		return Result{}, errors.New("DATABASE_URL is not valid") // the error could quote the password
	}
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		return Result{}, err
	}
	defer conn.Close(ctx)
	var exists bool
	if err := conn.QueryRow(ctx, "select to_regclass('akuda_writer') is not null").Scan(&exists); err != nil {
		return Result{}, err
	}
	var table []Row
	if exists {
		found, err := conn.Query(ctx, "select n, at from akuda_writer order by n")
		if err != nil {
			return Result{}, err
		}
		if table, err = pgx.CollectRows(found, pgx.RowToStructByPos[Row]); err != nil {
			return Result{}, err
		}
	}
	return compare(log, table, target), nil
}

// compare needs both lists in order of number. The log has every number from 1.
//
// All times are the database's own, so no other clock matters. A row went in
// only after the one before was confirmed. So if a row's time is not after the
// target, the row before was committed by then. A row whose own time is after
// the target was committed even later. That leaves one row in between, which can
// be there or not.
func compare(log, table []Row, target *time.Time) Result {
	r := Result{Restored: int64(len(table)), Target: target}
	for i, row := range log {
		if target == nil || i+1 < len(log) && !log[i+1].At.After(*target) {
			r.Confirmed = row.N
			r.NewestConfirmed = &log[i].At
		}
	}

	next := int64(1) // the lowest number not seen yet
	there := int64(0)
	for i, row := range table {
		r.NewestRestored = &table[i].At
		r.Holes += row.N - next
		next = row.N + 1
		if row.N <= r.Confirmed {
			there++
		}
		if row.N > int64(len(log)) {
			r.Unconfirmed++
		} else if !row.At.Equal(log[row.N-1].At) {
			r.Changed++
		}
		if target != nil && row.At.After(*target) {
			r.TooNew++
		}
	}
	r.RowsLost = r.Confirmed - there
	if r.RowsLost > 0 {
		from := log[0].At
		if r.NewestRestored != nil {
			from = *r.NewestRestored
		}
		r.SecondsLost = max(0, r.NewestConfirmed.Sub(from).Seconds())
	}
	// The writer has one row under way at most.
	r.OK = r.Holes == 0 && r.Changed == 0 && r.TooNew == 0 && r.Unconfirmed <= 1 && (target == nil || r.RowsLost == 0)
	return r
}

func (r Result) String() string {
	var b strings.Builder
	line := func(name string, value any) { fmt.Fprintf(&b, "%-18s %v\n", name, value) }
	when := func(t *time.Time) string {
		if t == nil {
			return "none"
		}
		return t.UTC().Format("2006-01-02T15:04:05.000Z")
	}
	if r.Target != nil {
		line("target", when(r.Target))
	}
	line("newest confirmed", fmt.Sprintf("%s, %d rows", when(r.NewestConfirmed), r.Confirmed))
	line("newest restored", fmt.Sprintf("%s, %d rows", when(r.NewestRestored), r.Restored))
	line("rows lost", r.RowsLost)
	line("seconds lost", fmt.Sprintf("%.2f", r.SecondsLost))
	line("holes", r.Holes)
	line("changed rows", r.Changed)
	if r.Target != nil {
		line("after the target", r.TooNew)
	}
	line("unconfirmed rows", r.Unconfirmed)
	line("result", map[bool]string{true: "ok", false: "NOT OK"}[r.OK])
	return b.String()
}
