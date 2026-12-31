#!/usr/bin/env bash
# What a client notices while the standby falls asleep. virtax then writes the standby's
# memory to the disk of the second server, on which the receiver confirms each commit.
#
# usage: PSQL=... PGBENCH=... asleep.sh FIRST SECOND [ROUNDS]
. "$(dirname "$0")/lib.sh"
A=$1 B=$2 ROUNDS=${3:-3}; PSQL=${PSQL:-psql} PGBENCH=${PGBENCH:-pgbench}
trap 'for r in $(seq $ROUNDS); do clear_server "$B" zl-asleep-$r; clear_server "$A" zl-asleep-$r; done; for d in ${DBS:-}; do clear_bucket $d; done; sweep; rm -rf "$T"' EXIT
echo 'insert into one values (default, now());' >"$T/one.sql"
sleeps() { on "$B" "vx machine list --json" | jq -e --arg n "$1-standby" '.machines[] | select(.name == $n) | .phase == "hibernated"' >/dev/null; }
part() { # NAME: one client, one row in each commit, for 5 s
  rm -f "$T"/l.*; "$PGBENCH" -n -c 1 -T 5 -f "$T/one.sql" -l --log-prefix="$T/l" "$OLD" >"$T/out" 2>&1 || { tail -2 "$T/out"; failed=1; return; }
  cat "$T"/l.* | awk '{print $3 / 1000}' | sort -n | awk -v n="$1" '{v[NR] = $1} END {printf "      %-34s %5d commits, median %.1f ms, 99%% under %.1f ms, longest %.0f ms\n", n, NR, v[int((NR + 1) / 2)], v[int(NR * .99)], v[NR]}'
}
for r in $(seq $ROUNDS); do
  n=zl-asleep-$r; setup "$A" "$B" $n || break; DBS="${DBS:-} $DB"
  "$PSQL" "$OLD" -XAtqc "create table one (n bigserial, at timestamptz)" || { failed=1; break; }
  echo "round $r, from $(date -u +%T): the standby is new, has caught up and falls asleep"
  for i in 1 2 3 4; do part "$(((i - 1) * 5)) to $((i * 5)) s after that"; done
  within 120 sleeps $n; check "the standby sleeps now" yes "$(sleeps $n && echo yes || echo no)"
  sleep 30; part "30 s later, asleep"
done
((failed == 0)) && echo "ASLEEP DONE" || echo "ASLEEP FAILED"
exit $failed
