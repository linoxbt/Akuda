// Command walbench measures how fast WAL reaches the archive. It is for tests only:
// no part of Akuda uses it.
package main

import (
	"fmt"
	"os"
	"strconv"
)

const usage = `usage:
  walbench load BYTES LOG       copy BYTES of rows into the database in DATABASE_URL.
                                They are the same rows every time. LOG gets a line
                                for each confirmed batch
  walbench batches              print which batches the database in DATABASE_URL has
  walbench watch FILE           inside a database's machine: write a line of
                                measurements to FILE five times a second
  walbench sum FILE FROM MID TO SEGMENT-BYTES
                                sum up FILE. The load ran from FROM to MID, and all
                                was archived at TO, in seconds since 1970
  walbench push N PATH          an archive_command that keeps up to N pushes under
                                way. A trial for measuring, not safe for real use`

func main() {
	args := os.Args[1:]
	var err error
	switch {
	case len(args) == 3 && args[0] == "load":
		var n int64
		if n, err = strconv.ParseInt(args[1], 10, 64); err == nil {
			err = load(os.Getenv("DATABASE_URL"), n, args[2])
		}
	case len(args) == 1 && args[0] == "batches":
		err = batches(os.Getenv("DATABASE_URL"))
	case len(args) == 2 && args[0] == "watch":
		err = watch(args[1])
	case len(args) == 6 && args[0] == "sum":
		err = sum(args[1], args[2:])
	case len(args) == 3 && args[0] == "push":
		var n int
		if n, err = strconv.Atoi(args[1]); err == nil {
			err = push(n, args[2])
		}
	case len(args) == 3 && args[0] == "one": // started by push
		one(args[1], args[2])
	default:
		err = fmt.Errorf("%s", usage)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "walbench:", err)
		os.Exit(1)
	}
}
