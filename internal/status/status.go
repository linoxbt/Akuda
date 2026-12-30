// Package status says how well a database is protected.
package status

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/linoxbt/akuda/internal/guest"
	"github.com/linoxbt/akuda/internal/restore"
	"github.com/linoxbt/akuda/internal/standby"
	"github.com/linoxbt/akuda/internal/store"
	"github.com/linoxbt/akuda/internal/vx"
	"github.com/linoxbt/akuda/internal/zeroloss"
)

// The states of a database.
const (
	Protected   = "PROTECTED"
	Unprotected = "UNPROTECTED" // no complete base backup in its lineage
	Lagging     = "LAGGING"     // unarchived writes are too old, or their age is not known
	// Blocked is for the zero-loss mode: commits wait for the second server, which does not
	// confirm them.
	Blocked = "WRITES STOPPED"
	// These two are what a second server says, which has only the standby.
	StandbyReady    = "STANDBY READY"
	StandbyNotReady = "STANDBY NOT READY"
)

// lagLimit is how old the oldest unarchived write may get.
const lagLimit = 60 * time.Second

// Report is what akuda status prints.
type Report struct {
	Database string `json:"database"`
	Name     string `json:"name"`
	State    string `json:"state"`
	Reason   string `json:"reason,omitempty"` // why it is not protected
	Lineage  string `json:"lineage"`
	Machine  string `json:"machine"`
	Running  bool   `json:"running"`
	Backups  int    `json:"backups"`
	// LastBackup is when the newest complete base backup finished.
	LastBackup  *time.Time `json:"last_backup"`
	WindowFrom  *time.Time `json:"window_from"`
	WindowTo    *time.Time `json:"window_to"`
	LastSegment string     `json:"last_segment,omitempty"` // up to here the WAL is unbroken
	// AtRisk is the age of the oldest write that is not in the bucket, in seconds.
	// It is 0 if all are, and null if nobody can tell.
	AtRisk *float64 `json:"seconds_at_risk"`
	Port   *vx.Port `json:"port"`
	// Guest is what the guest service says, or null if it does not answer. The
	// state does not depend on it.
	Guest *guest.Status `json:"guest"`
	// Copy is about the second bucket, or null if there is none.
	Copy *Copy `json:"copy"`
	// ZeroLoss is what the primary says about its second server, or null if the mode was
	// never prepared.
	ZeroLoss *zeroloss.State `json:"zero_loss"`
	// Standby is set on the second server.
	Standby *standby.Report `json:"standby"`
	// Warnings do not change the state.
	Warnings []string `json:"warnings,omitempty"`

	window *restore.Window
}

// Window returns the recovery window in words.
func (r Report) Window() string {
	if r.window == nil {
		return "none"
	}
	return r.window.String()
}

// Copy says how far the second bucket is behind the first.
type Copy struct {
	Missing int `json:"missing"` // backups and WAL segments that only the first bucket has
	// Behind is the age of the oldest of them, in seconds.
	Behind   float64    `json:"seconds_behind"`
	WindowTo *time.Time `json:"window_to"` // null if nothing can be restored from it
	Error    string     `json:"error,omitempty"`
}

func (c Copy) String() string {
	switch {
	case c.Error != "":
		return "not known: " + c.Error
	case c.WindowTo == nil:
		return "nothing can be restored from the second bucket yet"
	case c.Missing == 0:
		return "the second bucket has everything"
	}
	return fmt.Sprintf("the second bucket lacks the last %d objects, the oldest since %.0f s", c.Missing, c.Behind)
}

// copyLimit is how far behind the second bucket may be without a warning.
const copyLimit = 10 * time.Minute

func compare(ctx context.Context, second *store.Bucket, here restore.Archive) *Copy {
	there, err := restore.ReadArchive(ctx, second, here.Lineage)
	if err != nil {
		return &Copy{Error: err.Error()}
	}
	var c Copy
	var oldest time.Time
	missing := func(since time.Time) {
		c.Missing++
		if oldest.IsZero() || since.Before(oldest) {
			oldest = since
		}
	}
	for s, at := range here.Segments {
		if _, ok := there.Segments[s]; !ok {
			missing(at)
		}
	}
	names := map[string]bool{}
	for _, b := range there.Backups {
		names[b.Name] = true
	}
	for _, b := range here.Backups {
		if !names[b.Name] {
			missing(b.Finished)
		}
	}
	if c.Missing > 0 {
		c.Behind = max(0, time.Since(oldest).Seconds())
	}
	if plan, _, err := restore.Reach(there); err == nil {
		c.WindowTo = &plan.Window.To
	}
	return &c
}

// Get reads the database's records and archive from the bucket, and asks its
// machine for writes that are not there yet. The second bucket can be nil.
func Get(ctx context.Context, bucket, second *store.Bucket, machines vx.Machines, name string) (Report, error) {
	db, err := bucket.FindDatabase(ctx, name)
	if err != nil {
		return Report{}, err
	}
	lineage, err := bucket.GetLineage(ctx, db.CurrentLineage)
	if err != nil {
		return Report{}, fmt.Errorf("lineage %s: %w", db.CurrentLineage, err)
	}
	r := Report{Database: db.ID, Name: db.Name, Lineage: lineage.ID, Machine: lineage.OwnerMachine}
	if r.Running, err = machines.Running(ctx, r.Machine); err != nil {
		return Report{}, err
	}
	port, err := machines.FindPort(ctx, db.ID)
	if err != nil {
		return Report{}, err
	}
	if port.ID != "" {
		r.Port = &port
	}

	archive, err := restore.ReadArchive(ctx, bucket, lineage.ID)
	if err != nil {
		return Report{}, err
	}
	r.Backups = len(archive.Backups)
	for _, b := range archive.Backups {
		if r.LastBackup == nil || b.Finished.After(*r.LastBackup) {
			r.LastBackup = &b.Finished
		}
	}
	plan, gap, err := restore.Reach(archive)
	if err != nil && !errors.Is(err, restore.ErrNoBackup) && gap == nil {
		return Report{}, err
	}
	covered := err == nil
	if covered {
		r.window, r.WindowFrom, r.WindowTo, r.LastSegment = &plan.Window, &plan.Window.From, &plan.Window.To, plan.Through.String()
	}

	if r.Running {
		r.Guest, r.Warnings = askGuest(ctx, machines, r.Machine)
	}

	if second != nil {
		r.Copy = compare(ctx, second, archive)
		switch {
		case r.Copy.Error != "":
			r.Warnings = append(r.Warnings, "the second bucket cannot be read: "+r.Copy.Error)
		case r.Copy.Behind > copyLimit.Seconds():
			r.Warnings = append(r.Warnings, "the second bucket is behind: "+r.Copy.String())
		}
	}

	var askErr error
	if covered && r.Running {
		r.AtRisk, askErr = atRisk(ctx, machines, r.Machine, plan.Through, archive.Segments[plan.Through])
	}
	r.State, r.Reason = judge(covered, gap, r.Running, r.AtRisk, askErr)
	if r.Running {
		if err := r.askZeroLoss(ctx, machines); err != nil {
			r.Warnings = append(r.Warnings, "it is not known whether commits wait for a second server: "+err.Error())
		}
		return r, nil
	}
	if r.Standby, err = (standby.Runner{Machines: machines}).Look(ctx, name, bytesOf(db.Memory)); err != nil {
		return Report{}, fmt.Errorf("the standby on this server: %w", err)
	}
	if r.Standby != nil {
		r.State, r.Reason = StandbyReady, ""
		if len(r.Standby.Problems) > 0 {
			r.State, r.Reason = StandbyNotReady, strings.Join(r.Standby.Problems, "; ")
		}
	}
	return r, nil
}

func (r *Report) askZeroLoss(ctx context.Context, machines vx.Machines) error {
	out, code, err := machines.Exec(ctx, r.Machine, "postgres", "psql", "-U", "postgres", "-XAtc", zeroloss.StateQuery)
	if err != nil {
		return err
	}
	if code != 0 {
		return fmt.Errorf("psql returned %d: %s", code, out)
	}
	s, err := zeroloss.Parse(out)
	if err != nil || (!s.On && !s.Prepared) {
		return err
	}
	r.ZeroLoss = &s
	switch {
	case s.On && !s.Confirms():
		r.State, r.Reason = Blocked, fmt.Sprintf("the second server does not confirm commits, and %d of them wait, the oldest for %.0f s. If it does not come back, akuda zero-loss off %s lets them go on", s.Waiting, s.Oldest, r.Name)
	case !s.On:
		r.Warnings = append(r.Warnings, fmt.Sprintf("the zero-loss mode is prepared and not on, and %d MiB of WAL are kept for the second server", s.Behind>>20))
	}
	return nil
}

// bytesOf reads a size such as 512M or 1G.
func bytesOf(size string) int64 {
	n, _ := strconv.ParseInt(strings.TrimRight(size, "MGT"), 10, 64)
	return n << map[byte]int{'M': 20, 'G': 30, 'T': 40}[size[max(0, len(size)-1)]]
}

// guestPatience is short, because status must also answer without the service.
const guestPatience = 5 * time.Second

func askGuest(ctx context.Context, machines vx.Machines, machine string) (*guest.Status, []string) {
	ctx, cancel := context.WithTimeout(ctx, guestPatience)
	defer cancel()
	var s guest.Status
	err := machines.Call(ctx, machine, guest.Service, guest.StatusMethod, struct{}{}, &s)
	switch {
	case errors.Is(err, vx.ErrNoGuestServices):
		return nil, nil
	case err != nil:
		return nil, []string{"the guest service does not answer, so no base backups are taken by schedule"}
	}
	return &s, warnings(s)
}

func warnings(s guest.Status) (w []string) {
	if s.DiskSize > 0 && s.DiskFree < s.DiskSize/5 {
		w = append(w, fmt.Sprintf("only %d%% of the data disk is free", s.DiskFree*100/s.DiskSize))
	}
	if s.Backup.Error != "" {
		w = append(w, "the last base backup failed: "+s.Backup.Error)
	}
	return w
}

// judge never calls a database protected if that is not known.
func judge(covered bool, gap *restore.GapError, running bool, atRisk *float64, askErr error) (state, reason string) {
	switch {
	case !covered && gap != nil:
		return Unprotected, gap.Error()
	case !covered:
		return Unprotected, "there is no complete base backup in its lineage"
	case gap != nil:
		return Lagging, gap.Error()
	case !running:
		return Lagging, "its machine does not run, so writes that were not archived may be lost"
	case askErr != nil:
		return Lagging, "its Postgres does not say what is not archived: " + askErr.Error()
	case atRisk == nil:
		return Lagging, "it is not known what is not archived"
	case *atRisk > lagLimit.Seconds():
		return Lagging, fmt.Sprintf("the oldest write that is not archived is %.0f s old", *atRisk)
	}
	return Protected, ""
}

// atRiskQuery returns the age of the oldest commit that is not in the bucket.
//
// Postgres makes SEGMENT.ready when a segment is full and renames it to .done
// once it is archived, so the time of .done says when the segment ended. The
// times have whole seconds. A commit in the second after that end is not counted,
// because it can be in the segment. Such a commit still counts from the time its
// own segment is ready.
//
// Every .ready counts, also of a segment whose name is in the bucket. Somebody with
// the bucket's key can put a false object there, and Postgres then still has the
// only true one.
//
// A checkpoint can remove .done. Then the time of the upload stands in, which is
// later, and again the next .ready counts.
const atRiskQuery = `with ended as (
  select coalesce((select modification from pg_ls_archive_statusdir() where name = '%[1]s.done'), '%[2]s') + interval '1 second' as at
), waiting as (
  select min(modification) as at from pg_ls_archive_statusdir() where name ~ '^[0-9A-F]{24}\.ready$'
), last as (
  select xid::text::bigint as xid from pg_last_committed_xact()
), commits as (
  select min(c.at) as at from last, ended,
    lateral generate_series(greatest(3, last.xid - 200000), last.xid) x,
    lateral (select pg_xact_commit_timestamp(x::text::xid) as at) c
  where c.at > ended.at
)
select json_build_object('seconds', coalesce(extract(epoch from clock_timestamp() - least(commits.at, waiting.at)), 0)) from commits, waiting`

func atRisk(ctx context.Context, machines vx.Machines, machine string, through restore.Segment, uploaded time.Time) (*float64, error) {
	query := fmt.Sprintf(atRiskQuery, through, uploaded.UTC().Format(time.RFC3339Nano))
	out, code, err := machines.Exec(ctx, machine, "postgres", "psql", "-U", "postgres", "-XAtc", query)
	if err != nil {
		return nil, err
	}
	if code != 0 {
		return nil, fmt.Errorf("psql returned %d: %s", code, out)
	}
	return parseAtRisk(out)
}

func parseAtRisk(out string) (*float64, error) {
	var answer struct{ Seconds *float64 }
	if err := json.Unmarshal([]byte(out), &answer); err != nil || answer.Seconds == nil {
		return nil, fmt.Errorf("psql printed %q", out)
	}
	seconds := math.Max(0, *answer.Seconds)
	return &seconds, nil
}
