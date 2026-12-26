#!/bin/bash
# Waits until this machine has an archive, then starts Postgres. The database is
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

if [[ -e "$PGDATA/recovery.signal" ]]; then
  # On the command line and not in a file: files end up in the next base backup,
  # and a restore from that would stop at this target again.
  set -- "$@" \
    -c "restore_command=/usr/local/bin/akuda-wal fetch \"%f\" \"%p\"" \
    -c "recovery_target_timeline=current" \
    -c "recovery_target_action=promote" \
    -c "recovery_target_time=${AKUDA_RESTORE_TARGET:-}"
fi

exec docker-entrypoint.sh "$@"
