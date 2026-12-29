package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"time"

	"github.com/linoxbt/akuda/internal/restore"
)

func runLockCheck(ctx context.Context, args []string) {
	flags := flag.NewFlagSet("lock-check", flag.ContinueOnError)
	asJSON := flags.Bool("json", false, "print the result as JSON")
	parse(flags, args)
	locked, key, err := openBucket().LockCheck(ctx)
	if err != nil {
		fail(exitCode(err), err)
	}
	if *asJSON {
		printJSON(struct {
			Locked bool   `json:"locked"`
			Object string `json:"object"`
		}{locked, key})
	} else if locked {
		fmt.Printf("locked: the bucket refused to delete %s\nFor how long, only the rule in Cloudflare says. This small object stays until its lock ends.\n", key)
	} else {
		fmt.Println("NOT locked: an object among the backups could be deleted right after it was written.\nWhoever has the bucket's keys can delete every backup. Add a lock rule for the prefix akuda/v1/lineages/ in Cloudflare.")
	}
	if !locked {
		os.Exit(exitNotNow)
	}
}

var keepTime = regexp.MustCompile(`^([1-9][0-9]{0,4})([mhd])$`)

func parseKeep(text string) (time.Duration, error) {
	m := keepTime.FindStringSubmatch(text)
	if m == nil {
		return 0, fmt.Errorf("--keep is like 7d, 12h or 30m, and got %q", text)
	}
	n, _ := strconv.Atoi(m[1])
	return time.Duration(n) * map[string]time.Duration{"m": time.Minute, "h": time.Hour, "d": 24 * time.Hour}[m[2]], nil
}

func runPrune(ctx context.Context, name string, args []string) {
	flags := flag.NewFlagSet("prune", flag.ContinueOnError)
	kitFile := flags.String("kit", "", "recovery kit `file`")
	keep := flags.String("keep", "", "how far back a restore must be possible, such as 7d")
	second := flags.Bool("copy", false, "prune the second bucket, and not the first")
	yes := flags.Bool("yes", false, "delete, and not only list")
	asJSON := flags.Bool("json", false, "print the result as JSON")
	parse(flags, args)
	if *kitFile == "" || *keep == "" {
		fail(exitBadInput, errors.New(usage))
	}
	window, err := parseKeep(*keep)
	if err != nil {
		fail(exitBadInput, err)
	}
	options, err := readOptions(name, *kitFile, "", "")
	if err != nil {
		fail(exitBadInput, err)
	}
	options.FromCopy = *second
	start := time.Now().Add(-window)
	runner := restore.Runner{Bucket: openBucket(), Copy: openCopy(), Log: log}
	all, err := runner.Prune(ctx, options, start, *yes)
	if err != nil && (len(all) == 0 || errors.Is(err, restore.ErrPrune)) {
		fail(exitCode(err), err)
	}
	if *asJSON {
		printJSON(struct {
			From     time.Time         `json:"window_from"`
			Deleting bool              `json:"deleting"`
			Lineages []restore.Pruning `json:"lineages"`
		}{start, *yes, all})
	} else {
		fmt.Printf("%s stays restorable from %s on, as far as it is now\n", name, start.UTC().Format(time.RFC3339))
		for _, p := range all {
			printPruning(p, *yes)
		}
		if !*yes {
			fmt.Println("nothing was deleted. Run it again with --yes to delete this")
		}
	}
	if err != nil {
		fail(exitCode(err), fmt.Errorf("stopped half way. What was not deleted can still be deleted by the same command: %w", err))
	}
}

func printPruning(p restore.Pruning, deleting bool) {
	fmt.Printf("%s:\n", p.Lineage)
	if p.Note != "" {
		fmt.Printf("  %s\n", p.Note)
		return
	}
	if p.Keeps == "" {
		fmt.Println("  not needed: it was replaced before the window began")
	} else {
		fmt.Printf("  keeps %s and all after it\n", p.Keeps)
	}
	what := fmt.Sprintf("%d old backups, %d objects, %.1f MB", p.Backups, p.Objects, float64(p.Bytes)/1e6)
	switch {
	case !deleting:
		fmt.Printf("  would delete %s\n", what)
	case p.Locked:
		fmt.Printf("  deleted %d of %s. The bucket's lock keeps the rest for now\n", p.Deleted, what)
	default:
		fmt.Printf("  deleted %s\n", what)
	}
}
