package restore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/linoxbt/akuda/internal/certs"
	"github.com/linoxbt/akuda/internal/guest"
	"github.com/linoxbt/akuda/internal/store"
	"github.com/linoxbt/akuda/internal/vx"
)

// readGrant is how long the new machine may read the old lineage.
const readGrant = 6 * time.Hour

// Runner restores databases.
type Runner struct {
	Bucket *store.Bucket
	// Copy is the second bucket, or nil. Options.FromCopy reads from it.
	Copy     *store.Bucket
	Machines vx.Machines
	Gateway  string // the gateway's URL, as machines reach it
	Log      func(format string, args ...any)
	// Host is where clients reach a port: a name or an IP address.
	Host func(vx.Port) string
}

// Options say what to restore.
type Options struct {
	DB  string // ID
	Key string // the encryption key from the recovery kit
	// Authority signs the new machine's certificate. It is from the kit too, so that
	// clients go on with the root certificate they have.
	Authority certs.Authority
	Name      string     // of the new machine
	Target    *time.Time // nil for everything that the archive has
	From      []string   // who may call the public port, empty for everyone
	// FromCopy reads the archive from the second bucket. The first one still gets the
	// new lineage.
	FromCopy bool
	// StoredBefore leaves out what the bucket got later, or is nil.
	StoredBefore *time.Time
	// Replace allows to stop the original if it still runs on this server.
	Replace bool
}

// Report is the result of a restore.
type Report struct {
	Database   string     `json:"database"`
	From       string     `json:"from_lineage"`
	Backup     string     `json:"backup"`
	Lineage    string     `json:"lineage"`
	Machine    string     `json:"machine"`
	Port       vx.Port    `json:"port"`
	Stopped    []string   `json:"stopped_originals"` // with --replace
	Target     *time.Time `json:"target"`
	LastCommit *time.Time `json:"last_commit"`
	Seconds    Timings    `json:"seconds"`
}

// Timings are in seconds.
type Timings struct {
	Recovery float64 `json:"recovery"` // from the start until Postgres takes writes
	Verify   float64 `json:"verify"`
	Backup   float64 `json:"backup,omitempty"` // a drill takes none
	Total    float64 `json:"total"`
}

// ErrVerify means that the database came up, but is not what was asked for.
var ErrVerify = errors.New("restored, but the verification failed")

// ErrNotReached means that the WAL ended before the target.
var ErrNotReached = errors.New("the recovery ended before the target")

// Plan reads the archive and decides what to restore from. It changes nothing.
func (r Runner) Plan(ctx context.Context, o Options) (Plan, error) {
	db, _, err := r.load(ctx, o)
	if err != nil {
		return Plan{}, err
	}
	return r.plan(ctx, db, o, o.Target)
}

// ErrNoCopy means that there is no second bucket to read from.
var ErrNoCopy = errors.New("no second bucket is set, see R2_COPY_BUCKET")

// source is the bucket with the archive to restore from.
func (r Runner) source(o Options) (*store.Bucket, error) {
	if !o.FromCopy {
		return r.Bucket, nil
	}
	if r.Copy == nil {
		return nil, ErrNoCopy
	}
	return r.Copy, nil
}

// load reads the database's history from the signed records, and says what is wrong
// with the changeable one. The version is that of the record in the first bucket.
func (r Runner) load(ctx context.Context, o Options) (store.Database, string, error) {
	source, err := r.source(o)
	if err != nil {
		return store.Database{}, "", err
	}
	signer, err := store.NewSigner(o.Key)
	if err != nil {
		return store.Database{}, "", err
	}
	db, version, notes, err := source.LoadDatabase(ctx, o.DB, signer)
	if err != nil {
		return db, "", fmt.Errorf("database %s: %w", o.DB, err)
	}
	for _, n := range notes {
		r.Log("warning: %s", n)
	}
	if o.FromCopy {
		version, _, err = r.Bucket.DatabaseVersion(ctx, o.DB)
	}
	return db, version, err
}

// lineage reads a lineage's record from whichever bucket has it.
func (r Runner) lineage(ctx context.Context, id string) (store.Lineage, error) {
	l, err := r.Bucket.GetLineage(ctx, id)
	if errors.Is(err, store.ErrNotFound) && r.Copy != nil {
		return r.Copy.GetLineage(ctx, id)
	}
	return l, err
}

func (r Runner) plan(ctx context.Context, db store.Database, o Options, target *time.Time) (Plan, error) {
	source, err := r.source(o)
	if err != nil {
		return Plan{}, err
	}
	lineage, err := LineageAt(db, target)
	if errors.Is(err, errNotYet) && len(db.History) > 0 {
		// Say what can be restored: the window begins with the first lineage.
		archive, readErr := ReadArchiveBefore(ctx, source, db.History[0].Lineage, o.StoredBefore)
		if readErr != nil {
			return Plan{}, errors.Join(err, readErr)
		}
		if first, _, reachErr := Reach(archive); reachErr == nil {
			return Plan{}, &OutsideWindowError{*target, archive.Lineage, first.Window}
		}
	}
	if err != nil {
		return Plan{}, err
	}
	archive, err := ReadArchiveBefore(ctx, source, lineage, o.StoredBefore)
	if err != nil {
		return Plan{}, err
	}
	return Choose(archive, target)
}

// Run restores a database onto a new machine and makes that the current one.
// Until the last step the database record still names the old lineage. After a
// failure Run reads the record again and says what it found, starts an original that
// it had stopped, and leaves the new machine for a look.
func (r Runner) Run(ctx context.Context, o Options) (Report, error) {
	start := time.Now()
	db, version, err := r.load(ctx, o)
	if err != nil {
		return Report{}, err
	}
	plan, err := r.plan(ctx, db, o, o.Target)
	if err != nil {
		return Report{}, err
	}
	r.Log("%s can be restored to %s", plan.Lineage, plan.Window)
	r.Log("using %s and the WAL up to %s", plan.Backup.Name, plan.Through)
	if plan.Gap != nil {
		r.Log("WAL segment %s is missing after that. If the target lies in it, this restore will fail", plan.Gap.Missing)
	}
	r.Log("Akuda sees only this server, not originals on other servers. If %s still runs on another one, stop it there: its clients would go on writing to the old copy", db.Name)
	originals, err := r.living(ctx, db)
	if err != nil {
		return Report{}, err
	}
	if len(originals) > 0 && !o.Replace {
		return Report{}, fmt.Errorf("%w on this server: machine %s. Nothing was made or changed. --replace shuts it down first and restores then", ErrOriginalRuns, strings.Join(originals, ", "))
	}

	report := Report{Database: db.ID, From: plan.Lineage, Backup: plan.Backup.Name, Lineage: store.NewLineageID(start), Target: o.Target, Stopped: originals}
	defer r.Machines.Close()
	if len(originals) > 0 {
		plan, err = r.replace(ctx, db, plan, o, originals)
	}
	if err == nil {
		err = r.make(ctx, db, version, plan, o, start, &report)
	}
	if err != nil {
		return report, fmt.Errorf("%w\n%s", err, r.after(ctx, db, version, report, originals))
	}
	// Only now, when the database is verified and backed up.
	if report.Port, err = r.Machines.OpenPort(ctx, db.ID, db.Name, report.Machine, o.From); err != nil {
		return report, fmt.Errorf("%s is restored on machine %s, but its public port does not lead there: %w", db.Name, report.Machine, err)
	}
	report.Seconds.Total = time.Since(start).Seconds()
	return report, nil
}

func (r Runner) make(ctx context.Context, db store.Database, version string, plan Plan, o Options, start time.Time, report *Report) (err error) {
	report.Backup = plan.Backup.Name
	spec := r.spec(db, plan, o, report.Lineage)
	spec.Services = guest.For(r.Gateway, r.Bucket.Name())
	if report.Machine, err = r.Machines.Create(ctx, spec); err != nil {
		return fmt.Errorf("create the machine: %w", err)
	}
	r.Log("machine %s will own %s", report.Machine, report.Lineage)
	return r.finish(ctx, db, version, plan, o, start, report)
}

// spec describes the machine to restore on.
func (r Runner) spec(db store.Database, plan Plan, o Options, mark string) vx.MachineSpec {
	env := map[string]string{"AKUDA_GATEWAY": r.Gateway, "AKUDA_BUCKET": r.Bucket.Name(), "AKUDA_RESTORE_BACKUP": plan.Backup.Name}
	if o.Target != nil {
		env["AKUDA_RESTORE_TARGET"] = o.Target.UTC().Format("2006-01-02 15:04:05.999999") + "+00"
	}
	return vx.MachineSpec{
		Name: o.Name, Lineage: mark, CPUs: db.CPUs, Memory: db.Memory, DataDisk: db.DataDisk,
		Env: env, Secrets: map[string]string{"WALG_LIBSODIUM_KEY": o.Key},
	}
}

func (r Runner) finish(ctx context.Context, db store.Database, version string, plan Plan, o Options, start time.Time, report *Report) error {
	// The machine waits for its record, so that comes last.
	now := time.Now().UTC()
	until := now.Add(readGrant)
	signer, err := store.NewSigner(o.Key)
	if err != nil {
		return err
	}
	if err := r.Bucket.CreateLineage(ctx, store.Lineage{
		ID: report.Lineage, DB: db.ID, OwnerMachine: report.Machine, Reason: "restore",
		Parent: &plan.Lineage, RestoredTo: report.Target, CreatedAt: now,
	}, signer); err != nil {
		return fmt.Errorf("write the lineage record: %w", err)
	}
	if err := r.Bucket.CreateMachine(ctx, store.Machine{
		Machine: report.Machine, Own: &report.Lineage, Read: []string{plan.Lineage}, ReadUntil: &until, ReadFrom: readFrom(o),
	}); err != nil {
		return fmt.Errorf("write the machine record: %w", err)
	}

	if report.LastCommit, err = r.recoverAndVerify(ctx, report.Machine, plan, report.Target, start, &report.Seconds); err != nil {
		return err
	}
	r.Log("verified, taking the first base backup into %s", report.Lineage)
	step := time.Now()
	if err := FirstBackup(ctx, r.Machines, report.Machine); err != nil {
		return err
	}
	report.Seconds.Backup = time.Since(step).Seconds()

	port, err := r.Machines.ReservePort(ctx, db.ID, db.Name, o.From)
	if err != nil {
		return fmt.Errorf("the public port: %w", err)
	}
	if err := certs.Install(ctx, r.Machines, report.Machine, o.Authority, r.Host(port)); err != nil {
		return err
	}

	// Somebody can have started one since.
	if originals, err := r.living(ctx, db); err != nil {
		return err
	} else if len(originals) > 0 {
		return fmt.Errorf("%w again: machine %s", ErrOriginalRuns, strings.Join(originals, ", "))
	}
	db.CurrentLineage = report.Lineage
	db.History = append(db.History, store.Tenure{Lineage: report.Lineage, From: time.Now().UTC()})
	if err := r.Bucket.ReplaceDatabase(ctx, db, version); err != nil {
		return fmt.Errorf("switch the database record: %w", err)
	}
	if err := r.Bucket.SignHistory(ctx, db, signer); err != nil {
		// The next restore finds the lineage by its own signed record.
		r.Log("warning: %s is restored, but its signed history could not be written: %v", db.Name, err)
	}
	return nil
}

func readFrom(o Options) string {
	if o.FromCopy {
		return store.FromCopy
	}
	return ""
}

// recoverAndVerify waits for the end of recovery and checks what came out. A
// restore and a drill share it, so that a drill proves something.
func (r Runner) recoverAndVerify(ctx context.Context, machine string, plan Plan, target *time.Time, start time.Time, seconds *Timings) (lastCommit *time.Time, err error) {
	if err := r.waitForRecovery(ctx, machine); err != nil {
		return nil, notReached(err, plan)
	}
	seconds.Recovery = time.Since(start).Seconds()
	r.Log("recovery has ended after %.0f s, verifying", seconds.Recovery)
	step := time.Now()
	out, code, err := r.Machines.Exec(ctx, machine, "postgres", "akuda-verify")
	if err != nil {
		return nil, fmt.Errorf("the check of the restored database could not be run: %w", err)
	}
	if code != 0 {
		return nil, fmt.Errorf("%w: %s", ErrVerify, strings.TrimSpace(out))
	}
	state, err := parseState(out)
	if err == nil {
		err = checkState(state, plan, target)
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrVerify, err)
	}
	seconds.Verify = time.Since(step).Seconds()
	return state.LastCommit, nil
}

// waitForRecovery returns nil once Postgres accepts writes.
func (r Runner) waitForRecovery(ctx context.Context, machine string) error {
	for {
		out, code, err := r.Machines.Exec(ctx, machine, "postgres", "psql", "-U", "postgres", "-XAtc", "select pg_is_in_recovery()")
		if err == nil && code == 0 && strings.TrimSpace(out) == "f" {
			return nil
		}
		running, err := r.Machines.Running(ctx, machine)
		if err != nil {
			return err
		}
		if !running {
			logs, err := r.Machines.Logs(ctx, machine, 200)
			if err != nil {
				logs = err.Error()
			}
			if strings.Contains(logs, "recovery ended before configured recovery target was reached") {
				return fmt.Errorf("%w:\n%s", ErrNotReached, explain(logs))
			}
			return fmt.Errorf("the recovery failed:\n%s", explain(logs))
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

// notReached says why the WAL ended before the target, if that is what happened.
func notReached(err error, plan Plan) error {
	switch {
	case !errors.Is(err, ErrNotReached):
		return err
	case plan.Gap != nil:
		return fmt.Errorf("%w: %w", plan.Gap, ErrNotReached)
	}
	return fmt.Errorf("%w\nNo commit after the target has been archived. If the database was idle then, --latest gives the same data", err)
}

// explain picks the lines that say why the machine stopped.
func explain(logs string) string {
	var why []string
	for line := range strings.Lines(logs) {
		if strings.Contains(line, "does not exist") {
			continue // the normal end of the archive
		}
		if strings.Contains(line, "the database system is ") {
			continue // the answer to waitForRecovery's own questions
		}
		if strings.Contains(line, "FATAL") || strings.HasPrefix(line, "akuda-wal:") || strings.HasPrefix(line, "ERROR") {
			why = append(why, line)
		}
	}
	if len(why) == 0 {
		return tail(logs, 10)
	}
	return tail(strings.Join(why, ""), 10)
}

func tail(text string, lines int) string {
	all := strings.Split(strings.TrimSpace(text), "\n")
	return strings.Join(all[max(0, len(all)-lines):], "\n")
}

// state is what akuda-verify prints once its own checks have passed.
type state struct {
	RecoveryEnded bool       `json:"recovery_ended"`
	LastCommit    *time.Time `json:"last_commit"`
	ReplayedTo    string     `json:"replayed_to"`
}

func parseState(out string) (state, error) {
	var s state
	line := tail(out, 1)
	if err := json.Unmarshal([]byte(line), &s); err != nil {
		return s, fmt.Errorf("akuda-verify printed %q", line)
	}
	return s, nil
}

// checkState compares the restored database with what was asked for.
func checkState(s state, plan Plan, target *time.Time) error {
	if !s.RecoveryEnded {
		return errors.New("the database is still in recovery")
	}
	if target != nil {
		if s.LastCommit != nil && s.LastCommit.After(*target) {
			return fmt.Errorf("the last commit is of %s, after the target", s.LastCommit.UTC().Format(time.RFC3339Nano))
		}
		return nil
	}
	// Postgres takes a segment that has vanished for the end of the archive, so
	// check that it got as far as the listing did.
	replayed, err := parseLSN(s.ReplayedTo)
	if err != nil {
		return err
	}
	if start := plan.Through.Number * (16 << 20); replayed <= start {
		return fmt.Errorf("recovery ended at %s, before WAL segment %s", s.ReplayedTo, plan.Through)
	}
	return nil
}

func parseLSN(text string) (uint64, error) {
	high, low, ok := strings.Cut(text, "/")
	h, err1 := strconv.ParseUint(high, 16, 32)
	l, err2 := strconv.ParseUint(low, 16, 32)
	if !ok || err1 != nil || err2 != nil {
		return 0, fmt.Errorf("%q is not a WAL position", text)
	}
	return h<<32 | l, nil
}
