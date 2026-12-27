package restore

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/linoxbt/akuda/internal/guest"
	"github.com/linoxbt/akuda/internal/vx"
)

// FirstBackup returns once a machine's lineage has a complete base backup. Until
// then the lineage cannot be restored.
func FirstBackup(ctx context.Context, machines vx.Machines, machine string) error {
	_, err := runBackup(ctx, machines, machine, true)
	if errors.Is(err, vx.ErrNoGuestServices) {
		out, code, err := machines.Exec(ctx, machine, "postgres", "akuda-wal", "backup")
		if err == nil && code != 0 {
			err = errors.New(tail(out, 5))
		}
		if err != nil {
			return fmt.Errorf("the first base backup failed: %w", err)
		}
		return nil
	}
	if err != nil {
		return fmt.Errorf("the first base backup: %w", err)
	}
	return nil
}

// BackupNow takes a base backup now, or waits for one that runs already.
func BackupNow(ctx context.Context, machines vx.Machines, machine string) (guest.Backup, error) {
	return runBackup(ctx, machines, machine, false)
}

func runBackup(ctx context.Context, machines vx.Machines, machine string, ifNone bool) (guest.Backup, error) {
	begin := func() (b guest.Backup, err error) {
		err = machines.Call(ctx, machine, guest.Service, guest.BackupNowMethod, guest.BackupRequest{IfNone: ifNone}, &b)
		return b, err
	}
	b, err := begin()
	for restarts := 0; err == nil && b.Running; {
		select {
		case <-ctx.Done():
			return b, ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
		var s guest.Status
		if err = machines.Call(ctx, machine, guest.Service, guest.StatusMethod, struct{}{}, &s); err != nil {
			break
		}
		if s.Backup.ID >= b.ID {
			b = s.Backup
			continue
		}
		// The service counts from 1 again, so it has restarted, and the backup it
		// ran has ended with it or is not known to be complete.
		if restarts++; restarts > 3 {
			return b, errors.New("the guest service restarts again and again")
		}
		b, err = begin()
	}
	if err == nil && b.Error != "" {
		err = errors.New(b.Error)
	}
	return b, err
}
