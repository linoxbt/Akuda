package restore

import (
	"errors"
	"fmt"
	"math/rand"
	"testing"
	"time"

	"github.com/linoxbt/akuda/internal/store"
)

// objectsOf is what the bucket would list for an archive.
func objectsOf(a Archive) (all []store.Object) {
	root := lineageRoot(a.Lineage)
	for s, at := range a.Segments {
		all = append(all, store.Object{Key: root + "wal_005/" + s.String() + ".zst", LastModified: at})
	}
	for _, b := range a.Backups {
		all = append(all, store.Object{Key: root + "basebackups_005/" + b.Name + sentinelSuffix, LastModified: b.Finished},
			store.Object{Key: root + "basebackups_005/" + b.Name + "/part", LastModified: b.Finished})
	}
	return all
}

// Whatever the archive looks like, with gaps and backups in any place, every moment in the
// window that could be restored can still be restored.
func TestPruneNeverTakesWhatTheWindowNeeds(t *testing.T) {
	chance := rand.New(rand.NewSource(1))
	deleted, kept := 0, 0
	for round := range 5000 {
		a := Archive{Lineage: "lin", Segments: map[Segment]time.Time{}}
		last := 5 + chance.Intn(40)
		for i := 1; i <= last; i++ {
			if chance.Intn(25) > 0 {
				a.Segments[Segment{1, uint64(i)}] = *at(i * 10)
			}
		}
		for i := 1; i < last; i++ {
			if chance.Intn(6) == 0 {
				first := uint64(i)
				a.Backups = append(a.Backups, Backup{Name: fmt.Sprint("b", i), First: Segment{1, first}, Last: Segment{1, first + uint64(chance.Intn(2))}, Finished: *at(i*10 + chance.Intn(20))})
			}
		}
		n := need{from: *at(chance.Intn(last*10 + 50))}
		if chance.Intn(3) == 0 {
			n.until = n.from.Add(time.Duration(chance.Intn(200)) * time.Minute)
		}
		p, err := prune(a, objectsOf(a), n, *at(100000))
		if err != nil {
			t.Fatalf("round %d: %v", round, err)
		}
		deleted += p.Objects
		kept += len(objectsOf(a)) - p.Objects
	}
	if deleted < 5000 || kept < 5000 {
		t.Errorf("deleted %d and kept %d, so this shows little", deleted, kept)
	}
}

// The check must notice a bad list, whoever made it.
func TestPruneCheckNoticesABadList(t *testing.T) {
	a := archive(1, 9, nil, backup("old", 1, 1), backup("new", 5, 5))
	p := Pruning{Lineage: a.Lineage}
	for _, o := range objectsOf(a) {
		if o.Key == lineageRoot(a.Lineage)+"wal_005/"+(Segment{1, 6}).String()+".zst" {
			p.wal = append(p.wal, o)
		}
	}
	if len(p.wal) != 1 {
		t.Fatal("the segment is not there")
	}
	if err := p.check(a, need{from: *at(0)}); !errors.Is(err, ErrPrune) {
		t.Errorf("got %v", err)
	}
}

func TestNeeds(t *testing.T) {
	db := store.Database{History: []store.Tenure{{Lineage: "a", From: *at(0)}, {Lineage: "b", From: *at(100)}, {Lineage: "c", From: *at(200)}}}
	got := needs(db, *at(150))
	if !got["a"].nothing || got["b"].nothing || !got["b"].from.Equal(*at(150)) || !got["b"].until.Equal(*at(200)) || !got["c"].from.Equal(*at(200)) || !got["c"].until.IsZero() {
		t.Errorf("%+v", got)
	}
}
