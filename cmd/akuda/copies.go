package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"path/filepath"
	"time"

	"github.com/linoxbt/akuda/internal/client"
	"github.com/linoxbt/akuda/internal/fork"
	"github.com/linoxbt/akuda/internal/pending"
	"github.com/linoxbt/akuda/internal/restore"
	"github.com/linoxbt/akuda/internal/store"
	"github.com/linoxbt/akuda/internal/vx"
)

func runBackup(ctx context.Context, name string, args []string) {
	flags := flag.NewFlagSet("backup", flag.ContinueOnError)
	asJSON := flags.Bool("json", false, "print the result as JSON")
	parse(flags, args)
	bucket, machines := openBucket(), openMachines()
	db, err := bucket.FindDatabase(ctx, name)
	if err != nil {
		fail(exitCode(err), err)
	}
	lineage, err := bucket.GetLineage(ctx, db.CurrentLineage)
	if err != nil {
		fail(exitCode(err), err)
	}
	b, err := restore.BackupNow(ctx, machines, lineage.OwnerMachine)
	if err != nil {
		fail(exitCode(err), fmt.Errorf("the base backup failed: %w", err))
	}
	if *asJSON {
		printJSON(b)
		return
	}
	fmt.Printf("a base backup of %s is in %s, after %.1f s\n", name, lineage.ID, b.Finished.Sub(*b.Started).Seconds())
}

func runFork(ctx context.Context, name string, args []string) {
	flags := flag.NewFlagSet("fork", flag.ContinueOnError)
	as := flags.String("name", "", "`name` of the fork")
	cert := flags.String("cert", "", "write the fork's root certificate to this `file`, and not to FORK.crt")
	asJSON := flags.Bool("json", false, "print the result as JSON")
	var who access
	who.flags(flags)
	parse(flags, args)
	who.check()
	if !databaseName.MatchString(*as) || *as == name {
		fail(exitBadInput, errors.New("--name is the fork's name: up to 40 small letters, digits and dashes, beginning with a letter, and not the database's own"))
	}
	if *cert == "" {
		*cert = *as + ".crt"
	}
	root, err := filepath.Abs(*cert)
	if err != nil {
		fail(exitFailed, err)
	}
	bucket, machines := openBucket(), openMachines()
	note := openNote(ctx, bucket, machines, "fork", *as)
	id := store.NewForkID(time.Now())
	if err := note.Begin(id); err != nil {
		fail(exitFailed, err)
	}
	runner := fork.Runner{Bucket: bucket, Machines: machines, Gateway: gatewayURL(), Log: log, Host: host}
	report, err := runner.Run(ctx, id, name, *as, who.from, note.Made)
	if err != nil {
		fail(exitCode(err), err) // the note stays, in case something is left
	}
	// The fork is there and its password is shown only once, so this does not end it.
	if err := writeRoot(root, report.Root); err != nil {
		log("warning: %v. It is:\n%s", err, report.Root)
	}
	url := client.URL(address(report.Port), report.Password, filepath.Base(root))
	if *asJSON {
		printJSON(struct {
			fork.Report
			URL     string `json:"url"`
			Callers string `json:"callers"`
			Root    string `json:"root_certificate"`
		}{report, url, report.Port.Callers(), root})
	} else {
		archiving := "off"
		if !report.ArchivingOff {
			archiving = "NOT off, and refused by the gateway"
		}
		fmt.Printf("forked %s as %s in %.1f s, machine %s\nIt owns no lineage: nothing it writes is backed up, and it cannot touch the backups of %s.\narchiving:         %s\n",
			name, *as, report.Seconds.Total, report.Machine, name, archiving)
		if url != "" {
			fmt.Printf("callers:           %s\nconnection:        %s\nThe password is new and is not shown again. Other roles keep theirs.\nroot certificate:  %s, for this fork only\n", report.Port.Callers(), url, root)
		}
	}
	if err := note.Done(); err != nil {
		fail(exitFailed, err)
	}
}

func runDrill(ctx context.Context, name string, args []string) {
	flags := flag.NewFlagSet("drill", flag.ContinueOnError)
	at := flags.String("at", "", "restore to this `time`, and to the latest state without it")
	kitFile := flags.String("kit", "", "recovery kit `file`")
	fromCopy := flags.Bool("from-copy", false, "read the backups from the second bucket")
	asJSON := flags.Bool("json", false, "print the result as JSON")
	parse(flags, args)
	if *kitFile == "" {
		fail(exitBadInput, errors.New(usage))
	}
	options, err := readOptions(name, *kitFile, *at, name+"-drill")
	if err != nil {
		fail(exitBadInput, err)
	}
	options.FromCopy = *fromCopy
	bucket, machines := openBucket(), openMachines()
	note := openNote(ctx, bucket, machines, "drill", name)
	id := store.NewDrillID(time.Now())
	if err := note.Begin(id); err != nil {
		fail(exitFailed, err)
	}
	runner := restore.Runner{Bucket: bucket, Copy: openCopy(), Machines: machines, Gateway: gatewayURL(), Log: log}
	report, err := runner.Drill(ctx, id, options, note.Made)
	if *asJSON {
		printJSON(report)
	}
	if !report.Left {
		err = errors.Join(err, note.Done())
	}
	if err != nil {
		fail(exitCode(err), fmt.Errorf("the drill of %s failed: %w", name, err))
	}
	if !*asJSON {
		last := "none since the backup"
		if report.LastCommit != nil {
			last = report.LastCommit.UTC().Format(time.RFC3339Nano)
		}
		fmt.Printf("the drill of %s passed: it can be restored from %s\nlast commit: %s\nrecovery %.1f s, verification %.1f s, total %.1f s\nIts machine is removed.\n",
			name, report.Lineage, last, report.Seconds.Recovery, report.Seconds.Verify, report.Seconds.Total)
	}
}

// openNote opens the note of a fork or a drill, and first removes what an earlier
// try left if it did not finish.
func openNote(ctx context.Context, bucket *store.Bucket, machines vx.Machines, work, name string) *pending.Note {
	dir, err := stateDir()
	if err != nil {
		fail(exitFailed, err)
	}
	note, err := pending.Open(dir, work, name)
	if err != nil {
		fail(exitCode(err), err)
	}
	if note.Mark == "" {
		return note
	}
	log("an earlier akuda %s did not finish, removing what is left of it", work)
	err = machines.Remove(ctx, note.Mark)
	if note.Machine != "" {
		err = errors.Join(err, bucket.DeleteMachine(ctx, note.Machine))
	}
	if err == nil {
		err = note.Done()
	}
	if err != nil {
		fail(exitFailed, err)
	}
	return note
}
