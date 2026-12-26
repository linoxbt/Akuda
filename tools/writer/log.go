package main

import (
	"bytes"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"
)

// Row is one numbered row. At is the database's clock while it inserted the row,
// so just before the commit.
type Row struct {
	N  int64
	At time.Time
}

// readLog returns the confirmed rows, and the length of the file up to its last
// complete line. A writer that was killed can leave part of a line.
func readLog(file string) (rows []Row, length int64, err error) {
	raw, err := os.ReadFile(file)
	if err != nil {
		return nil, 0, err
	}
	raw = raw[:bytes.LastIndexByte(raw, '\n')+1]
	for line := range strings.Lines(string(raw)) {
		number, at, _ := strings.Cut(strings.TrimSpace(line), " ")
		n, err1 := strconv.ParseInt(number, 10, 64)
		t, err2 := time.Parse(time.RFC3339Nano, at)
		if err1 != nil || err2 != nil || n != int64(len(rows))+1 {
			return nil, 0, fmt.Errorf("%s: line %d is not row %d", file, len(rows)+1, len(rows)+1)
		}
		rows = append(rows, Row{n, t})
	}
	return rows, int64(len(raw)), nil
}

func (r Row) String() string {
	return fmt.Sprintf("%d %s\n", r.N, r.At.UTC().Format(time.RFC3339Nano))
}
