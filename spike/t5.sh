#!/usr/bin/env bash
# T5: Postgres with its data on a second disk survives stop and start.
set -euo pipefail
. "$(dirname "$0")/lib.sh"
until [[ $(vx disk get "$(cat ~/virtax-one/disk-pg)" --json | jq -r .state) != making ]]; do sleep 2; done
NET=$(vx network create --name t5 --json | id)
BOOT=$(vx disk copy "$(cat ~/virtax-one/disk-pg)" --name t5-boot --json | id); vx disk wait "$BOOT" 2>/dev/null
DATA=$(vx disk create 20G --name t5-data --json | id); vx disk wait "$DATA" 2>/dev/null
M=$(vx machine create "$BOOT" --name t5-pg --net "eth0=$NET" --egress eth0=none --block "data=$DATA:/var/lib/postgresql/data" \
  --env PGDATA=/var/lib/postgresql/data/pgdata --env POSTGRES_HOST_AUTH_METHOD=trust --wait --json | id)
echo "machine $M, data disk $DATA"
sql() { vx machine exec "$M" -- psql -h 127.0.0.1 -U postgres -XAtc "$1"; }
up() { for i in $(seq 60); do sql 'select 1' >/dev/null 2>&1 && return; sleep 1; done; vx machine logs "$M" | tail -20; exit 1; }
up
echo "--- mounts"; vx machine exec "$M" -- sh -c 'df -h / /var/lib/postgresql/data; for b in /sys/block/vd*; do echo "$b serial=$(cat $b/serial)"; done'
sql 'select version()'; sql 'show data_directory'
sql "create table t as select i, md5(i::text) h from generate_series(1,200000) i" 
SUM='select count(*), md5(string_agg(h, chr(44) order by i)) from t'
A=$(sql "$SUM"); S1=$(sql 'select pg_postmaster_start_time()'); echo "before: $A, started $S1"
echo "--- stop, start"; vx machine stop "$M" --wait; vx machine start "$M" --wait; up
B=$(sql "$SUM"); S2=$(sql 'select pg_postmaster_start_time()'); echo "after:  $B, started $S2"
echo "--- Postgres's log since the start"; vx machine logs "$M" 2>&1 | tee $TMP/log
check "the same rows" "$A" "$B"
check "Postgres started again" yes "$([[ "$S1" != "$S2" ]] && echo yes || echo no)"
check "it had been shut down cleanly" yes "$(grep -q 'database system was shut down at' $TMP/log && ! grep -q 'not properly shut down' $TMP/log && echo yes || echo no)"
verdict T5
