// Package restore rebuilds a database from its archive on a new machine.
package restore

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/linoxbt/akuda/internal/store"
)

// Archive is what a lineage holds, as far as a restore needs to know.
type Archive struct {
	Lineage  string
	Backups  []Backup
	Segments map[Segment]time.Time // when each WAL segment was archived
}

// Backup is a finished base backup. Recovery from it needs the WAL from First
// to Last at least.
type Backup struct {
	Name        string
	First, Last Segment
	Finished    time.Time
}

// Segment is a WAL segment of 16 MB, the size that initdb sets by default.
type Segment struct {
	Timeline uint32
	Number   uint64
}

const segmentsPerLog = 1 << 32 / (16 << 20)

func (s Segment) String() string {
	return fmt.Sprintf("%08X%08X%08X", s.Timeline, s.Number/segmentsPerLog, s.Number%segmentsPerLog)
}

// Next is the segment after s on the same timeline.
func (s Segment) Next() Segment { return Segment{s.Timeline, s.Number + 1} }

var segmentName = regexp.MustCompile(`^[0-9A-F]{8}[0-9A-F]{8}000000[0-9A-F]{2}$`)

// ParseSegment reads a segment's file name.
func ParseSegment(name string) (Segment, bool) {
	if !segmentName.MatchString(name) {
		return Segment{}, false
	}
	timeline, _ := strconv.ParseUint(name[:8], 16, 32)
	log, _ := strconv.ParseUint(name[8:16], 16, 64)
	low, _ := strconv.ParseUint(name[16:], 16, 64)
	return Segment{uint32(timeline), log*segmentsPerLog + low}, true
}

const sentinelSuffix = "_backup_stop_sentinel.json"

// ReadArchive lists a lineage's archive. WAL-G writes a backup's sentinel last,
// so a backup without one did not finish and is left out.
func ReadArchive(ctx context.Context, bucket *store.Bucket, lineage string) (Archive, error) {
	return ReadArchiveBefore(ctx, bucket, lineage, nil)
}

// ReadArchiveBefore leaves out what the bucket got after a moment, if one is given. The
// bucket sets that time, so whoever adds an object cannot choose it.
func ReadArchiveBefore(ctx context.Context, bucket *store.Bucket, lineage string, before *time.Time) (Archive, error) {
	late := func(o store.Object) bool { return before != nil && o.LastModified.After(*before) }
	a := Archive{Lineage: lineage, Segments: map[Segment]time.Time{}}
	root := "akuda/v1/lineages/" + lineage + "/walg/"

	wal, err := bucket.List(ctx, root+"wal_005/")
	if err != nil {
		return a, err
	}
	for _, o := range wal {
		if late(o) {
			continue
		}
		name, _, _ := strings.Cut(strings.TrimPrefix(o.Key, root+"wal_005/"), ".")
		// The other files are history, backup labels and the partial segment that
		// a promotion leaves: SEGMENT.partial.zst.
		if s, ok := ParseSegment(name); ok && strings.Count(o.Key[len(root):], ".") == 1 {
			a.Segments[s] = o.LastModified
		}
	}

	backups, err := bucket.List(ctx, root+"basebackups_005/")
	if err != nil {
		return a, err
	}
	for _, o := range backups {
		name, ok := strings.CutSuffix(strings.TrimPrefix(o.Key, root+"basebackups_005/"), sentinelSuffix)
		if !ok || strings.Contains(name, "/") || late(o) {
			continue
		}
		var s struct {
			StartWalFileName string
			EndWalFileName   string
			FinishTime       time.Time
		}
		if err := bucket.GetJSON(ctx, o.Key, &s); err != nil {
			return a, err
		}
		first, ok1 := ParseSegment(s.StartWalFileName)
		last, ok2 := ParseSegment(s.EndWalFileName)
		if !ok1 || !ok2 || s.FinishTime.IsZero() {
			return a, fmt.Errorf("%s does not say which WAL the backup needs", o.Key)
		}
		a.Backups = append(a.Backups, Backup{Name: name, First: first, Last: last, Finished: s.FinishTime})
	}
	return a, nil
}
