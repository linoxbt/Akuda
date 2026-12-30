package main

import (
	"context"
	"fmt"
	"os"
	"time"
)

// What akuda-wal returns to Postgres.
//
// For restore_command, 1 means "the archive does not have this file", which
// ends recovery and promotes the database. Postgres aborts recovery on a code
// above 128. So every doubt is 255.
const (
	exitOK      = 0
	exitMissing = 1
	exitAbort   = 255

	// For archive_command any failure makes Postgres keep the file and try
	// again. A code above 128 would also restart its archiver.
	exitRetry = 1
)

// walgMissing is what WAL-G returns if a file is not in the archive, and only
// then.
const walgMissing = 74

const attemptTimeout = 10 * time.Minute

// The two ways to push, as a runner's first argument.
const (
	unasked = "wal-push without asking whether the object exists"
	asked   = "wal-push"
)

// runner runs WAL-G and returns its exit code.
type runner func(ctx context.Context, args ...string) (int, error)

// push uploads without asking first, because nearly every segment is new. Whatever
// goes wrong, the second attempt asks: only that can tell a segment that is already
// saved, after an answer that was lost, from another one with the same name.
func push(run runner, path string) int {
	code, err := pushOnce(run, unasked, path)
	if code == 0 && err == nil {
		return exitOK
	}
	logf("push of %s without asking first failed: wal-g returned %d, error %v. Asking what is there", path, code, err)
	code, err = pushOnce(run, asked, path)
	if code == 0 && err == nil {
		return exitOK
	}
	logf("push of %s failed: wal-g returned %d, error %v. Postgres will try again", path, code, err)
	return exitRetry
}

func pushOnce(run runner, how, path string) (int, error) {
	ctx, cancel := context.WithTimeout(context.Background(), attemptTimeout)
	defer cancel()
	return run(ctx, how, path)
}

// Five retries over 63 seconds. virtax waits up to 30 seconds before it starts
// a gateway again that keeps ending, and a restore must outlast that.
var retryDelays = []time.Duration{1 * time.Second, 2 * time.Second, 5 * time.Second, 15 * time.Second, 40 * time.Second}

func fetch(run runner, sleep func(time.Duration), name, path string) int {
	for attempt := 0; ; attempt++ {
		code, err := fetchOnce(run, name, path)
		if code == exitOK || code == exitMissing {
			return code
		}
		if attempt == len(retryDelays) {
			logf("fetch of %s failed %d times, last with: %v. Recovery must stop here", name, attempt+1, err)
			return exitAbort
		}
		logf("fetch of %s failed: %v. Next attempt in %s", name, err, retryDelays[attempt])
		sleep(retryDelays[attempt])
	}
}

func fetchOnce(run runner, name, path string) (int, error) {
	// WAL-G refuses to write over a file, and leaves a part of one when a
	// download breaks off.
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return exitAbort, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), attemptTimeout)
	defer cancel()
	code, err := run(ctx, "wal-fetch", name, path)
	switch {
	case err != nil:
	case code == walgMissing:
		return exitMissing, nil
	case code != 0:
		err = fmt.Errorf("wal-g returned %d", code)
	default:
		// If the command succeeds and the file is not there, Postgres takes it
		// for the end of the archive.
		info, statErr := os.Stat(path)
		if statErr == nil && info.Size() > 0 {
			return exitOK, nil
		}
		err = fmt.Errorf("wal-g reported success but wrote no data")
	}
	os.Remove(path)
	return exitAbort, err
}

func logf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "akuda-wal: "+format+"\n", args...)
}
