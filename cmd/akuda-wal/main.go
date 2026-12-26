// Command akuda-wal moves WAL between Postgres and the archive. Postgres runs
// it as archive_command and restore_command.
package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/linoxbt/akuda/internal/gateway"
	"github.com/linoxbt/akuda/internal/walg"
)

const usage = `usage:
  akuda-wal push FILE          archive a WAL file (archive_command)
  akuda-wal fetch NAME FILE    get a WAL file (restore_command)
  akuda-wal backup             take a base backup of $PGDATA
  akuda-wal fetch-backup NAME  write a base backup, or LATEST, to $PGDATA
  akuda-wal identity           wait until this machine owns a lineage
  akuda-wal check-new          fail if this machine's archive is in use`

func main() {
	args := os.Args[1:]
	switch {
	case len(args) == 2 && args[0] == "push":
		run, err := walgFor(pushLineage)
		if err != nil {
			logf("cannot push %s: %v", args[1], err)
			os.Exit(exitRetry)
		}
		os.Exit(push(run, args[1]))

	case len(args) == 3 && args[0] == "fetch":
		run, err := walgFor(fetchLineage)
		if err != nil {
			logf("cannot fetch %s: %v", args[1], err)
			os.Exit(exitAbort)
		}
		os.Exit(fetch(run, time.Sleep, args[1], args[2]))

	case len(args) == 1 && args[0] == "backup":
		environ, err := environFor(pushLineage)
		exitOn(err)
		exitOnCode(walg.PushBackup(context.Background(), environ, os.Getenv("PGDATA")))

	case len(args) == 2 && args[0] == "fetch-backup":
		environ, err := environFor(fetchLineage)
		exitOn(err)
		exitOnCode(walg.FetchBackup(context.Background(), environ, args[1], os.Getenv("PGDATA")))

	case len(args) == 1 && args[0] == "identity":
		c, err := walg.FromEnv()
		if err == nil {
			err = waitForIdentity(c.Gateway)
		}
		exitOn(err)

	case len(args) == 1 && args[0] == "check-new":
		c, err := walg.FromEnv()
		exitOn(err)
		id, err := readIdentity()
		exitOn(err)
		lineage, err := pushLineage(id)
		exitOn(err)
		exitOn(checkArchiveEmpty(c.Gateway, c.Bucket, lineage))

	default:
		logf("%s", usage)
		// 255 and not 2: a restore_command with a typing error must not end
		// recovery.
		os.Exit(exitAbort)
	}
}

func walgFor(pick func(gateway.Identity) (string, error)) (runner, error) {
	environ, err := environFor(pick)
	if err != nil {
		return nil, err
	}
	return func(ctx context.Context, args ...string) (int, error) {
		if args[0] == "wal-push" {
			return walg.Push(ctx, environ, args[1])
		}
		return walg.Fetch(ctx, environ, args[1], args[2])
	}, nil
}

// environFor returns WAL-G's environment for the lineage that pick chooses.
func environFor(pick func(gateway.Identity) (string, error)) ([]string, error) {
	c, err := walg.FromEnv()
	if err != nil {
		return nil, err
	}
	id, err := readIdentity()
	if err != nil {
		return nil, err
	}
	lineage, err := pick(id)
	if err != nil {
		return nil, err
	}
	return c.Environ(lineage)
}

func exitOnCode(code int, err error) {
	if err == nil && code != 0 {
		err = fmt.Errorf("wal-g returned %d", code)
	}
	exitOn(err)
}

func exitOn(err error) {
	if err != nil {
		logf("%v", err)
		os.Exit(1)
	}
}
