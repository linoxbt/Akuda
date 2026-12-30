#!/usr/bin/env bash
# How fast WAL reaches the bucket during and after a bulk load, with one push at a
# time as Akuda does it, with 2, 4 and 8 at once, and with WAL segments of 64 MB, one
# at a time: wal-pushes.sh [MEGABYTES] [ORDER...]
# An ORDER is a round, such as 1,2,4,8,64. 64 means segments of 64 MB. A client
# commits 50 small rows a second all the time.
. "$(dirname "$0")/wal-lib.sh"
SIZE=${1:-2000}; shift || true
ORDERS=("${@:-}"); [[ -n "${ORDERS[0]}" ]] || ORDERS=(1,2,4,8,64 64,8,4,2,1 4,1,64,8,2)
DISK=20G
BASES=$(printf '%s\n' ${ORDERS[@]//,/ } | sed '/^64$/b; /^before$/b; s/.*/16/' | sort -u | xargs)
echo "insert into probe default values;" >"$TMP/probe.sql"
free_pool() { vx node get worker-0 --json | jq '.poolFree / 1e9 | round'; }
# New databases for every round: rewriting the same WAL files again and again uses up
# virtax's pool, and then every write waits. That stopped the first recording of this.
both() { # ROUND
  local s first=$NAME
  [[ $1 == 0 ]] || remove_machines "${ID[@]}"
  NAME=$RUN-r$1; for s in $BASES; do base $s; [[ -d "$TMP/pg" ]] || get_pgbench "$M"; done; NAME=$first
  for s in $BASES; do use $s; sql "create table probe (n bigserial primary key, at timestamptz default clock_timestamp()); alter table probe owner to app" >/dev/null; done
}
name_of() { case $1 in 1) echo "16 MB segments, 1 push at a time" ;; before) echo "the build before, 16 MB segments, 1 push at a time" ;; 64) echo "64 MB segments, 1 push at a time" ;; *) echo "16 MB segments, $1 pushes at once" ;; esac; }

measure() { # KIND
  local kind=$1 seg=16 n=$1 db=16 fails free probe watcher from mid to wal g0 g1 s line
  [[ $kind != 64 ]] || { seg=64 db=64 n=1; }
  [[ $kind != before ]] || { db=before n=1; }
  use $db; pushes "$n"; free=$(free_pool); fails=$(sql "select failed_count from pg_stat_archiver")
  [[ $free -gt 30 ]] || { check "GB free in virtax's pool, more than 30" yes "$free"; exit 1; }
  sql "set client_min_messages = warning; drop table if exists walbench; truncate probe" >/dev/null
  vx machine exec "$M" -- bash -c 'exec walbench watch /tmp/watch' >/dev/null 2>&1 & watcher=$!
  rm -f "$TMP"/probe-log*
  pgb_exec -n -c 1 -R 50 -T 3000 -f "$TMP/probe.sql" -l --log-prefix="$TMP/probe-log" >"$TMP/probe" 2>&1 & probe=$!
  sleep 3; sql checkpoint >/dev/null; drained "$M"
  g0=$(gateway_cpu); wal=$(wal_bytes); from=$(now)
  DATABASE_URL=$(url "$M") bin/walbench load $((SIZE * 1000000)) "$TMP/load.log" >"$TMP/load.out" 2>&1 || { show "$TMP/load.out"; kill $probe $watcher; check "the load" 0 1; exit 1; }
  mid=$(now); wal=$(($(wal_bytes) - wal))
  drained "$M" || { kill $probe $watcher; check "all WAL is archived" yes no; exit 1; }
  to=$(now); g1=$(gateway_cpu)
  sleep 1; kill $probe; wait $probe 2>/dev/null || true
  kill $watcher 2>/dev/null; wait $watcher 2>/dev/null || true; in_shop "pkill walbench || true"
  in_shop "cat /tmp/watch" >"$TMP/watch"
  s=$(bin/walbench sum "$TMP/watch" "$from" "$mid" "$to" $((seg * 1048576))) || { check "the measurements" yes no; exit 1; }
  local backlog_end backlog_max oldest_max push_cpu cpu_load cpu_after memory available running written
  eval "$(tr ' ' '\n' <<<"$s")"
  local longest p99
  read -r longest p99 < <(cat "$TMP"/probe-log* | awk -v b="$from" -v e="$to" '{t = $5 + $6 / 1e6} t > b && t <= e {print $3 / 1000}' | sort -n | awk '{v[NR] = $1} END {printf "%.0f %.0f\n", v[NR], v[int(NR * .99)]}')
  local t1 t2 all during after whole gw oom
  t1=$(calc %.1f "$mid - $from") t2=$(calc %.1f "$to - $mid") all=$(calc %.0f "$wal / 1e6")
  during=$(calc %.1f "($all - $backlog_end) / $t1") after=$(calc %.1f "$backlog_end / $t2") whole=$(calc %.1f "$all / ($to - $from)") gw=$(calc %.1f "$g1 - $g0")
  oom=$(in_shop "dmesg | grep -c 'Out of memory' || true")
  echo "      $all MB of WAL. Load $t1 s, then $t2 s until all was in the bucket. Archived $during MB/s during the load, $after MB/s after it, $whole MB/s over both"
  echo "      not in the bucket: $backlog_end MB when the load ended, $backlog_max MB at most, the oldest for $oldest_max s. Up to $running pushes ran at once"
  echo "      CPU of the machine: $cpu_load % during the load, $cpu_after % after. All pushes: $push_cpu CPU s. The gateway: $gw CPU s. Memory: pushes $memory MB at most, $available MB left at least, killed for lack of memory: $oom"
  echo "      the small client's longest commit: $longest ms, 99 of 100 within $p99 ms. Written to the disks: $written MB"
  for line in "during=$during" "after=$after" "whole=$whole" "load=$t1" "drain=$t2" "max=$backlog_max" "oldest=$oldest_max" "cpu=$push_cpu" "busy=$cpu_after" "memory=$memory" "left=$available" "longest=$longest" "gw=$gw"; do echo "$kind $line" >>"$TMP/all"; done
  echo "      failed pushes, by Postgres's count: $(($(sql "select failed_count from pg_stat_archiver") - fails)). Free in virtax's pool before the run: $free GB"
}
both 0
check "the clocks of the machine and this server differ by less than 0.1 s" yes "$(a=$(now); b=$(in_shop 'date +%s.%N'); c=$(now); awk -v a="$a" -v b="$b" -v c="$c" 'BEGIN {print (b > a - .1 && b < c + .1) ? "yes" : "no"}')"
echo "--- a first round to warm up, not counted"; SAVE=$SIZE SIZE=300; for k in ${BASES/16/1}; do echo "    $(name_of $k)"; measure $k; done; SIZE=$SAVE; rm "$TMP/all"
round=0
for order in "${ORDERS[@]}"; do
  round=$((round + 1)); echo "--- round $round: $order"; both $round
  for k in ${order//,/ }; do echo "    $(name_of "$k"), run $round"; measure "$k"; done
done
of() { awk -v k="$1" -v w="$2" '$1 == k && $2 ~ "^" w "=" {sub(/.*=/, "", $2); print $2}' "$TMP/all"; }
for k in before 1 2 4 8 64; do
  [[ -n "$(of $k whole)" ]] || continue
  n=$(name_of $k)
  summary "$n, archived over load and catching up" MB/s $(of $k whole)
  summary "$n, archived during the load" MB/s $(of $k during)
  summary "$n, archived after the load" MB/s $(of $k after)
  summary "$n, the load took" s $(of $k load)
  summary "$n, not in the bucket at most" MB $(of $k max)
  summary "$n, the oldest segment waited at most" s $(of $k oldest)
  summary "$n, CPU used by all pushes" s $(of $k cpu)
  summary "$n, CPU of the machine while catching up" % $(of $k busy)
  summary "$n, memory of the pushes at most" MB $(of $k memory)
  summary "$n, memory left in the machine at least" MB $(of $k left)
  summary "$n, longest commit of the small client" ms $(of $k longest)
done
finish
