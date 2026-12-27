package restore

import (
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/linoxbt/akuda/internal/store"
)

// Plan is what a restore will use.
type Plan struct {
	Lineage string
	Backup  Backup
	// Through is the last segment that recovery can reach without a gap.
	Through Segment
	// Gap is set if WAL is missing right after Through. The target can lie in it,
	// because a segment's data can be older than the time of its upload. Only
	// recovery can tell.
	Gap    *GapError
	Window Window
}

// Window is the time range that a lineage can be restored to.
type Window struct {
	From, To time.Time
}

func (w Window) String() string {
	// Rounded inwards, so that both ends can be used as they are printed.
	from := w.From.Add(time.Second - 1).Truncate(time.Second)
	if w.To.Before(from) {
		return "the end of its backup, " + from.UTC().Format(time.RFC3339) + ", and no later time until more WAL is archived"
	}
	return from.UTC().Format(time.RFC3339) + " to " + w.To.UTC().Format(time.RFC3339)
}

// OutsideWindowError means that the archive does not reach the target.
type OutsideWindowError struct {
	Target  time.Time
	Lineage string
	Window  Window
}

func (e *OutsideWindowError) Error() string {
	return fmt.Sprintf("%s is outside the window of %s, which is %s", e.Target.UTC().Format(time.RFC3339), e.Lineage, e.Window)
}

// GapError means that WAL is missing before the point to restore to.
type GapError struct {
	Lineage string
	Backup  string
	Missing Segment
}

func (e *GapError) Error() string {
	return fmt.Sprintf("WAL segment %s is missing from %s, and recovery from %s needs it", e.Missing, e.Lineage, e.Backup)
}

// ErrNoBackup means that a lineage has no backup that can be restored.
var ErrNoBackup = errors.New("no base backup with all of its WAL")

// errNotYet means that the database did not exist at the target.
var errNotYet = errors.New("did not exist")

// LineageAt returns the lineage that was current at the target, or the current
// one if there is no target.
func LineageAt(db store.Database, target *time.Time) (string, error) {
	if target == nil {
		return db.CurrentLineage, nil
	}
	found, since := "", time.Time{}
	for _, t := range db.History {
		if !t.From.After(*target) && !t.From.Before(since) {
			found, since = t.Lineage, t.From
		}
	}
	if found == "" {
		return "", fmt.Errorf("%s %w at %s", db.Name, errNotYet, target.UTC().Format(time.RFC3339))
	}
	return found, nil
}

// Choose picks the newest backup from which the WAL is unbroken up to the target.
// No target means the end of the archive.
//
// A segment that is missing at the very end looks the same as one that was never
// archived. Only the lost database could tell them apart.
func Choose(a Archive, target *time.Time) (Plan, error) {
	if err := oneTimeline(a); err != nil {
		return Plan{}, err
	}
	backups := slices.Clone(a.Backups)
	slices.SortFunc(backups, func(x, y Backup) int { return x.Finished.Compare(y.Finished) })
	var newest Segment
	for s := range a.Segments {
		if s.Number > newest.Number {
			newest = s
		}
	}

	var plan Plan
	var window Window
	var gap *GapError
	for _, b := range backups {
		missing := b.First
		for a.has(missing) {
			missing = missing.Next()
		}
		early := target == nil || !b.Finished.After(*target)
		if early && missing.Number < newest.Number {
			gap = &GapError{a.Lineage, b.Name, missing}
		}
		if missing.Number <= b.Last.Number {
			continue // not even the backup's own WAL is complete
		}
		through := Segment{missing.Timeline, missing.Number - 1}
		end := a.Segments[through]
		if window.From.IsZero() {
			window.From = b.Finished
		}
		if end.After(window.To) {
			window.To = end
		}
		// A segment holds nothing newer than the time at which it was archived.
		reaches := through == newest
		if target != nil {
			reaches = !end.Before(*target)
		}
		if early && reaches {
			plan = Plan{Lineage: a.Lineage, Backup: b, Through: through}
			if missing.Number < newest.Number {
				plan.Gap = &GapError{a.Lineage, b.Name, missing}
			}
		}
	}

	switch {
	case plan.Backup.Name != "":
		plan.Window = window
		return plan, nil
	case gap != nil && (target == nil || !a.Segments[newest].Before(*target)):
		return Plan{}, gap
	case target == nil || window.From.IsZero():
		return Plan{}, fmt.Errorf("%s: %w", a.Lineage, ErrNoBackup)
	}
	return Plan{}, &OutsideWindowError{*target, a.Lineage, window}
}

// Reach returns what the newest usable backup and the unbroken WAL after it can
// restore, and the gap that ends it, if there is one.
func Reach(a Archive) (Plan, *GapError, error) {
	plan, err := Choose(a, nil)
	var gap, first *GapError
	for errors.As(err, &gap) {
		if first == nil || gap.Missing.Number < first.Missing.Number {
			first = gap
		}
		// Look again at what was before the gap.
		before := Archive{Lineage: a.Lineage, Backups: a.Backups, Segments: map[Segment]time.Time{}}
		for s, archived := range a.Segments {
			if s.Number < gap.Missing.Number {
				before.Segments[s] = archived
			}
		}
		if len(before.Segments) == len(a.Segments) {
			return Plan{}, first, err
		}
		a = before
		plan, err = Choose(a, nil)
	}
	return plan, first, err
}

func (a Archive) has(s Segment) bool {
	_, ok := a.Segments[s]
	return ok
}

// oneTimeline refuses an archive with several timelines, because recovery
// follows only one. A lineage has one owner for life, which starts on a timeline
// and stays on it, so this should not happen.
func oneTimeline(a Archive) error {
	seen := map[uint32]bool{}
	for s := range a.Segments {
		seen[s.Timeline] = true
	}
	for _, b := range a.Backups {
		seen[b.First.Timeline], seen[b.Last.Timeline] = true, true
	}
	if len(seen) > 1 {
		return fmt.Errorf("%s holds WAL of %d timelines, which is not supported", a.Lineage, len(seen))
	}
	return nil
}
