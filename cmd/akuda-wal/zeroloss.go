package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/linoxbt/akuda/internal/gateway"
	"github.com/linoxbt/akuda/internal/identity"
	"github.com/linoxbt/akuda/internal/walg"
	"github.com/linoxbt/akuda/internal/zeroloss"
)

const psqlTime = 30 * time.Second

// settleTimeline makes a checkpoint if there was none since a promotion. Until then the
// control file has the old timeline, and WAL-G would write that into the backup's record.
func settleTimeline() error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute) // it can be a long one
	defer cancel()
	ask := func(statement string) (string, error) {
		out, err := exec.CommandContext(ctx, "psql", "-h", "/var/run/postgresql", "-U", "postgres", "-XAtqc", statement).CombinedOutput()
		if err != nil {
			err = fmt.Errorf("before the backup: %s: %w", strings.TrimSpace(string(out)), err)
		}
		return strings.TrimSpace(string(out)), err
	}
	const settled = "select timeline_id = ('x' || left(pg_walfile_name(pg_current_wal_lsn()), 8))::bit(32)::int from pg_control_checkpoint()"
	if ok, err := ask(settled); err != nil || ok == "t" {
		return err
	}
	if _, err := ask("checkpoint"); err != nil {
		return err
	}
	if ok, err := ask(settled); err != nil || ok != "t" {
		return errors.Join(err, errors.New("the control file still has the timeline from before the promotion"))
	}
	return nil
}

func rootSQL(ctx context.Context, statements ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, psqlTime)
	defer cancel()
	args := []string{"postgres", "psql", "-h", "/var/run/postgresql", "-U", "postgres", "-XAtq", "-v", "ON_ERROR_STOP=1"}
	for _, s := range statements {
		args = append(args, "-c", s)
	}
	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, "gosu", args...)
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("%s: %w", strings.TrimSpace(stderr.String()), err)
	}
	return strings.TrimSpace(stdout.String()), nil
}

// zeroLoss is what akuda zero-loss runs in the primary's machine.
func zeroLoss(args []string) error {
	ctx := context.Background()
	switch {
	case len(args) == 1 && args[0] == "prepare":
		return zeroloss.Prepare(ctx, rootSQL, "")
	case len(args) == 2 && args[0] == "prepare":
		return zeroloss.Prepare(ctx, rootSQL, args[1])
	case len(args) == 1 && args[0] == "enable":
		return zeroloss.Enable(ctx, rootSQL)
	case len(args) == 1 && args[0] == "disable":
		return zeroloss.Disable(ctx, rootSQL)
	}
	return errors.New("usage: akuda-wal zero-loss prepare [VERIFIER] | enable | disable")
}

// oldPrimary writes or removes the setting that keeps clients which want to write away
// from a server that another one has taken over. While nobody can tell, it is there: in
// this mode the server cannot confirm a commit on its own in any case.
func oldPrimary(patience time.Duration) error {
	on, err := zeroloss.Configured()
	if err != nil {
		return err
	}
	if !on {
		return clearReadOnly()
	}
	c, err := walg.FromEnv()
	if err != nil {
		return err
	}
	for end := time.Now().Add(patience); ; time.Sleep(500 * time.Millisecond) {
		body, askErr := identity.Get(context.Background(), c.Gateway+"/current")
		var answer struct{ Current *bool }
		if askErr == nil {
			askErr = json.Unmarshal(body, &answer)
		}
		switch {
		case askErr == nil && answer.Current != nil && *answer.Current:
			return clearReadOnly()
		case askErr == nil && answer.Current != nil:
			logf("another server has taken this database over, so new sessions here are read-only")
		case time.Now().Before(end):
			continue
		default:
			logf("it is not known whether another server has taken this database over, so new sessions are read-only until it is: %v", askErr)
		}
		return os.WriteFile(zeroloss.ReadOnly, []byte("default_transaction_read_only = on\n"), 0o644)
	}
}

func clearReadOnly() error {
	if err := os.Remove(zeroloss.ReadOnly); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

var segmentName = regexp.MustCompile(`^[0-9A-F]{24}$`)

// fetchReceived is the standby's restore_command. What the receiver on this server has
// comes first, and the bucket only has what is older. 1 makes Postgres ask again, for as
// long as nobody promotes it. That never happens before the end of the received WAL was
// replayed, so an error can be 1 as well.
func fetchReceived(name, path string) int {
	c, err := walg.FromEnv()
	if err != nil {
		logf("cannot fetch %s: %v", name, err)
		return exitMissing
	}
	first, found, err := received(c.Gateway, name, path)
	switch {
	case err != nil:
		logf("fetch of the received %s failed: %v", name, err)
		return exitMissing
	case found:
		return exitOK
	case inNoBucket(name, first):
		return exitMissing
	}
	run, err := walgFor(fetchLineage)
	if err != nil {
		logf("cannot fetch %s: %v", name, err)
		return exitMissing
	}
	code, err := fetchOnce(run, name, path)
	if err != nil {
		logf("fetch of %s failed: %v", name, err)
		return exitMissing
	}
	return code
}

// inNoBucket says that a file which was not received is not to be asked of the bucket
// either. first is the first segment that was received, or "".
func inNoBucket(name, first string) bool {
	if segmentName.MatchString(name) {
		return first == "" || name[8:] >= first[8:] // not received yet
	}
	// The first timeline has no history. A later one than the primary's begins only with
	// the promotion, which asks for it, and should not wait for the bucket to say no.
	return name == "00000001.history" || (first != "" && name[:8] > first[:8])
}

var receivedClient = &http.Client{Timeout: time.Minute}

// received gets a file from the receiver's folder through the gateway.
func received(gatewayURL, name, path string) (first string, found bool, err error) {
	resp, err := receivedClient.Get(gatewayURL + "/received/" + name)
	if err != nil {
		return "", false, err
	}
	defer resp.Body.Close()
	first = resp.Header.Get(gateway.FirstHeader)
	if resp.StatusCode == http.StatusNotFound {
		return first, false, nil
	}
	if resp.StatusCode != http.StatusOK {
		return "", false, fmt.Errorf("the gateway answered %s", resp.Status)
	}
	f, err := os.Create(path)
	if err != nil {
		return "", false, err
	}
	n, err := io.Copy(f, resp.Body)
	if err = errors.Join(err, f.Close()); err == nil && (n != resp.ContentLength || n == 0) {
		err = fmt.Errorf("got %d of %d bytes", n, resp.ContentLength)
	}
	if err != nil {
		os.Remove(path)
		return "", false, err
	}
	return first, true, nil
}

var (
	noRecord    = regexp.MustCompile(`(?m)(could not find a valid record after|error in WAL record at|invalid record length at|invalid magic number|record with incorrect prev-link|contrecord|invalid resource manager)`)
	recordShown = regexp.MustCompile(`(?m)^rmgr: `)
)

// replayed says whether the standby has replayed all that was received, up to the file
// last. It asks Postgres how far it is, and looks in the received files for a complete
// record after that. It prints the place and yes or no.
func replayed(last string) error {
	if !segmentName.MatchString(last) {
		return fmt.Errorf("%q is not a WAL segment", last)
	}
	place, err := rootSQL(context.Background(), "select pg_last_wal_replay_lsn()")
	if err != nil {
		return err
	}
	at, err := lsn(place)
	if err != nil {
		return err
	}
	end, err := segmentNumber(last)
	if err != nil {
		return err
	}
	here := at / segmentSize
	answer := func(done bool) error {
		fmt.Printf("%s %s\n", place, map[bool]string{true: "yes", false: "no"}[done])
		return nil
	}
	if here > end { // exactly at the end of the last file
		return answer(at == (end+1)*segmentSize)
	}
	if end-here > 1 { // a record this long is possible, and then a later try finds the same
		return answer(false)
	}
	c, err := walg.FromEnv()
	if err != nil {
		return err
	}
	folder, err := os.MkdirTemp("/var/lib/postgresql/data", ".akuda-end-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(folder)
	for n := here; n <= end; n++ {
		name := last[:8] + segmentText(n)
		if _, found, err := received(c.Gateway, name, filepath.Join(folder, name)); err != nil || !found {
			return fmt.Errorf("the received %s: found %v, %w", name, found, err)
		}
	}
	timeline, _ := strconv.ParseUint(last[:8], 16, 32)
	out, err := exec.Command("/usr/lib/postgresql/17/bin/pg_waldump", "-p", folder, "-t", strconv.FormatUint(timeline, 10), "-s", place, "-n", "1").CombinedOutput()
	switch {
	case recordShown.Match(out):
		return answer(false)
	case err != nil && noRecord.Match(out):
		return answer(true)
	}
	return fmt.Errorf("pg_waldump does not say whether there is more after %s: %s, %v", place, strings.TrimSpace(string(out)), err)
}

const segmentSize = 16 << 20

func lsn(text string) (uint64, error) {
	high, low, ok := strings.Cut(text, "/")
	h, err1 := strconv.ParseUint(high, 16, 32)
	l, err2 := strconv.ParseUint(low, 16, 32)
	if !ok || err1 != nil || err2 != nil {
		return 0, fmt.Errorf("%q is not a WAL position", text)
	}
	return h<<32 | l, nil
}

func segmentNumber(name string) (uint64, error) {
	h, err1 := strconv.ParseUint(name[8:16], 16, 32)
	l, err2 := strconv.ParseUint(name[16:], 16, 32)
	return h<<8 | l, errors.Join(err1, err2)
}

func segmentText(n uint64) string { return fmt.Sprintf("%08X%08X", n>>8, n&0xff) }
