package store

import (
	"testing"
	"time"

	"github.com/linoxbt/akuda/internal/policy"
)

func TestIDs(t *testing.T) {
	now := time.Date(2026, 12, 27, 10, 0, 0, 0, time.UTC)
	a, b, later := NewLineageID(now), NewLineageID(now), NewLineageID(now.Add(time.Millisecond))
	if a == b || a[:14] != b[:14] || later <= a {
		t.Errorf("%s %s %s", a, b, later)
	}
	if !policy.ValidLineageID(a) {
		t.Errorf("%s is not valid", a)
	}
	if _, err := databaseKey(NewDatabaseID(now)); err != nil {
		t.Error(err)
	}
}
