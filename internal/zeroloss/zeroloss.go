// Package zeroloss is the part of the zero-loss mode that runs in the primary's
// machine: it makes commits wait for the receiver on the second server, and stops that.
package zeroloss

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/linoxbt/akuda/internal/pgfile"
)

const (
	// Receiver is the receiver's role, its slot, and its name once the second server
	// can take over. Commits only ever wait for this name.
	Receiver = "akuda_receiver"
	// Preparing is its name before that.
	Preparing = "akuda_receiver_preparing"

	// The folder is on the data disk, so that the setting is there after a restart, and
	// outside of PGDATA, so that no base backup has it: a restored database has no
	// receiver, and would wait for ever.
	folder = "/var/lib/postgresql/data/zero-loss"
	config = folder + "/postgresql.conf"

	// ReadOnly is included by Postgres. An old primary gets it.
	ReadOnly = "/run/akuda/read-only.conf"

	settings = "# Written by akuda zero-loss.\nsynchronous_standby_names = '" + Receiver + "'\nwal_sender_timeout = 10s\n"

	// marker is a comment on the receiver's role. It is in the WAL, so that a takeover can
	// tell whether commits really waited.
	markerOn  = "commits wait for the second server"
	markerOff = "commits do not wait"

	waitTime = 20 * time.Second
)

// SQL runs statements as the superuser, each on its own.
type SQL func(ctx context.Context, statements ...string) (string, error)

// local lets a statement of Akuda's own commit while the receiver is away.
const local = "set synchronous_commit = local"

// State is what the primary knows about the mode.
type State struct {
	On       bool `json:"on"`       // commits wait
	Prepared bool `json:"prepared"` // the slot exists
	// Attached is the name under which a receiver streams, or "".
	Attached string `json:"attached"`
	// CaughtUp means that it has flushed all WAL that this server had flushed just before.
	CaughtUp bool `json:"caught_up"`
	Sync     bool `json:"sync"` // Postgres takes its answers for commits
	// Heard is how long ago the receiver last said something, in seconds, or null.
	Heard *float64 `json:"heard_seconds"`
	// Waiting is the number of commits that wait now, and Oldest the time that the first of
	// them has waited, in seconds.
	Waiting int     `json:"waiting"`
	Oldest  float64 `json:"oldest_wait_seconds"`
	// Behind is how much WAL the slot keeps, in bytes.
	Behind int64  `json:"kept_wal_bytes"`
	Commit string `json:"synchronous_commit"`
}

// Confirms says whether the second server answers. Its status interval is 2 seconds.
func (s State) Confirms() bool { return s.Sync && s.Heard != nil && *s.Heard < 6 }

// StateQuery returns a State as JSON. It also works on a database from an earlier build.
const StateQuery = `with place as materialized (
  select case when pg_is_in_recovery() then null else pg_current_wal_flush_lsn() end as lsn
), receiver as (
  select application_name, sync_state, coalesce(flush_lsn >= place.lsn, false) as caught_up,
    extract(epoch from clock_timestamp() - reply_time) as heard
  from pg_stat_replication, place where usename = '` + Receiver + `' and state = 'streaming'
  order by reply_time desc nulls last limit 1
), waits as (
  select count(*) as n, coalesce(max(extract(epoch from clock_timestamp() - coalesce(state_change, query_start))), 0) as oldest
  from pg_stat_activity where wait_event = 'SyncRep'
)
select json_build_object(
  'on', current_setting('synchronous_standby_names') <> '',
  'prepared', exists (select from pg_replication_slots where slot_name = '` + Receiver + `'),
  'attached', coalesce((select application_name from receiver), ''),
  'caught_up', coalesce((select caught_up from receiver), false),
  'sync', coalesce((select sync_state = 'sync' from receiver), false),
  'heard_seconds', (select greatest(heard, 0) from receiver),
  'waiting', waits.n, 'oldest_wait_seconds', greatest(waits.oldest, 0),
  'kept_wal_bytes', coalesce((select (place.lsn - restart_lsn)::bigint from pg_replication_slots where slot_name = '` + Receiver + `'), 0),
  'synchronous_commit', current_setting('synchronous_commit'))
from waits, place`

func Read(ctx context.Context, sql SQL) (State, error) {
	var s State
	out, err := sql(ctx, StateQuery)
	if err != nil {
		return s, err
	}
	return Parse(out)
}

// Parse reads the answer to StateQuery.
func Parse(out string) (State, error) {
	var s State
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &s); err != nil {
		return s, fmt.Errorf("Postgres said %q about the zero-loss mode", out)
	}
	return s, nil
}

// Prepare makes the receiver's role with a password, given as a SCRAM verifier, and the
// slot. From then on this server keeps all WAL that the receiver does not have. With
// verifier "" the role keeps its password.
func Prepare(ctx context.Context, sql SQL, verifier string) error {
	if strings.ContainsAny(verifier, `'\`) {
		return errors.New("that is no password verifier")
	}
	statements := []string{local, `do $$ begin if not exists (select from pg_roles where rolname = '` + Receiver + `') then create role ` + Receiver + ` nologin; end if; end $$`}
	if verifier != "" {
		statements = append(statements, "alter role "+Receiver+" login replication nosuperuser nocreatedb nocreaterole nobypassrls connection limit 4 password '"+verifier+"'")
	}
	_, err := sql(ctx, append(statements,
		"select pg_create_physical_replication_slot('"+Receiver+"', true) where not exists (select from pg_replication_slots where slot_name = '"+Receiver+"')")...)
	return err
}

// Enable makes commits wait, and only if the receiver is there and has everything.
func Enable(ctx context.Context, sql SQL) error {
	s, err := Read(ctx, sql)
	switch {
	case err != nil:
		return err
	case s.Attached != Receiver || !s.CaughtUp:
		return fmt.Errorf("the second server is not ready: attached as %q, caught up: %v", s.Attached, s.CaughtUp)
	case s.Commit != "on":
		return fmt.Errorf("synchronous_commit is %q for this database, and must be on", s.Commit)
	}
	if err := pgfile.Folder(folder); err != nil {
		return err
	}
	if err := pgfile.Write(config, []byte(settings)); err != nil {
		return err
	}
	err = until(ctx, func(ctx context.Context) error {
		if _, err := sql(ctx, "select pg_reload_conf()"); err != nil {
			return err
		}
		s, err := Read(ctx, sql)
		if err == nil && !(s.On && s.Sync) {
			err = errors.New("Postgres does not wait for the receiver yet")
		}
		return err
	})
	if err != nil {
		return errors.Join(err, Release(ctx, sql))
	}
	// This commit waits like any other, so the receiver has it when it returns.
	_, err = sql(ctx, "comment on role "+Receiver+" is '"+markerOn+"'")
	return err
}

// Release lets every commit that waits go on, and none waits after it.
func Release(ctx context.Context, sql SQL) error {
	if _, err := os.Stat(config); err == nil {
		if err := pgfile.Write(config, []byte("# Switched off by akuda.\n")); err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return until(ctx, func(ctx context.Context) error {
		if _, err := sql(ctx, "select pg_reload_conf()"); err != nil {
			return err
		}
		setting, err := sql(ctx, "show synchronous_standby_names")
		if err == nil && setting != "" {
			err = fmt.Errorf("synchronous_standby_names is still %q", setting)
		}
		return err
	})
}

// Disable releases the commits and then removes what the receiver used.
func Disable(ctx context.Context, sql SQL) error {
	if err := Release(ctx, sql); err != nil {
		return err
	}
	return until(ctx, func(ctx context.Context) error {
		_, err := sql(ctx, local,
			"do $$ begin if exists (select from pg_roles where rolname = '"+Receiver+"') then alter role "+Receiver+" nologin password null; comment on role "+Receiver+" is '"+markerOff+"'; end if; end $$",
			"select pg_terminate_backend(pid) from pg_stat_replication where usename = '"+Receiver+"'",
			"select pg_drop_replication_slot(slot_name) from pg_replication_slots where slot_name = '"+Receiver+"'")
		return err
	})
}

// MarkerQuery returns t if commits waited for the second server at the end of the WAL
// that a promoted standby has.
const MarkerQuery = "select coalesce((select shobj_description(oid, 'pg_authid') = '" + markerOn + "' from pg_roles where rolname = '" + Receiver + "'), false)"

// Configured says whether this machine's data disk has the mode's setting.
func Configured() (bool, error) {
	raw, err := os.ReadFile(config)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return string(raw) == settings, err
}

func until(ctx context.Context, step func(context.Context) error) error {
	ctx, cancel := context.WithTimeout(ctx, waitTime)
	defer cancel()
	for {
		err := step(ctx)
		if err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(100 * time.Millisecond):
		}
	}
}
