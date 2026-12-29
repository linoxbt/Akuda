package restore

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/linoxbt/akuda/internal/store"
)

// DrillReport is the result of a drill, and its record in the bucket.
type DrillReport struct {
	ID         string     `json:"drill"`
	Database   string     `json:"database"`
	Name       string     `json:"name"`
	Result     string     `json:"result"` // passed or failed
	Error      string     `json:"error,omitempty"`
	Lineage    string     `json:"lineage"`
	FromCopy   bool       `json:"from_copy,omitempty"` // read from the second bucket
	Backup     string     `json:"backup"`
	Machine    string     `json:"machine"` // which is gone
	Target     *time.Time `json:"target"`
	LastCommit *time.Time `json:"last_commit"`
	Started    time.Time  `json:"started"`
	Seconds    Timings    `json:"seconds"`
	// Left says that the drill could not remove all it made.
	Left bool `json:"left_something,omitempty"`
}

// Drill restores a database onto a machine that owns nothing, checks it like a
// real restore, removes it and writes the result to the bucket. made is told the
// machine's ID before the machine gets a record.
//
// A drill that began always leaves a report. The error says what failed.
func (r Runner) Drill(ctx context.Context, id string, o Options, made func(machine string) error) (DrillReport, error) {
	start := time.Now()
	report := DrillReport{ID: id, Database: o.DB, Target: o.Target, Started: start.UTC(), FromCopy: o.FromCopy, Result: "failed"}
	db, _, err := r.load(ctx, o)
	if err != nil {
		return report, err
	}
	report.Name = db.Name
	defer r.Machines.Close()
	err = r.drill(ctx, db, o, made, start, &report)

	// Also after an interrupt, so not with ctx.
	end, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
	defer cancel()
	left := r.Machines.Remove(end, id)
	if report.Machine != "" {
		left = errors.Join(left, r.Bucket.DeleteMachine(end, report.Machine))
	}
	report.Left, err = left != nil, errors.Join(err, left)
	report.Seconds.Total = time.Since(start).Seconds()
	if err == nil {
		report.Result = "passed"
	} else {
		report.Error = err.Error()
	}
	if writeErr := r.Bucket.CreateDrill(end, db.ID, start, report); writeErr != nil {
		err = errors.Join(err, fmt.Errorf("write the drill's record: %w", writeErr))
	}
	return report, err
}

func (r Runner) drill(ctx context.Context, db store.Database, o Options, made func(string) error, start time.Time, report *DrillReport) error {
	plan, err := r.plan(ctx, db, o, o.Target)
	if err != nil {
		return err
	}
	report.Lineage, report.Backup = plan.Lineage, plan.Backup.Name
	r.Log("%s can be restored to %s", plan.Lineage, plan.Window)
	r.Log("using %s and the WAL up to %s", plan.Backup.Name, plan.Through)
	// No guest service: it would have nothing to back up or to switch off.
	report.Machine, err = r.Machines.Create(ctx, r.spec(db, plan, o, report.ID))
	if err != nil {
		return fmt.Errorf("create the machine: %w", err)
	}
	r.Log("machine %s will own nothing", report.Machine)
	if err := made(report.Machine); err != nil {
		return err
	}
	until := time.Now().UTC().Add(readGrant)
	if err := r.Bucket.CreateMachine(ctx, store.Machine{Machine: report.Machine, Read: []string{plan.Lineage}, ReadUntil: &until, ReadFrom: readFrom(o)}); err != nil {
		return fmt.Errorf("write the machine record: %w", err)
	}
	report.LastCommit, err = r.recoverAndVerify(ctx, report.Machine, plan, o.Target, start, &report.Seconds)
	if err == nil {
		r.Log("verified, removing the machine")
	}
	return err
}
