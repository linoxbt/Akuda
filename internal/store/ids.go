package store

import (
	"crypto/rand"
	"encoding/binary"
	"time"
)

// These return new IDs with a ULID in them: time first, then chance.
func NewLineageID(now time.Time) string { return "lin_" + ulid(now) }

func NewDatabaseID(now time.Time) string { return "db_" + ulid(now) }

// NewForkID and NewDrillID name what has no lineage of its own.
func NewForkID(now time.Time) string { return "frk_" + ulid(now) }

func NewDrillID(now time.Time) string { return "drl_" + ulid(now) }

func ulid(now time.Time) string {
	const digits = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"
	var raw [16]byte
	binary.BigEndian.PutUint64(raw[:8], uint64(now.UnixMilli())<<16)
	rand.Read(raw[6:])
	high, low := binary.BigEndian.Uint64(raw[:8]), binary.BigEndian.Uint64(raw[8:])
	id := make([]byte, 26)
	for i := 25; i >= 0; i-- {
		id[i] = digits[low&31]
		low = low>>5 | high<<59
		high >>= 5
	}
	return string(id)
}
