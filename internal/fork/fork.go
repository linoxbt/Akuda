// Package fork makes writable copies of running databases.
package fork

import (
	"context"
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/linoxbt/akuda/internal/certs"
	"github.com/linoxbt/akuda/internal/client"
	"github.com/linoxbt/akuda/internal/store"
	"github.com/linoxbt/akuda/internal/vx"
)

// settleTime is how long the guest service has to switch archiving off. Its hook
// runs before that, as the fork starts.
const settleTime = 20 * time.Second

// ErrNotRunning means that there is no memory to copy.
var ErrNotRunning = errors.New("the database's machine does not run")

// Runner forks databases.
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
	ID       string  `json:"fork"`
	Name     string  `json:"name"`
	Of       string  `json:"of_machine"`
	Lineage  string  `json:"of_lineage"`
	Machine  string  `json:"machine"`
	Port     vx.Port `json:"port"`
	Password string  `json:"password"`
	// Root is the certificate with which the fork's clients check it.
	Root []byte `json:"-"`
	// ArchivingOff is false if the fork still tries to archive. The gateway then
	// refuses each try, and WAL piles up on the fork's disk.
	ArchivingOff bool `json:"archiving_off"`
	// CommitsWait is true if the original is a zero-loss database and the fork still waits
	// for its second server.
	CommitsWait bool    `json:"commits_wait"`
	Seconds     Timings `json:"seconds"`
}

// Timings are in seconds from the start.
type Timings struct {
	Running float64 `json:"running"`
	Total   float64 `json:"total"`
}

// Run copies a running database. The copy has everything that was committed when
// the point was captured. It owns no lineage and is not backed up.
// made is told its machine's ID before that gets a record.
func (r Runner) Run(ctx context.Context, id, database, name string, from []string, made func(machine string) error) (Report, error) {
	start := time.Now()
	defer r.Machines.Close()
	db, err := r.Bucket.FindDatabase(ctx, database)
	if err != nil {
		return Report{}, err
	}
	lineage, err := r.Bucket.GetLineage(ctx, db.CurrentLineage)
	if err != nil {
		return Report{}, fmt.Errorf("lineage %s: %w", db.CurrentLineage, err)
	}
	report := Report{ID: id, Name: name, Of: lineage.OwnerMachine, Lineage: lineage.ID}
	running, err := r.Machines.Running(ctx, report.Of)
	if err != nil {
		return report, err
	}
	if !running {
		return report, fmt.Errorf("%s: %w", report.Of, ErrNotRunning)
	}
	report.Machine, err = r.Machines.Fork(ctx, vx.ForkSpec{
		Name: name, Mark: id, Of: report.Of,
		Env: map[string]string{"AKUDA_GATEWAY": r.Gateway, "AKUDA_BUCKET": r.Bucket.Name()},
	})
	if err != nil {
		return report, fmt.Errorf("copy machine %s: %w", report.Of, err)
	}
	report.Seconds.Running = time.Since(start).Seconds()
	r.Log("machine %s is a copy of %s and runs", report.Machine, report.Of)

	err = made(report.Machine)
	if err == nil {
		err = r.finish(ctx, &report, from)
	}
	if err != nil {
		err = errors.Join(err, r.Machines.Remove(ctx, id), r.Bucket.DeleteMachine(context.WithoutCancel(ctx), report.Machine))
		return report, fmt.Errorf("the fork was removed again: %w", err)
	}
	report.Seconds.Total = time.Since(start).Seconds()
	return report, nil
}

func (r Runner) finish(ctx context.Context, report *Report, from []string) error {
	// The record gives it nothing. It lets the machine start again, because one
	// without a record waits for it.
	if err := r.Bucket.CreateMachine(ctx, store.Machine{Machine: report.Machine, Read: []string{}}); err != nil {
		return fmt.Errorf("write the machine record: %w", err)
	}
	var err error
	if report.ArchivingOff, err = r.archivingOff(ctx, report.Machine); err != nil {
		return err
	}
	if !report.ArchivingOff {
		r.Log("warning: the guest service did not switch archiving off in %s. The gateway refuses what the fork archives, so the archive of %s is safe, but WAL piles up on the fork's disk until it is started again", settleTime, report.Of)
	}

	waits, err := r.psql(ctx, report.Machine, "show synchronous_standby_names")
	if err != nil {
		return fmt.Errorf("ask the fork whether its commits wait: %w: %s", err, waits)
	}
	if report.CommitsWait = waits != ""; report.CommitsWait {
		r.Log("warning: commits in the fork wait for the second server of %s, which never confirms them, because the guest service did not switch that off", report.Of)
	}

	report.Password = RandomPassword()
	verifier, err := ScramVerifier(report.Password)
	if err != nil {
		return err
	}
	// Only the verifier, because other users of this computer can read a command
	// line, and Postgres can log a statement.
	// Only on the fork's own disk, because its commits can still wait for the original's
	// second server.
	if out, err := r.psql(ctx, report.Machine, "set synchronous_commit = local; alter role "+client.Role+" password '"+verifier+"'"); err != nil {
		return fmt.Errorf("set the fork's password: %w: %s", err, out)
	}
	// It woke with the key and the certificate of the original. The authority of the
	// new one signs only this, and is forgotten.
	authority, err := certs.NewAuthority(report.ID, certs.NewKey())
	if err != nil {
		return err
	}
	report.Root = authority.Root()
	port, err := r.Machines.ReservePort(ctx, report.ID, report.Name, from)
	if err != nil {
		return fmt.Errorf("the public port: %w", err)
	}
	if err := certs.Install(ctx, r.Machines, report.Machine, authority, r.Host(port)); err != nil {
		return err
	}
	// Only now, so that nobody gets in with the password of the original.
	if report.Port, err = r.Machines.OpenPort(ctx, report.ID, report.Name, report.Machine, from); err != nil {
		return fmt.Errorf("the public port: %w", err)
	}
	return nil
}

// archivingOff waits until the fork's Postgres answers and archives nothing.
func (r Runner) archivingOff(ctx context.Context, machine string) (bool, error) {
	end := time.Now().Add(settleTime)
	for {
		out, err := r.psql(ctx, machine, "show archive_command")
		if err == nil && out == "/bin/true" {
			return true, nil
		}
		if time.Now().After(end) {
			if err != nil {
				return false, fmt.Errorf("Postgres in the fork does not answer: %w: %s", err, out)
			}
			return false, nil
		}
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
}

func (r Runner) psql(ctx context.Context, machine, statement string) (string, error) {
	out, code, err := r.Machines.Exec(ctx, machine, "postgres", "psql", "-U", "postgres", "-XAtqc", statement)
	out = strings.TrimSpace(out)
	if err == nil && code != 0 {
		err = fmt.Errorf("psql returned %d", code)
	}
	return out, err
}

func RandomPassword() string {
	raw := make([]byte, 16)
	rand.Read(raw)
	return hex.EncodeToString(raw)
}

// ScramVerifier returns what Postgres stores for a password, see RFC 5803.
func ScramVerifier(password string) (string, error) {
	salt := make([]byte, 16)
	rand.Read(salt)
	return scramWith(password, salt, 4096)
}

func scramWith(password string, salt []byte, rounds int) (string, error) {
	salted, err := pbkdf2.Key(sha256.New, password, salt, rounds, sha256.Size)
	if err != nil {
		return "", err
	}
	mac := func(text string) []byte {
		h := hmac.New(sha256.New, salted)
		h.Write([]byte(text))
		return h.Sum(nil)
	}
	stored := sha256.Sum256(mac("Client Key"))
	b64 := base64.StdEncoding.EncodeToString
	return fmt.Sprintf("SCRAM-SHA-256$%d:%s$%s:%s", rounds, b64(salt), b64(stored[:]), b64(mac("Server Key"))), nil
}
