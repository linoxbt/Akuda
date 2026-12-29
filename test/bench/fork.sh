#!/usr/bin/env bash
# How long a fork takes, and how long its parent's clients wait: fork.sh [RUNS]
# The wait is measured by a client, because the clock of a held machine may stop too.
. "$(dirname "$0")/lib.sh"
RUNS=${1:-5} DISK=20G
shop_up; get_pgbench "$M"
target "$M" "$PASSWORD"; pgb -i -q -s 10 >/dev/null 2>&1
sql "create table probe (n bigserial primary key, at timestamptz default clock_timestamp()); alter table probe owner to app" >/dev/null
echo "insert into probe default values;" >"$TMP/probe.sql"; echo "select 1;" >"$TMP/one.sql"
drained "$M"
# longest FROM TO: the longest commit that ended in between, in ms, as the client saw
# it. pgbench counts from when the commit was due, 100 times a second.
longest() { cat "$TMP"/probe-log* | awk -v b="$1" -v e="$2" '{t = $5 + $6 / 1e6} t > b && t <= e {n++; if ($3 > m) m = $3} END {printf "%.0f %d", m / 1000, n}'; }

load=
for kind in light heavy bulk; do
  echo "--- $kind: a client commits 100 rows a second$(case $kind in heavy) echo ', and 4 others run pgbench as fast as they can' ;; bulk) echo ', and another writes 20 MB of random data a second' ;; esac)"
  took=() first=() wait_=() base=()
  if [[ $kind == heavy ]]; then target "$M" "$PASSWORD"; pgb_exec -n -c 4 -T 3600 >"$TMP/load" 2>&1 & load=$!; sleep 10; fi
  if [[ $kind == bulk ]]; then
    kill $load; wait $load 2>/dev/null || true; drained "$M"
    echo "insert into bulk select gen_random_bytes(1024) from generate_series(1, 1000);" >"$TMP/bulk.sql"
    target "$M" "$PASSWORD"; pgb_exec -n -c 1 -R 20 -T 3600 -f "$TMP/bulk.sql" >"$TMP/load" 2>&1 & load=$!; sleep 10
  fi
  for i in $(seq "$RUNS"); do
    rm -f "$TMP"/probe-log*; target "$M" "$PASSWORD"
    pgb_exec -n -c 1 -R 100 -T 600 -f "$TMP/probe.sql" -l --log-prefix="$TMP/probe-log" >"$TMP/probe" 2>&1 & probe=$!
    sleep 2; from=$(now); sleep 15
    began=$(now); code=0
    bin/akuda fork "$NAME" --name "$RUN-fork$kind$i" --from $ONLY_ME --cert "$TMP/fork.crt" --json >"$TMP/fork.out" 2>"$TMP/fork.err" || code=$?
    done_=$(since "$began")
    [[ $code == 0 ]] || { show "$TMP/fork.err"; kill $probe ${load:-}; check "akuda fork" 0 $code; exit 1; }
    F=$(jq -r .machine "$TMP/fork.out"); OWNERS+=("$F")
    target "$F" "$(jq -r .password "$TMP/fork.out")"; pgb -n -t 1 -f "$TMP/one.sql" >"$TMP/first" 2>&1 || { show "$TMP/first"; check "a query to the fork" 0 1; }
    query=$(since "$began"); ended=$(now)
    sleep 4; kill $probe; wait $probe 2>/dev/null || true # the log is written in blocks
    read -r b bn < <(longest "$from" "$began"; echo); read -r w wn < <(longest "$began" "$ended"; echo)
    echo "      run $i: akuda fork $done_ s, first query answered after $query s. Longest commit of the parent: $b ms in the 15 s before ($bn commits), $w ms during the fork ($wn commits). $(waiting "$M") segments wait for the archive"
    check "archiving is off in the fork" true "$(jq .archiving_off "$TMP/fork.out")"
    took+=("$done_") first+=("$query") wait_+=("$w") base+=("$b")
    remove_machines "$F"
    for x in $(port_of "$(jq -r .fork "$TMP/fork.out")" | jq -r .id); do vx port release "$x" >/dev/null; done
  done
  summary "$kind load, akuda fork" s "${took[@]}"
  summary "$kind load, from the command to the fork's first answer" s "${first[@]}"
  summary "$kind load, longest commit of the parent during the fork" ms "${wait_[@]}"
  summary "$kind load, longest commit in the 15 s before" ms "${base[@]}"
done
kill $load; wait $load 2>/dev/null || true
finish
