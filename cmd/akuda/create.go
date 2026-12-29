package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/linoxbt/akuda/internal/client"
	"github.com/linoxbt/akuda/internal/create"
)

var size = regexp.MustCompile(`^[1-9][0-9]*[MGT]$`)

func runCreate(ctx context.Context, name string, args []string) {
	flags := flag.NewFlagSet("create", flag.ContinueOnError)
	disk := flags.String("disk", "20G", "`size` of the data disk")
	cpus := flags.Int("cpus", 1, "")
	memory := flags.String("memory", "1G", "")
	kit := flags.String("kit", name+".recovery.json", "`file` to write the recovery kit to")
	saved := flags.Bool("kit-saved", false, "say that you will keep a copy of the kit off this server, instead of being asked")
	asJSON := flags.Bool("json", false, "print the result as JSON")
	var who access
	who.flags(flags)
	parse(flags, args)
	who.check()
	if !databaseName.MatchString(name) {
		fail(exitBadInput, errors.New("a name has up to 40 small letters, digits and dashes, and begins with a letter"))
	}
	if !size.MatchString(*disk) || !size.MatchString(*memory) || *cpus < 1 {
		fail(exitBadInput, errors.New("--disk and --memory are like 20G or 512M, and --cpus is at least 1"))
	}
	if !*saved && !terminal(os.Stdin) {
		fail(exitBadInput, errors.New("there is no terminal to ask whether you saved the recovery kit. Give --kit-saved if you will"))
	}
	runner := create.Runner{Bucket: openBucket(), Machines: openMachines(), Gateway: gatewayURL(), Log: log, Host: host}

	state, err := stateDir()
	if err != nil {
		fail(exitFailed, err)
	}
	j, unfinished, err := create.OpenJournal(state, name)
	if err != nil {
		fail(exitCode(err), err)
	}
	if err := runner.Free(ctx, name, j.ID); err != nil {
		fail(exitCode(err), err)
	}
	switch {
	case !unfinished:
		file, err := filepath.Abs(*kit)
		if err != nil {
			fail(exitFailed, err)
		}
		if _, err := os.Lstat(file); err == nil {
			fail(exitNotNow, fmt.Errorf("%s exists. It can be the only copy of a key, so move it away or choose another file with --kit", file))
		}
		j.Kit = file
	case j.Machine != "" && (j.CPUs != *cpus || j.Memory != *memory || j.DataDisk != *disk):
		fail(exitBadInput, fmt.Errorf("%s is half created with --cpus %d --memory %s --disk %s. Give the same again", name, j.CPUs, j.Memory, j.DataDisk))
	default:
		log("an earlier akuda create %s did not finish, going on with it", name)
	}
	j.CPUs, j.Memory, j.DataDisk, j.From = *cpus, *memory, *disk, who.from
	if err := j.Save(); err != nil {
		fail(exitFailed, err)
	}
	if !j.KitSaved {
		confirmKit(j, *saved)
	}

	authority, err := j.Authority()
	if err != nil {
		fail(exitFailed, err)
	}
	root := rootFile(j.Kit, name)
	if err := writeRoot(root, authority.Root()); err != nil {
		fail(exitFailed, err)
	}

	report, err := runner.Run(ctx, j)
	if err != nil {
		fail(exitCode(err), fmt.Errorf("%w\nRun the same command again to go on", err))
	}
	url := client.URL(address(report.Port), report.Password, filepath.Base(root))
	if *asJSON {
		printJSON(struct {
			create.Report
			Kit     string `json:"kit"`
			URL     string `json:"url"`
			Callers string `json:"callers"`
			Root    string `json:"root_certificate"`
		}{report, j.Kit, url, report.Port.Callers(), root})
	} else {
		fmt.Printf("created %s in %.0f s on machine %s, lineage %s\nfirst base backup: done, so it can be restored\nrecovery kit:      %s\n", name, report.Seconds, report.Machine, report.Lineage, j.Kit)
		if url != "" {
			fmt.Printf("callers:           %s\nconnection:        %s\nThe password is not shown again.\nroot certificate:  %s\nClients need a copy of it, in the folder they run in, or its path in the connection line.\n", report.Port.Callers(), url, root)
		}
	}
	// Last, because it holds the password.
	if err := j.Done(); err != nil {
		fail(exitFailed, err)
	}
}

// confirmKit writes the recovery kit and does not return before the user has
// said that they saved it. Nothing exists by then but the kit and the journal.
func confirmKit(j *create.Journal, saved bool) {
	if err := j.WriteKit(); err != nil {
		fail(exitFailed, err)
	}
	log("The recovery kit is in %s.\nIt holds the only key to the backups. If the server is lost and you have no copy,\nnobody can restore %s. Copy it to another place now, and keep it secret.", j.Kit, j.Name)
	if !saved {
		fmt.Fprintf(os.Stderr, "Type %q once you have saved it: ", j.Name)
		answer, err := bufio.NewReader(os.Stdin).ReadString('\n')
		if strings.TrimSpace(answer) != j.Name {
			if err != nil && err != io.EOF {
				fail(exitFailed, err)
			}
			fail(exitNotNow, errors.New("not confirmed, so nothing was created. Run the same command again once you have saved the kit"))
		}
	}
	j.KitSaved = true
	if err := j.Save(); err != nil {
		fail(exitFailed, err)
	}
}

// rootFile is where the root certificate goes: next to the kit.
func rootFile(kit, name string) string { return filepath.Join(filepath.Dir(kit), name+".crt") }

func terminal(f *os.File) bool {
	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0 && !isNull(info)
}

// isNull recognises /dev/null, which is a character device as well.
func isNull(info os.FileInfo) bool {
	null, err := os.Stat(os.DevNull)
	return err == nil && os.SameFile(info, null)
}

// stateDir is where unfinished work is noted.
func stateDir() (string, error) {
	if dir := os.Getenv("XDG_STATE_HOME"); filepath.IsAbs(dir) {
		return filepath.Join(dir, "akuda"), nil
	}
	home, err := os.UserHomeDir()
	return filepath.Join(home, ".local", "state", "akuda"), err
}
