package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/linoxbt/akuda/internal/client"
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
	replace := flags.Bool("replace", false, "stop the original first, if it still runs on this server")
	fromCopy := flags.Bool("from-copy", false, "read the backups from the second bucket")
	storedBefore := flags.String("stored-before", "", "leave out what the bucket got after this `time`")
	var who access
	who.flags(flags)
	parse(flags, args)
	if *latest == (*at != "") || *kitFile == "" {
		fail(exitBadInput, errors.New(usage))
	}
	if !*dryRun { // which opens no port
		who.check()
	}
	options, err := readOptions(name, *kitFile, *at, *machine)
	if err != nil {
		fail(exitBadInput, err)
	}
	options.From, options.Replace, options.FromCopy = who.from, *replace, *fromCopy
	if *storedBefore != "" {
		if options.Target == nil {
			fail(exitBadInput, errors.New("--stored-before needs --at with a time before it: a restore of the latest state would go on into what was stored later"))
		}
		t, err := time.Parse(time.RFC3339, *storedBefore)
		if err != nil {
			fail(exitBadInput, fmt.Errorf("--stored-before needs a time with a zone, such as 2026-12-30T14:32:07+01:00, and got %q", *storedBefore))
		}
		options.StoredBefore = &t
	}
	runner := restore.Runner{Bucket: openBucket(), Copy: openCopy(), Log: log}

	if *dryRun {
		plan, err := runner.Plan(ctx, options)
		if err != nil {
			fail(exitCode(err), err)
		}
		if *asJSON {
			printPlan(options, plan)
			return
		}
		fmt.Printf("%s can be restored to %s\nbackup %s, WAL up to %s\n", plan.Lineage, plan.Window, plan.Backup.Name, plan.Through)
		return
	}
	runner.Gateway, runner.Machines, runner.Host = gatewayURL(), openMachines(), host
	root := rootFile(*kitFile, name)
	// Clients have it already, so a kit on a read-only medium does not stop a restore.
	if err := writeRoot(root, options.Authority.Root()); err != nil {
		log("warning: %v", err)
	}
	report, err := runner.Run(ctx, options)
	if err != nil {
		fail(exitCode(err), err)
	}
	if *asJSON {
		printJSON(struct {
			restore.Report
			URL     string `json:"url"` // without the password, which Akuda does not know
			Callers string `json:"callers"`
			Root    string `json:"root_certificate"`
		}{report, client.URL(address(report.Port), "", filepath.Base(root)), report.Port.Callers(), root})
		return
	}
	last := "none since the backup"
	if report.LastCommit != nil {
		last = report.LastCommit.UTC().Format(time.RFC3339Nano)
	}
	fmt.Printf("restored %s on machine %s, lineage %s\nlast commit: %s\nrecovery %.1f s, verification %.1f s, first backup %.1f s, total %.1f s\n",
		name, report.Machine, report.Lineage, last, report.Seconds.Recovery, report.Seconds.Verify, report.Seconds.Backup, report.Seconds.Total)
	for _, id := range report.Stopped {
		fmt.Printf("original:    machine %s is stopped, and its disks are kept\n", id)
	}
	if url := client.URL(address(report.Port), "", filepath.Base(root)); url != "" {
		fmt.Printf("callers:     %s\nconnection:  %s, with the password it had\ncertificate: clients go on with the root certificate they have. It is in %s too\n", report.Port.Callers(), url, root)
	}
}

// printPlan prints what a restore would do.
func printPlan(o restore.Options, p restore.Plan) {
	var missing *string
	if p.Gap != nil {
		name := p.Gap.Missing.String()
		missing = &name
	}
	printJSON(struct {
		Database   string     `json:"database"`
		From       string     `json:"from_lineage"`
		Backup     string     `json:"backup"`
		Through    string     `json:"through"` // the last WAL segment that recovery can reach
		Missing    *string    `json:"missing"` // the segment after it, if later ones are there
		WindowFrom time.Time  `json:"window_from"`
		WindowTo   time.Time  `json:"window_to"`
		Target     *time.Time `json:"target"`
	}{o.DB, p.Lineage, p.Backup.Name, p.Through.String(), missing, p.Window.From, p.Window.To, o.Target})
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
	authority, err := k.Authority()
	if err != nil {
		return o, fmt.Errorf("%s: %w", kitFile, err)
	}
	o = restore.Options{DB: k.ID, Key: k.Key, Authority: authority, Name: machine}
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
