package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/linoxbt/akuda/internal/create"
	"github.com/linoxbt/akuda/internal/restore"
	"github.com/linoxbt/akuda/internal/walg"
)

func runRestore(ctx context.Context, name string, args []string) {
	flags := flag.NewFlagSet("restore", flag.ContinueOnError)
	latest := flags.Bool("latest", false, "restore everything that was archived")
	at := flags.String("at", "", "restore to this `time`")
	kitFile := flags.String("kit", "", "recovery kit `file`")
	machine := flags.String("name", "", "`name` of the new machine")
	dryRun := flags.Bool("dry-run", false, "only check what would be restored")
	asJSON := flags.Bool("json", false, "print the result as JSON")
	var from blocks
	flags.Var(&from, "from", "let in only callers from this `CIDR`")
	parse(flags, args)
	if *latest == (*at != "") || *kitFile == "" {
		fail(exitBadInput, errors.New(usage))
	}
	options, err := readOptions(name, *kitFile, *at, *machine)
	if err != nil {
		fail(exitBadInput, err)
	}
	options.From = from
	runner := restore.Runner{Bucket: openBucket(), Log: log}

	if *dryRun {
		plan, err := runner.Plan(ctx, options)
		if err != nil {
			fail(exitCode(err), err)
		}
		fmt.Printf("%s can be restored to %s\nbackup %s, WAL up to %s\n", plan.Lineage, plan.Window, plan.Backup.Name, plan.Through)
		return
	}
	runner.Gateway, runner.Machines = gatewayURL(), openMachines()
	report, err := runner.Run(ctx, options)
	if err != nil {
		fail(exitCode(err), err)
	}
	if *asJSON {
		printJSON(report)
		return
	}
	last := "none since the backup"
	if report.LastCommit != nil {
		last = report.LastCommit.UTC().Format(time.RFC3339Nano)
	}
	fmt.Printf("restored %s on machine %s, lineage %s\nlast commit: %s\nrecovery %.1f s, verification %.1f s, first backup %.1f s, total %.1f s\n",
		name, report.Machine, report.Lineage, last, report.Seconds.Recovery, report.Seconds.Verify, report.Seconds.Backup, report.Seconds.Total)
	if where := address(report.Port); where != "" {
		fmt.Printf("connection:  postgres://postgres@%s/postgres, with the password it had\n", where)
	}
}

func readOptions(name, kitFile, at, machine string) (restore.Options, error) {
	var o restore.Options
	raw, err := os.ReadFile(kitFile)
	if err != nil {
		return o, err
	}
	var k create.Kit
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
