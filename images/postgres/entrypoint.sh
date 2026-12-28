#!/bin/bash
# Waits until this machine has a record in the bucket, then starts Postgres. The database is
# a new one, or the base backup in AKUDA_RESTORE_BACKUP with the WAL up to
# AKUDA_RESTORE_TARGET, or all WAL if there is no target.
set -euo pipefail

mkdir -p /run/akuda # /run can be empty after a boot

if [[ -n "${AKUDA_ARCHIVE_TIMEOUT:-}" ]]; then
  [[ "$AKUDA_ARCHIVE_TIMEOUT" =~ ^[0-9]+(s|min)$ ]] ||
    { echo "AKUDA_ARCHIVE_TIMEOUT must look like 10s or 1min" >&2; exit 1; }
  echo "archive_timeout = $AKUDA_ARCHIVE_TIMEOUT" >/run/akuda/postgresql.conf
fi

akuda-wal identity
if [[ ! -s "$PGDATA/PG_VERSION" ]]; then
  akuda-wal check-new
  if [[ -n "${AKUDA_RESTORE_BACKUP:-}" ]]; then
    # Under another name until it is complete, so that a restart in the middle
    # begins again and does not start half a database.
    rm -rf "$PGDATA.part"
    install -d -o postgres -g postgres -m 700 "$PGDATA.part"
    PGDATA="$PGDATA.part" gosu postgres akuda-wal fetch-backup "$AKUDA_RESTORE_BACKUP"
    gosu postgres touch "$PGDATA.part/recovery.signal"
    sync
    mv -T "$PGDATA.part" "$PGDATA"
  fi
fi

# The image wants a password for the superuser of a new database. Nobody needs it, and
# pg_hba.conf keeps that role off the network, so it is thrown away.
if [[ ! -s "$PGDATA/PG_VERSION" ]]; then
  POSTGRES_PASSWORD=$(head -c 32 /dev/urandom | base64 -w 0); export POSTGRES_PASSWORD
fi
set -- "$@" -c hba_file=/etc/akuda/pg_hba.conf

if [[ -e "$PGDATA/recovery.signal" ]]; then
  # On the command line and not in a file: files end up in the next base backup,
  # and a restore from that would stop at this target again.
  set -- "$@" \
    -c "restore_command=/usr/local/bin/akuda-wal fetch \"%f\" \"%p\"" \
    -c "recovery_target_timeline=current" \
    -c "recovery_target_action=promote" \
    -c "recovery_target_time=${AKUDA_RESTORE_TARGET:-}"
fi

# Only the owner of a lineage archives. A fork or a drill would keep all its WAL
# for ever, because the gateway refuses it. This wins over any other setting.
role=$(akuda-wal role)
[[ "$role" == owner ]] || set -- "$@" -c "archive_command=/bin/true"

# This shell stays process 1 and Postgres is its child. Process 1 inherits every
# process that loses its parent. If that is Postgres, and such a process is
# killed, for example wal-g of an interrupted backup, Postgres takes it for a
# crash of its own and restarts with all connections. The shell only reaps it.
set +e
set -m # without this the child would ignore SIGINT, the signal to stop
docker-entrypoint.sh "$@" &
postgres=$!
set +m
for signal in INT TERM QUIT HUP; do trap "kill -$signal $postgres" $signal; done
while true; do
  wait $postgres; code=$?
  kill -0 $postgres 2>/dev/null || exit $code # else a signal ended the wait
done
