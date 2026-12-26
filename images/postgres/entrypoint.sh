#!/bin/bash
# Waits until this machine has an archive, then starts Postgres.
set -euo pipefail

mkdir -p /run/akuda # /run can be empty after a boot

if [[ -n "${AKUDA_ARCHIVE_TIMEOUT:-}" ]]; then
  [[ "$AKUDA_ARCHIVE_TIMEOUT" =~ ^[0-9]+(s|min)$ ]] ||
    { echo "AKUDA_ARCHIVE_TIMEOUT must look like 10s or 1min" >&2; exit 1; }
  echo "archive_timeout = $AKUDA_ARCHIVE_TIMEOUT" >/run/akuda/postgresql.conf
fi

akuda-wal identity
[[ -s "$PGDATA/PG_VERSION" ]] || akuda-wal check-new

exec docker-entrypoint.sh "$@"
