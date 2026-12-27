// Command akuda creates, forks and restores databases.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/linoxbt/akuda/internal/restore"
	"github.com/linoxbt/akuda/internal/store"
	"github.com/linoxbt/akuda/internal/vx"
	"github.com/linoxbt/akuda/internal/walg"
)

const usage = `usage:
  akuda restore NAME --latest  --kit FILE [--name MACHINE] [--dry-run] [--json]
  akuda restore NAME --at TIME --kit FILE [--name MACHINE] [--dry-run] [--json]

TIME is like 2026-12-30T14:32:07+01:00. The bucket and its keys come from
R2_ENDPOINT, R2_BUCKET, R2_KEY_ID and R2_SECRET, and the gateway's URL, as
machines reach it, from AKUDA_GATEWAY. AKUDA_PG_DISK is the ID of the Postgres
boot disk to copy, and vx finds the cluster by VIRTAX_API and VIRTAX_API_KEY.`

// Exit codes. Those up to 7 follow vx.
const (
	exitFailed      = 1
	exitBadInput    = 2
	exitNotFound    = 3
	exitNotNow      = 4
	exitUnavailable = 7
	exitUnverified  = 10
)

// machines is replaced in dev builds.
var machines = vx.NewMachines

// kit is the recovery kit that akuda create writes.
type kit struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Key  string `json:"key"`
}

func main() {
	if len(os.Args) < 3 || os.Args[1] != "restore" || strings.HasPrefix(os.Args[2], "-") {
		fail(exitBadInput, errors.New(usage))
	}
	name := os.Args[2]
	latest := flag.Bool("latest", false, "restore everything that was archived")
	at := flag.String("at", "", "restore to this `time`")
	kitFile := flag.String("kit", "", "recovery kit `file`")
	machine := flag.String("name", "", "`name` of the new machine")
	dryRun := flag.Bool("dry-run", false, "only check what would be restored")
	asJSON := flag.Bool("json", false, "print the result as JSON")
	flag.CommandLine.Parse(os.Args[3:])

	if flag.NArg() > 0 || *latest == (*at != "") || *kitFile == "" {
		fail(exitBadInput, errors.New(usage))
	}
	options, err := readOptions(name, *kitFile, *at, *machine)
	if err != nil {
		fail(exitBadInput, err)
	}
	bucket, err := store.NewBucket(strings.TrimSuffix(os.Getenv("R2_ENDPOINT"), "/"), os.Getenv("R2_BUCKET"), os.Getenv("R2_KEY_ID"), os.Getenv("R2_SECRET"))
	if err != nil {
		fail(exitBadInput, err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	runner := restore.Runner{Bucket: bucket, Gateway: os.Getenv("AKUDA_GATEWAY"), Log: func(format string, args ...any) {
		fmt.Fprintf(os.Stderr, format+"\n", args...)
	}}

	if *dryRun {
		plan, err := runner.Plan(ctx, options)
		if err != nil {
			fail(exitCode(err), err)
		}
		fmt.Printf("%s can be restored to %s\nbackup %s, WAL up to %s\n", plan.Lineage, plan.Window, plan.Backup.Name, plan.Through)
		return
	}
	if runner.Gateway == "" {
		fail(exitBadInput, errors.New("AKUDA_GATEWAY is not set"))
	}
	if runner.Machines, err = machines(); err != nil {
		fail(exitFailed, err)
	}
	report, err := runner.Run(ctx, options)
	if err != nil {
		fail(exitCode(err), err)
	}
	if *asJSON {
		json.NewEncoder(os.Stdout).Encode(report)
		return
	}
	last := "none since the backup"
	if report.LastCommit != nil {
		last = report.LastCommit.UTC().Format(time.RFC3339Nano)
	}
	fmt.Printf("restored %s on machine %s, lineage %s\nlast commit: %s\nrecovery %.1f s, verification %.1f s, first backup %.1f s, total %.1f s\n",
		name, report.Machine, report.Lineage, last, report.Seconds.Recovery, report.Seconds.Verify, report.Seconds.Backup, report.Seconds.Total)
	// TODO(phase 3): akuda create allocates the public port. Route it here.
	fmt.Println("no public port leads to it yet")
}

func readOptions(name, kitFile, at, machine string) (restore.Options, error) {
	var o restore.Options
	raw, err := os.ReadFile(kitFile)
	if err != nil {
		return o, err
	}
	var k kit
	if err := json.Unmarshal(raw, &k); err != nil {
		return o, fmt.Errorf("%s is not a recovery kit", kitFile) // the error could quote the key
	}
	if k.Name != name {
		return o, fmt.Errorf("%s is the recovery kit of %q, not of %q", kitFile, k.Name, name)
	}
	if !walg.ValidKey(k.Key) {
		return o, fmt.Errorf("%s holds no valid encryption key", kitFile)
	}
	o = restore.Options{DB: k.ID, Key: k.Key, Name: machine}
	if at != "" {
		t, err := time.Parse(time.RFC3339, at)
		if err != nil {
			return o, fmt.Errorf("--at needs a time with a zone, such as 2026-12-30T14:32:07+01:00, and got %q", at)
		}
		o.Target = &t
	}
	if o.Name == "" {
		o.Name = name + "-" + time.Now().UTC().Format("20060102-150405")
	}
	return o, nil
}

func exitCode(err error) int {
	var outside *restore.OutsideWindowError
	var gap *restore.GapError
	switch {
	case errors.Is(err, restore.ErrVerify):
		return exitUnverified
	case errors.As(err, &outside):
		return exitBadInput
	case errors.As(err, &gap), errors.Is(err, restore.ErrNoBackup), errors.Is(err, store.ErrConflict):
		return exitNotNow
	case errors.Is(err, store.ErrNotFound):
		return exitNotFound
	case errors.Is(err, store.ErrUnavailable):
		return exitUnavailable
	}
	return exitFailed
}

func fail(code int, err error) {
	fmt.Fprintln(os.Stderr, "error:", err)
	os.Exit(code)
}
