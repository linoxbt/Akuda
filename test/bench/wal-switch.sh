#!/usr/bin/env bash
# What segments of 64 MB cost a quiet database, which ends one every 10 seconds:
# wal-switch.sh [SECONDS] [RUNS]. A client commits 10 small rows a second.
. "$(dirname "$0")/wal-lib.sh"
LONG=${1:-60} RUNS=${2:-3} DISK=20G
base 16; get_pgbench "$M"; base 64
echo "insert into probe default values;" >"$TMP/probe.sql"
for s in 16 64; do use $s; sql "create table probe (n bigserial primary key, at timestamptz default clock_timestamp()); alter table probe owner to app" >/dev/null; done
HOSTDISK=$(lsblk -no pkname "$(findmnt -no SOURCE /)")
host() { awk -v d="$HOSTDISK" '$3 == d {print $10 * 512 / 1e6}' /proc/diskstats; }
# state: MB written to the machine's disks, CPU s of all pushes, archived segments, LSN in bytes
state() { in_shop "cat /sys/block/vd*/stat | awk '{s += \$7} END {printf \"%.1f \", s * 512 / 1e6}'; walbench watch /tmp/w1 & p=\$!; sleep 0.3; kill \$p; head -1 /tmp/w1 | cut -d' ' -f4"; }
measure() { # SIZE
  use "$1"; [[ "$(sql "show archive_timeout")" == 10s ]] || exit 1
  pgb_exec -n -c 1 -R 10 -T 3000 -f "$TMP/probe.sql" -l --log-prefix="$TMP/probe-log" >"$TMP/probe" 2>&1 & local probe=$!
  sleep 5; sql checkpoint >/dev/null; sleep 11
  local w0 c0 w1 c1 h0 h1 n0 n1 b0 b1 l0 l1
  read -r w0 c0 < <(state | xargs); h0=$(host); n0=$(sql "select archived_count from pg_stat_archiver"); l0=$(wal_bytes); b0=$(gateway_log "$LIN" | jq -s 'map(.bytes_in) | add')
  sleep "$LONG"
  read -r w1 c1 < <(state | xargs); h1=$(host); n1=$(sql "select archived_count from pg_stat_archiver"); l1=$(wal_bytes); b1=$(gateway_log "$LIN" | jq -s 'map(.bytes_in) | add')
  kill $probe; wait $probe 2>/dev/null || true
  local w h c u; w=$(calc %.1f "($w1 - $w0) / $LONG * 10") h=$(calc %.1f "($h1 - $h0) / $LONG * 10") c=$(calc %.2f "($c1 - $c0) / ($n1 - $n0)") u=$(calc %.0f "($b1 - $b0) / ($n1 - $n0) / 1000")
  echo "      $1 MB segments: in $LONG s $((n1 - n0)) segments archived. For every 10 s: $w MB written to the machine's disks, $h MB to the server's disk. For each segment: $c CPU s, $u kB sent to the bucket"
  echo "$1 $w $h $c $u" >>"$TMP/all"
}
echo "--- a client commits 10 rows a second, archive_timeout is 10 s"
for i in $(seq "$RUNS"); do if ((i % 2)); then measure 16; measure 64; else measure 64; measure 16; fi; done
of() { awk -v k="$1" -v f="$2" '$1 == k {print $f}' "$TMP/all"; }
for k in 16 64; do
  summary "quiet database, $k MB segments, written to the machine's disks every 10 s" MB $(of $k 2)
  summary "quiet database, $k MB segments, written to the server's disk every 10 s" MB $(of $k 3)
  summary "quiet database, $k MB segments, CPU for each push" s $(of $k 4)
  summary "quiet database, $k MB segments, sent to the bucket for each" kB $(of $k 5)
done
m() { of "$1" "$2" | sort -g | awk '{v[NR] = $1} END {print v[int((NR + 1) / 2)]}'; }
echo "      so 64 MB segments write $(calc %.1f "$(m 64 2) - $(m 16 2)") MB more every 10 s, $(calc %.0f "($(m 64 2) - $(m 16 2)) * 8.64") GB a day"
echo "--- Akuda's own commands on the database with 64 MB segments, as they are today"
echo "      This archive has 16 MB segments from before the change too, which no real one would have"
use 64; KIT=$TMP/kit64.json; N=$RUN-shop64
sql "insert into bulk select gen_random_bytes(1000) from generate_series(1, 1000)" >/dev/null; drained "$M" || true
try() { echo "\$ $*"; local c=0; "$@" >"$TMP/try" 2>&1 || c=$?; cut -c1-220 "$TMP/try" | show; echo "      exit code $c"; }
try bin/akuda status "$N"
try bin/akuda backup "$N"
try bin/akuda status "$N"
try bin/akuda restore "$N" --latest --kit "$KIT" --dry-run
try bin/akuda drill "$N" --kit "$KIT"
finish
