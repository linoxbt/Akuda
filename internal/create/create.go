// Package create makes new databases.
package create

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/linoxbt/akuda/internal/certs"
	"github.com/linoxbt/akuda/internal/client"
	"github.com/linoxbt/akuda/internal/guest"
	"github.com/linoxbt/akuda/internal/restore"
	"github.com/linoxbt/akuda/internal/store"
	"github.com/linoxbt/akuda/internal/vx"
)

const (
	pgMajor      = 17
	readyTimeout = 3 * time.Minute
)

// ErrExists means that the name is taken.
var ErrExists = errors.New("there is a database with this name")

// Runner creates databases.
type Runner struct {
	Bucket   *store.Bucket
	Machines vx.Machines
	Gateway  string // the gateway's URL, as machines reach it
	Log      func(format string, args ...any)
	// Host is where clients reach a port: a name or an IP address.
	Host func(vx.Port) string
}

// Report is the result. The password is in no other output of Akuda.
type Report struct {
	Database string  `json:"database"`
	Name     string  `json:"name"`
	Lineage  string  `json:"lineage"`
	Machine  string  `json:"machine"`
	Port     vx.Port `json:"port"`
	Password string  `json:"password"` // of client.Role
	Seconds  float64 `json:"seconds"`
}

// Free returns ErrExists if another database than the one with this ID has the
// name.
func (r Runner) Free(ctx context.Context, name, id string) error {
	switch db, err := r.Bucket.FindDatabase(ctx, name); {
	case errors.Is(err, store.ErrNotFound):
		return nil
	case err != nil:
		return err
	case db.ID != id:
		return fmt.Errorf("%w: %s is %s", ErrExists, name, db.ID)
	}
	return nil
}

// Run does the steps that the journal does not have yet. After a crash or an
// error, running it again with the same journal goes on, and removes what an
// unfinished step left on the server.
func (r Runner) Run(ctx context.Context, j *Journal) (Report, error) {
	start := time.Now()
	defer r.Machines.Close()
	if err := r.Free(ctx, j.Name, j.ID); err != nil {
		return Report{}, err
	}
	if err := r.machine(ctx, j); err != nil {
		return Report{}, err
	}
	if err := r.records(ctx, j); err != nil {
		return Report{}, err
	}
	if err := r.waitUntilReady(ctx, j.Machine); err != nil {
		return Report{}, err
	}
	archive, err := restore.ReadArchive(ctx, r.Bucket, j.Lineage)
	if err != nil {
		return Report{}, err
	}
	if len(archive.Backups) == 0 {
		r.Log("Postgres runs, taking the first base backup")
		if err := restore.FirstBackup(ctx, r.Machines, j.Machine); err != nil {
			return Report{}, err
		}
	}
	authority, err := j.Authority()
	if err != nil {
		return Report{}, err
	}
	port, err := r.Machines.ReservePort(ctx, j.ID, j.Name, j.From)
	if err != nil {
		return Report{}, fmt.Errorf("the public port: %w", err)
	}
	if err := certs.Install(ctx, r.Machines, j.Machine, authority, r.Host(port)); err != nil {
		return Report{}, err
	}
	port, err = r.Machines.OpenPort(ctx, j.ID, j.Name, j.Machine, j.From)
	if err != nil {
		return Report{}, fmt.Errorf("the public port: %w", err)
	}
	return Report{
		Database: j.ID, Name: j.Name, Lineage: j.Lineage, Machine: j.Machine,
		Port: port, Password: j.Password, Seconds: time.Since(start).Seconds(),
	}, nil
}

// machine makes the machine, unless an earlier run did.
func (r Runner) machine(ctx context.Context, j *Journal) error {
	if j.Machine != "" {
		running, err := r.Machines.Running(ctx, j.Machine)
		if err != nil {
			return err
		}
		if running {
			r.Log("going on with machine %s", j.Machine)
			return nil
		}
		// Once the record exists, there can be data in it.
		if _, _, err := r.Bucket.GetDatabase(ctx, j.ID); !errors.Is(err, store.ErrNotFound) {
			return errors.Join(fmt.Errorf("machine %s of %s does not run", j.Machine, j.Name), err)
		}
	}
	if j.Started {
		r.Log("removing what the last try left on the server")
		if err := r.Machines.Remove(ctx, j.Lineage); err != nil {
			return err
		}
	}
	// A new lineage each time, because the last one can have an owner already,
	// and that is for life.
	j.Lineage, j.Machine, j.Started = store.NewLineageID(time.Now()), "", true
	if err := j.Save(); err != nil {
		return err
	}
	id, err := r.Machines.Create(ctx, vx.MachineSpec{
		Name: j.Name, Lineage: j.Lineage, CPUs: j.CPUs, Memory: j.Memory, DataDisk: j.DataDisk,
		Env:      map[string]string{"AKUDA_GATEWAY": r.Gateway, "AKUDA_BUCKET": r.Bucket.Name()},
		Secrets:  map[string]string{"WALG_LIBSODIUM_KEY": j.Key, client.PasswordEnv: j.Password},
		Services: guest.For(r.Gateway, r.Bucket.Name()),
	})
	if err != nil {
		return fmt.Errorf("create the machine: %w", err)
	}
	j.Machine = id
	r.Log("machine %s will own %s", j.Machine, j.Lineage)
	return j.Save()
}

// records gives the machine its lineage. Each write happens once. If an earlier
// run did it, the record must say the same.
func (r Runner) records(ctx context.Context, j *Journal) error {
	now := time.Now().UTC()
	signer, err := store.NewSigner(j.Key)
	if err != nil {
		return err
	}
	err = r.Bucket.CreateLineage(ctx, store.Lineage{ID: j.Lineage, DB: j.ID, OwnerMachine: j.Machine, Reason: "create", CreatedAt: now}, signer)
	if errors.Is(err, store.ErrConflict) {
		var l store.Lineage
		if l, err = r.Bucket.GetLineage(ctx, j.Lineage); err == nil && l.OwnerMachine != j.Machine {
			err = fmt.Errorf("%s belongs to machine %s", l.ID, l.OwnerMachine)
		}
	}
	if err != nil {
		return fmt.Errorf("write the lineage record: %w", err)
	}
	err = r.Bucket.CreateMachine(ctx, store.Machine{Machine: j.Machine, Own: &j.Lineage, Read: []string{}})
	if errors.Is(err, store.ErrConflict) {
		var m store.Machine
		if m, err = r.Bucket.GetMachine(ctx, j.Machine); err == nil && (m.Own == nil || *m.Own != j.Lineage) {
			err = fmt.Errorf("machine %s has another lineage", j.Machine)
		}
	}
	if err != nil {
		return fmt.Errorf("write the machine record: %w", err)
	}
	db := store.Database{
		ID: j.ID, Name: j.Name, PGMajor: pgMajor, CPUs: j.CPUs, Memory: j.Memory, DataDisk: j.DataDisk,
		CurrentLineage: j.Lineage, History: []store.Tenure{{Lineage: j.Lineage, From: now}},
	}
	err = r.Bucket.CreateDatabase(ctx, db)
	if errors.Is(err, store.ErrConflict) {
		if db, _, err = r.Bucket.GetDatabase(ctx, j.ID); err == nil && db.CurrentLineage != j.Lineage {
			err = fmt.Errorf("the current lineage of %s is %s", j.Name, db.CurrentLineage)
		}
	}
	if err != nil {
		return fmt.Errorf("write the database record: %w", err)
	}
	if err := r.Bucket.SignHistory(ctx, db, signer); err != nil {
		return fmt.Errorf("write the signed history: %w", err)
	}
	return nil
}

func (r Runner) waitUntilReady(ctx context.Context, machine string) error {
	ctx, cancel := context.WithTimeout(ctx, readyTimeout)
	defer cancel()
	for {
		// Over TCP: while the image initialises a database, Postgres listens only
		// on its socket.
		out, code, err := r.Machines.Exec(ctx, machine, "postgres", "psql", "-h", "127.0.0.1", "-U", "postgres", "-XAtc", "select 1")
		if err == nil && code == 0 {
			return nil
		}
		running, runErr := r.Machines.Running(ctx, machine)
		if runErr != nil && ctx.Err() == nil {
			return runErr
		}
		if runErr == nil && !running {
			logs, err := r.Machines.Logs(ctx, machine, 10)
			if err != nil {
				logs = err.Error()
			}
			return fmt.Errorf("machine %s has stopped:\n%s", machine, logs)
		}
		select {
		case <-ctx.Done():
			return errors.Join(fmt.Errorf("Postgres on machine %s does not answer: %s", machine, strings.TrimSpace(out)), err, ctx.Err())
		case <-time.After(500 * time.Millisecond):
		}
	}
}
