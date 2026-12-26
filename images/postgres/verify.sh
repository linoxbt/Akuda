#!/bin/bash
# Checks a restored database. Prints its state as one line of JSON if pg_amcheck
# finds nothing wrong. Runs as postgres.
set -euo pipefail
export PGUSER=postgres

# pg_amcheck needs an extension. Remove it again where it was not there before.
mapfile -t added < <(
  psql -XAtc "select datname from pg_database where datallowconn" | while IFS= read -r db; do
    [[ "$(PGDATABASE="$db" psql -XAtc "select count(*) from pg_extension where extname = 'amcheck'" </dev/null)" == 1 ]] || echo "$db"
  done
)
code=0
pg_amcheck --all --install-missing --heapallindexed >&2 || code=$?
for db in "${added[@]}"; do PGDATABASE="$db" psql -Xqc "drop extension if exists amcheck" >&2; done
[[ $code == 0 ]] || { echo "pg_amcheck found damage, exit code $code" >&2; exit 1; }

psql -XAtc "select json_build_object('recovery_ended', not pg_is_in_recovery(),
  'last_commit', pg_last_xact_replay_timestamp(), 'replayed_to', pg_last_wal_replay_lsn())" | tr -d '\n'
echo
