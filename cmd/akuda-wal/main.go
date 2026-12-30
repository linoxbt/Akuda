// Command akuda-wal moves WAL between Postgres and the archive. Postgres runs
// it as archive_command and restore_command.
package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/linoxbt/akuda/internal/gateway"
	"github.com/linoxbt/akuda/internal/identity"
	"github.com/linoxbt/akuda/internal/walg"
)

const usage = `usage:
  akuda-wal push FILE          archive a WAL file (archive_command)
  akuda-wal fetch NAME FILE    get a WAL file (restore_command)
  akuda-wal backup             take a base backup of $PGDATA
  akuda-wal fetch-backup NAME  write a base backup, or LATEST, to $PGDATA
  akuda-wal identity           wait until this machine has a record
  akuda-wal check-new          fail if this machine must not begin a new database
  akuda-wal role               print owner or none, as of the last start
  akuda-wal tls-request        make a new key for Postgres and print a signing request
  akuda-wal tls-install CERT   use that key with this certificate, in base64
  akuda-wal zero-loss ...      prepare [VERIFIER], enable or disable waiting for a second server
  akuda-wal old-primary        keep writers away if another server has taken over
  akuda-wal fetch-received NAME FILE   get a WAL file as a standby (restore_command)
  akuda-wal replayed NAME      say whether a standby has replayed all WAL up to this file`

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
		exitOn(settleTimeline())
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
		id, err := identity.Read()
		exitOn(err)
		if id.Own == nil && os.Getenv("AKUDA_RESTORE_BACKUP") != "" {
			return // a drill, which has no archive of its own
		}
		lineage, err := pushLineage(id)
		exitOn(err)
		exitOn(checkArchiveEmpty(c.Gateway, c.Bucket, lineage))

	case len(args) == 1 && args[0] == "role":
		id, err := identity.Read()
		exitOn(err)
		if id.Own == nil {
			fmt.Println("none")
		} else {
			fmt.Println("owner")
		}

	case len(args) == 1 && args[0] == "tls-request":
		exitOn(tlsRequest())

	case len(args) == 2 && args[0] == "tls-install":
		exitOn(tlsInstall(args[1]))

	case len(args) > 1 && args[0] == "zero-loss":
		exitOn(zeroLoss(args[1:]))

	case len(args) == 1 && args[0] == "old-primary":
		exitOn(oldPrimary(20 * time.Second))

	case len(args) == 3 && args[0] == "fetch-received":
		os.Exit(fetchReceived(args[1], args[2]))

	case len(args) == 2 && args[0] == "replayed":
		exitOn(replayed(args[1]))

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
		switch args[0] {
		case unasked:
			return walg.PushUnasked(ctx, environ, args[1])
		case asked:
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
	id, err := identity.Read()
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
