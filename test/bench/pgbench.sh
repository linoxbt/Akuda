#!/usr/bin/env bash
# pgbench with archiving on and off, in turn, on one database with 1 CPU and 1 GB.
. "$(dirname "$0")/lib.sh"
DISK=20G SCALE=50 CLIENTS=8 SECONDS_EACH=60
shop_up; get_pgbench "$M"; target "$M" "$PASSWORD"
echo "\$ pgbench -i -s $SCALE"; pgb -i -q -s $SCALE 2>&1 | tail -1 | show
check "all WAL is archived" yes "$(yes_no drained "$M")"
echo "      size of the database: $(mb "$(sql "select pg_database_size('postgres')")") MB, shared_buffers $(sql "show shared_buffers")"

mode() { # on|off
  drained "$M" || true
  sql "alter system set archive_mode = $1" >/dev/null
  vx machine stop "$M" --wait >/dev/null 2>&1; vx machine start "$M" --wait >/dev/null 2>&1
  is() { [[ "$(sql "show archive_mode")" == "$1" ]]; }
  within 90 is "$1" || { check "archive_mode" "$1" "$(sql "show archive_mode")"; exit 1; }
  target "$M" "$PASSWORD"
}
echo "\$ pgbench -c $CLIENTS -j 2 -T $SECONDS_EACH, after a restart, 20 s to warm up and a checkpoint"
on=() off=() slow_on=() slow_off=() left=() rest=() n=0
for m in on off off on on off; do
  mode $m; n=$((n + 1))
  pgb -n -c $CLIENTS -j 2 -T 20 >/dev/null 2>&1; sql checkpoint >/dev/null
  [[ $m == off ]] || drained "$M"
  lsn=$(sql "select pg_current_wal_lsn()")
  pgb -n -c $CLIENTS -j 2 -T $SECONDS_EACH >"$TMP/pgb" 2>&1 || { show "$TMP/pgb"; check pgbench 0 1; exit 1; }
  w=$([[ $m == on ]] && waiting "$M" || echo 0); t=$(now)
  wal=$(sql "select round((pg_current_wal_lsn() - '$lsn') / 1e6)")
  tps=$(sed -n 's/^tps = \([0-9.]*\).*/\1/p' "$TMP/pgb"); ms=$(sed -n 's/^latency average = \([0-9.]*\).*/\1/p' "$TMP/pgb"); bad=$(sed -n 's/^number of failed transactions: \([0-9]*\).*/\1/p' "$TMP/pgb")
  line="      run $n, archiving $m: $tps tps, $ms ms on average, $bad failed, $wal MB of WAL"
  if [[ $m == on ]]; then
    drained "$M" || check "the archive catches up" yes no
    s=$(since "$t"); line+=", $w segments still waiting at the end, archived $s s later"
    on+=("$tps") slow_on+=("$ms") left+=("$w") rest+=("$s")
  else off+=("$tps") slow_off+=("$ms"); fi
  echo "$line"
done
summary "archiving on" tps "${on[@]}"; summary "archiving off" tps "${off[@]}"
summary "average latency, archiving on" ms "${slow_on[@]}"; summary "average latency, archiving off" ms "${slow_off[@]}"
summary "segments that waited when an archiving run ended" segments "${left[@]}"
summary "time until they were in the bucket" s "${rest[@]}"
finish
