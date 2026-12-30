package standby

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/linoxbt/akuda/internal/fork"
	"github.com/linoxbt/akuda/internal/store"
	"github.com/linoxbt/akuda/internal/zeroloss"
)

// ErrOldBuild means that the machine was made before there was a zero-loss mode.
var ErrOldBuild = errors.New("the database's machine is from an earlier version of Akuda, which has no zero-loss mode. akuda restore --latest --replace moves the database to a new machine")

// portOf is under what the receiver's port is found. It is not the clients' port.
func portOf(db string) string { return db + "-receiver" }

func (r Runner) primary(ctx context.Context, name string) (store.Database, string, error) {
	db, err := r.Bucket.FindDatabase(ctx, name)
	if err != nil {
		return db, "", err
	}
	l, err := r.Bucket.GetLineage(ctx, db.CurrentLineage)
	if err != nil {
		return db, "", fmt.Errorf("lineage %s: %w", db.CurrentLineage, err)
	}
	running, err := r.Machines.Running(ctx, l.OwnerMachine)
	if err == nil && !running {
		err = fmt.Errorf("%s does not run on this server. This command belongs on the server of the primary", name)
	}
	return db, l.OwnerMachine, err
}

func (r Runner) inMachine(ctx context.Context, machine string, args ...string) error {
	out, code, err := r.Machines.Exec(ctx, machine, "root", append([]string{"akuda-wal", "zero-loss"}, args...)...)
	switch {
	case err != nil:
		return err
	case code == 255 && strings.Contains(out, "usage:"):
		return ErrOldBuild
	case code != 0:
		return errors.New(strings.TrimSpace(out))
	}
	return nil
}

// State asks the primary's Postgres about the mode.
func (r Runner) state(ctx context.Context, machine string) (zeroloss.State, error) {
	out, err := r.sql(ctx, machine, zeroloss.StateQuery)
	if err != nil {
		return zeroloss.State{}, err
	}
	return zeroloss.Parse(out)
}

// On switches the mode on. It writes the link for the second server, waits until that one
// can take over and has everything, and only then makes commits wait for it. Until then
// nothing waits. Run again, it goes on where it was.
func (r Runner) On(ctx context.Context, name string, receiver netip.Addr, linkFile string, wait time.Duration) error {
	defer r.Machines.Close()
	db, machine, err := r.primary(ctx, name)
	if err != nil {
		return err
	}
	s, err := r.state(ctx, machine)
	if err != nil {
		return err
	}
	if s.On && s.Confirms() {
		if err := r.note(ctx, db.ID, db.CurrentLineage); err != nil {
			return err
		}
		r.Log("commits of %s wait for the second server already", name)
		return nil
	}
	if s.On {
		return fmt.Errorf("the mode is on already, and the second server does not confirm. akuda zero-loss off %s releases the commits that wait", name)
	}

	var link Link
	raw, err := os.ReadFile(linkFile)
	if err == nil {
		if json.Unmarshal(raw, &link) != nil || link.Database != db.ID {
			return fmt.Errorf("%s exists and is not the link of this database", linkFile)
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	if !s.Prepared || link.Lineage != db.CurrentLineage {
		link = Link{Database: db.ID, Name: db.Name, Lineage: db.CurrentLineage, Password: fork.RandomPassword()}
		verifier, err := fork.ScramVerifier(link.Password)
		if err != nil {
			return err
		}
		if err := r.inMachine(ctx, machine, "prepare", verifier); err != nil {
			return err
		}
	}
	port, err := r.Machines.OpenPort(ctx, portOf(db.ID), name+"-receiver", machine, []string{netip.PrefixFrom(receiver, receiver.BitLen()).String()})
	if err != nil {
		return fmt.Errorf("the port for the receiver: %w", err)
	}
	link.Host, link.Port = r.Host(port), port.Port
	if clients, err := r.Machines.FindPort(ctx, db.ID); err != nil {
		return err
	} else if clients.ID != "" {
		link.Clients = net.JoinHostPort(r.Host(clients), strconv.Itoa(clients.Port))
	}
	if err := writeJSON(linkFile, link); err != nil {
		return err
	}
	r.Log("The link is in %s. It holds a password that lets the second server read all data.\nCopy it and the recovery kit to %s, and run there:\n  akuda standby %s --link FILE --kit KIT --from CIDR\nPort %d is open only to %s. Commits do not wait yet. Waiting for the second server, up to %s", linkFile, receiver, name, port.Port, receiver, wait)

	for end := time.Now().Add(wait); ; {
		if s, err = r.state(ctx, machine); err != nil {
			return err
		}
		if s.Attached == zeroloss.Receiver && s.CaughtUp {
			if err = r.inMachine(ctx, machine, "enable"); err == nil {
				return r.note(ctx, db.ID, db.CurrentLineage)
			}
			r.Log("not yet: %v", err)
		}
		if time.Now().After(end) {
			return fmt.Errorf("the second server was not ready in %s, so commits do not wait for it. This server keeps the WAL for it until it is, or until akuda zero-loss off %s. The same command goes on waiting", wait, name)
		}
		if err := sleep(ctx, time.Second); err != nil {
			return err
		}
	}
}

// note writes into the database's record which lineage's commits all wait. A takeover
// refuses without it.
func (r Runner) note(ctx context.Context, id, lineage string) error {
	db, version, err := r.Bucket.GetDatabase(ctx, id)
	if err == nil && db.ZeroLoss != lineage {
		if lineage != "" && db.CurrentLineage != lineage {
			return fmt.Errorf("%s has gone on in lineage %s", db.Name, db.CurrentLineage)
		}
		db.ZeroLoss = lineage
		err = r.Bucket.ReplaceDatabase(ctx, db, version)
	}
	if err != nil {
		return fmt.Errorf("note in the bucket whether commits wait: %w", err)
	}
	return nil
}

// Off releases every commit that waits, and then takes away what the receiver used.
func (r Runner) Off(ctx context.Context, name string) error {
	db, machine, err := r.primary(ctx, name)
	if err != nil {
		return err
	}
	// First, because the second server may be away and not see that commits stop waiting.
	if err := r.note(ctx, db.ID, ""); err != nil {
		return fmt.Errorf("%w. Nothing was changed", err)
	}
	if err := r.inMachine(ctx, machine, "disable"); err != nil {
		return err
	}
	return r.Machines.ReleasePort(ctx, portOf(db.ID))
}
