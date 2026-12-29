package restore

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/linoxbt/akuda/internal/store"
)

// ErrPrune means that a list of objects to delete failed its own check.
var ErrPrune = errors.New("the check before deleting failed, so nothing was deleted")

// pruneSlack is how old what looks like an unfinished backup must be.
const pruneSlack = 24 * time.Hour

// Pruning is what prune does to one lineage.
type Pruning struct {
	Lineage string `json:"lineage"`
	// Keeps is the oldest backup that stays, or "" if the lineage is not needed.
	Keeps   string `json:"keeps"`
	Backups int    `json:"backups"` // to delete
	Objects int    `json:"objects"`
	Bytes   int64  `json:"bytes"`
	Note    string `json:"note,omitempty"`
	// These are filled in once it has deleted.
	Deleted int  `json:"deleted"`
	Locked  bool `json:"locked"` // a bucket lock stopped it

	old   []oldBackup
	wal   []store.Object // of old, in order
	limit uint64         // WAL from here on stays
}

type oldBackup struct {
	Backup
	sentinel store.Object
	files    []store.Object
}

// need says which part of a lineage a restore can still be asked for.
type need struct {
	from    time.Time
	until   time.Time // zero for the current lineage
	nothing bool
}

// needs works that out for each lineage of a database, for a window that begins at start.
func needs(db store.Database, start time.Time) map[string]need {
	all := map[string]need{}
	for i, t := range db.History {
		n := need{from: start}
		if t.From.After(start) {
			n.from = t.From
		}
		if i+1 < len(db.History) {
			n.until = db.History[i+1].From
			n.nothing = !n.until.After(start)
		}
		all[t.Lineage] = n
	}
	return all
}

// prune picks what a lineage can lose. It keeps the newest backup from which the start
// of the window can be restored, and everything after it.
func prune(a Archive, objects []store.Object, n need, now time.Time) (Pruning, error) {
	p := Pruning{Lineage: a.Lineage, limit: ^uint64(0)}
	root := lineageRoot(a.Lineage)
	var keep Backup
	if !n.nothing {
		plan, err := Choose(a, &n.from)
		var outside *OutsideWindowError
		if errors.As(err, &outside) && n.from.After(outside.Window.To) {
			// Nothing was written since. The latest state is all that is asked for.
			plan, _, err = Reach(a)
		}
		if err != nil {
			p.Note = "keeps everything: " + err.Error()
			return p, nil
		}
		keep = plan.Backup
		p.Keeps, p.limit = keep.Name, keep.First.Number
	}

	named := map[string]*oldBackup{}
	stays := map[string]bool{}
	for _, b := range a.Backups {
		if n.nothing || b.Finished.Before(keep.Finished) {
			named[b.Name] = &oldBackup{Backup: b}
			continue
		}
		stays[b.Name] = true
		p.limit = min(p.limit, b.First.Number)
	}
	newest := map[string]time.Time{} // of a backup without a sentinel
	parts := map[string][]store.Object{}
	for _, o := range objects {
		if name, ok := strings.CutPrefix(o.Key, root+"basebackups_005/"); ok {
			if b, ok := strings.CutSuffix(name, sentinelSuffix); ok && named[b] != nil {
				named[b].sentinel = o
				continue
			}
			folder, _, ok := strings.Cut(name, "/")
			switch {
			case !ok || stays[folder]:
			case named[folder] != nil:
				named[folder].files = append(named[folder].files, o)
			default:
				parts[folder] = append(parts[folder], o)
				if o.LastModified.After(newest[folder]) {
					newest[folder] = o.LastModified
				}
			}
		} else if name, ok := strings.CutPrefix(o.Key, root+"wal_005/"); ok {
			segment, _, _ := strings.Cut(name, ".")
			if s, ok := ParseSegment(segment); ok && s.Number < p.limit {
				p.wal = append(p.wal, o)
			}
		}
	}
	for _, b := range named {
		p.old = append(p.old, *b)
	}
	slices.SortFunc(p.old, func(x, y oldBackup) int { return x.Finished.Compare(y.Finished) })
	p.Backups = len(p.old)
	for folder, files := range parts {
		if at := newest[folder]; now.Sub(at) > pruneSlack && (n.nothing || at.Before(keep.Finished)) {
			p.old = append(p.old, oldBackup{files: files}) // it never finished
		}
	}
	for _, o := range p.all() {
		p.Objects++
		p.Bytes += o.Size
	}
	return p, p.check(a, n)
}

func (p Pruning) all() (all []store.Object) {
	for _, b := range p.old {
		if b.sentinel.Key != "" {
			all = append(all, b.sentinel)
		}
		all = append(all, b.files...)
	}
	return append(all, p.wal...)
}

// check looks at the archive as it would be, and makes sure that each moment that can be
// restored now can be restored then. It does not trust the way the list was made.
func (p Pruning) check(a Archive, n need) error {
	after := Archive{Lineage: a.Lineage, Segments: map[Segment]time.Time{}}
	gone := map[string]bool{}
	for _, o := range p.all() {
		gone[o.Key] = true
	}
	root := lineageRoot(a.Lineage)
	for _, b := range a.Backups {
		if !gone[root+"basebackups_005/"+b.Name+sentinelSuffix] {
			after.Backups = append(after.Backups, b)
		}
	}
	walGone := map[Segment]bool{}
	for _, o := range p.wal {
		name, _, _ := strings.Cut(strings.TrimPrefix(o.Key, root+"wal_005/"), ".")
		if s, ok := ParseSegment(name); ok {
			walGone[s] = true
		}
	}
	for s, at := range a.Segments {
		if !walGone[s] {
			after.Segments[s] = at
		}
	}
	if n.nothing {
		return nil
	}
	moments := []time.Time{n.from}
	for _, b := range a.Backups {
		moments = append(moments, b.Finished)
	}
	for _, at := range a.Segments {
		moments = append(moments, at)
	}
	for _, t := range moments {
		if t.Before(n.from) || !n.until.IsZero() && !t.Before(n.until) {
			continue
		}
		if _, err := Choose(a, &t); err != nil {
			continue
		}
		if _, err := Choose(after, &t); err != nil {
			return fmt.Errorf("%w: %s could no longer be restored to %s: %w", ErrPrune, a.Lineage, t.UTC().Format(time.RFC3339Nano), err)
		}
	}
	if n.until.IsZero() {
		was, _, err := Reach(a)
		if err == nil {
			now, _, err := Reach(after)
			if err != nil || now.Through != was.Through {
				return fmt.Errorf("%w: the latest state of %s could no longer be restored", ErrPrune, a.Lineage)
			}
		}
	}
	return nil
}

func lineageRoot(lineage string) string { return "akuda/v1/lineages/" + lineage + "/walg/" }

// Prune deletes what is older than the window that begins at start, or only says what
// that is. With o.FromCopy it looks at the second bucket and deletes there.
func (r Runner) Prune(ctx context.Context, o Options, start time.Time, really bool) ([]Pruning, error) {
	bucket, err := r.source(o)
	if err != nil {
		return nil, err
	}
	db, _, err := r.load(ctx, o)
	if err != nil {
		return nil, err
	}
	reading, err := readers(ctx, r.Bucket)
	if err != nil {
		return nil, err
	}
	wanted := needs(db, start)
	var all []Pruning
	for _, t := range db.History {
		if user := reading[t.Lineage]; user != "" {
			all = append(all, Pruning{Lineage: t.Lineage, Note: "keeps everything: machine " + user + " may read it, for a restore or a drill"})
			continue
		}
		objects, err := bucket.List(ctx, lineageRoot(t.Lineage))
		if err != nil {
			return all, err
		}
		if len(objects) == 0 {
			continue
		}
		archive, err := ReadArchive(ctx, bucket, t.Lineage)
		if err != nil {
			return all, err
		}
		p, err := prune(archive, objects, wanted[t.Lineage], time.Now())
		if err != nil {
			return all, err
		}
		all = append(all, p)
	}
	if !really {
		return all, nil
	}
	for i := range all {
		if err := all[i].run(ctx, bucket); err != nil {
			return all, err
		}
	}
	return all, nil
}

// readers maps each lineage to a machine that may read it now without owning it.
func readers(ctx context.Context, b *store.Bucket) (map[string]string, error) {
	machines, err := b.Machines(ctx)
	if err != nil {
		return nil, err
	}
	reading := map[string]string{}
	for _, m := range machines {
		if m.ReadUntil != nil && time.Now().Before(*m.ReadUntil) {
			for _, l := range m.Read {
				reading[l] = m.Machine
			}
		}
	}
	return reading, nil
}

const deletesAtOnce = 8

// run deletes. A backup's sentinel goes first, so that what is left of a backup after an
// interrupt does not look whole. From the first backup that is locked on, all stay.
func (p *Pruning) run(ctx context.Context, bucket *store.Bucket) error {
	var mu sync.Mutex
	remove := func(ctx context.Context, o store.Object) error {
		err := bucket.DeleteArchived(ctx, o.Key)
		mu.Lock()
		defer mu.Unlock()
		if errors.Is(err, store.ErrLocked) {
			p.Locked = true
			return nil
		}
		if err == nil {
			p.Deleted++
		}
		return err
	}
	limit := p.limit
	for _, b := range p.old {
		if b.sentinel.Key != "" {
			if err := remove(ctx, b.sentinel); err != nil {
				return err
			}
			if p.Locked {
				limit = min(limit, b.First.Number)
				break
			}
		}
		if err := store.Each(ctx, deletesAtOnce, b.files, remove); err != nil {
			return err
		}
	}
	var wal []store.Object
	for _, o := range p.wal {
		name, _, _ := strings.Cut(strings.TrimPrefix(o.Key, lineageRoot(p.Lineage)+"wal_005/"), ".")
		if s, ok := ParseSegment(name); ok && s.Number < limit {
			wal = append(wal, o)
		}
	}
	return store.Each(ctx, deletesAtOnce, wal, remove)
}
