package restore

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/linoxbt/akuda/internal/store"
)

// ErrOriginalRuns means that a machine of the database still runs on this server.
// Next to a restored copy it would go on confirming writes that the copy never gets.
var ErrOriginalRuns = errors.New("the original still runs")

// ErrNotArchived means that the original stopped with writes that are not in the
// bucket, so a restore of the latest state would lose them.
var ErrNotArchived = errors.New("the bucket does not have all that the original has confirmed")

const afterTimeout = 2 * time.Minute

// Living returns the machines that own a lineage of the database and are on this
// server and not stopped. Nobody can see the machines of another server from here.
func (r Runner) Living(ctx context.Context, db store.Database) ([]string, error) {
	var found []string
	for _, t := range db.History {
		l, err := r.lineage(ctx, t.Lineage)
		if errors.Is(err, store.ErrNotFound) {
			continue // without this record nobody can write to it
		}
		if err != nil {
			return nil, fmt.Errorf("lineage %s: %w", t.Lineage, err)
		}
		alive, err := r.Machines.Alive(ctx, l.OwnerMachine)
		if err != nil {
			return nil, fmt.Errorf("whether the original runs: %w", err)
		}
		if alive {
			found = append(found, l.OwnerMachine)
		}
	}
	return found, nil
}

// replace shuts the originals down, so that Postgres archives what is left. Before a
// restore of the latest state, that must be in the bucket: replace returns a plan that
// reaches it. The caller starts the machines again after an error.
func (r Runner) replace(ctx context.Context, db store.Database, plan Plan, o Options, originals []string) (Plan, error) {
	owner := ""
	if o.Target == nil {
		l, err := r.lineage(ctx, plan.Lineage)
		if err != nil {
			return plan, fmt.Errorf("lineage %s: %w", plan.Lineage, err)
		}
		owner = l.OwnerMachine
	}
	for _, id := range originals {
		r.Log("stopping the original, machine %s. Its clients are cut off now, and its disks stay.\nIf this restore is killed before its end, start it again with: vx machine start %s", id, id)
		logs, err := r.Machines.Shutdown(ctx, id)
		if err != nil {
			return plan, fmt.Errorf("stop the original: %w", err)
		}
		if id != owner {
			continue
		}
		last, ok := lastWritten(logs)
		if !ok {
			return plan, fmt.Errorf("%w: machine %s did not shut down cleanly", ErrNotArchived, id)
		}
		if plan, err = r.reaching(ctx, db, o, last); err != nil {
			return plan, err
		}
		if plan.Through.Number < last.Number {
			last.Timeline = plan.Through.Timeline
			return plan, fmt.Errorf("%w: it wrote up to WAL segment %s, and the bucket has %s", ErrNotArchived, last, plan.Through)
		}
		r.Log("the original has stopped, and all it wrote is in the bucket")
	}
	return plan, nil
}

// copyPatience is how long the second bucket may take to get the last segment.
const copyPatience = 3 * time.Minute

// reaching plans again. From the second bucket it waits until the copy has caught up.
func (r Runner) reaching(ctx context.Context, db store.Database, o Options, last Segment) (Plan, error) {
	for end := time.Now().Add(copyPatience); ; {
		plan, err := r.plan(ctx, db, o, nil)
		if !o.FromCopy || err != nil || plan.Through.Number >= last.Number || time.Now().After(end) {
			return plan, err
		}
		select {
		case <-ctx.Done():
			return plan, ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
}

var (
	checkpointLSN = regexp.MustCompile(`checkpoint complete:.*[ ;]lsn=([0-9A-F]+/[0-9A-F]+)`)
	wasShutDown   = "database system is shut down"
)

// lastWritten reads the log of a Postgres that has shut down, and returns the number of
// the last segment with something in it. Postgres ends that segment before its last checkpoint,
// which is then all there is in the next one. The log does not say the timeline.
func lastWritten(logs string) (Segment, bool) {
	all := checkpointLSN.FindAllStringSubmatchIndex(logs, -1)
	if len(all) == 0 {
		return Segment{}, false
	}
	m := all[len(all)-1]
	position, err := parseLSN(logs[m[2]:m[3]])
	if err != nil || position < 16<<20 || !strings.Contains(logs[m[1]:], wasShutDown) {
		return Segment{}, false
	}
	return Segment{Number: position/(16<<20) - 1}, true
}

// after says what a failed restore has left, once it has looked. It starts the
// originals that it had stopped, unless the record could name the new machine.
func (r Runner) after(ctx context.Context, db store.Database, version string, report Report, stopped []string) string {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), afterTimeout) // also after an interrupt
	defer cancel()
	found, names, err := r.Bucket.DatabaseVersion(ctx, db.ID)
	var said []string
	switch {
	case err != nil:
		said = append(said, fmt.Sprintf("It is not known whether the record of %s has changed, because it could not be read again: %v.\nLook with akuda status %s before you do anything else", db.Name, err, db.Name))
	case found == version:
		said = append(said, fmt.Sprintf("The record of %s was read again and is unchanged", db.Name))
	default:
		said = append(said, fmt.Sprintf("The record of %s has been changed by somebody else meanwhile, and now names %s", db.Name, names))
	}
	if report.Machine != "" {
		said = append(said, fmt.Sprintf("No port leads to machine %s, which is left for a look", report.Machine))
	}
	for _, id := range stopped {
		alive, aliveErr := r.Machines.Alive(ctx, id)
		if aliveErr == nil && alive {
			said = append(said, fmt.Sprintf("The original, machine %s, still runs", id))
		} else if found != version || err != nil {
			said = append(said, fmt.Sprintf("The original, machine %s, stays stopped. vx machine start %s starts it again", id, id))
		} else if err := r.Machines.Start(ctx, id); err != nil {
			said = append(said, fmt.Sprintf("The original, machine %s, could not be started again: %v", id, err))
		} else {
			said = append(said, fmt.Sprintf("The original, machine %s, was started again", id))
		}
	}
	return strings.Join(said, "\n")
}
