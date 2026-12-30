#!/usr/bin/env bash
# What each hibernation and wake costs the storage pool. Runs on the server itself.
#
# usage: pool.sh CYCLES [ROWS]   ROWS is what the database gets between two of them
set -uo pipefail
. ~/akuda-env.sh; cd ~/akuda; N=zl-pool CYCLES=$1 ROWS=${2:-100}
worker() { vx node get worker-0 --json; }
free_mib() { vx node get worker-0 | sed -n 's/^ *Pool free: //p'; }
line() { echo "      $1  $(vx node get worker-0 | awk -F': ' '/Pool free|Memory in use|Disk used|Not in the pool/ {gsub(/^ +/, "", $1); printf "%s %s, ", $1, $2}')"; }
remove() { vx machine stop $M --force --wait >/dev/null 2>&1; for i in 1 2 3 4 5 6 7 8; do vx machine remove $M --disks all >/dev/null 2>&1 && break; sleep 1; done
  for n in $(vx network list --json | jq -r ".networks[]|select(.name==\"$N\").id"); do vx network remove $n >/dev/null; done; for n in $(vx secret store list --json | jq -r ".stores[]|select(.name==\"$N\").id"); do vx secret store remove $n >/dev/null; done; for n in $(vx port list --json | jq -r ".ports[]|select(.name==\"$N\").id"); do vx port release $n >/dev/null; done; rm -f ~/$N.*; }
line "empty server:         "
rm -f ~/$N.*; bin/akuda create $N --disk 5G --from 127.0.0.1/32 --kit ~/$N.kit.json --kit-saved --json 2>/dev/null >~/$N.create || exit 1
M=$(jq -r .machine ~/$N.create); trap remove EXIT
sql() { vx machine exec $M --user postgres -- psql -U postgres -XAtqc "$1"; }
sql "create table t (n bigserial, x text)"; sleep 5; line "database, never slept:"
echo "      cycles   hibernate ms (median, worst)   wake ms (median, worst)   first query ms   pool free"
h=() w=() q=() failed=0; ms() { awk '{print int($1 * 1000)}' /proc/uptime; } # not the clock, which can be set meanwhile
mid() { printf '%s\n' "$@" | sort -n | awk '{a[NR]=$1} END {print a[int((NR+1)/2)], a[NR]}'; }
STEP=$((CYCLES / 20)); ((STEP > 0)) || STEP=1
for ((i = 1; i <= CYCLES; i++)); do
  a=$(ms); vx machine hibernate $M --wait >/dev/null 2>~/$N.err || { echo "      cycle $i: hibernate failed: $(cat ~/$N.err)"; failed=$((failed + 1)); }
  b=$(ms); vx machine wake $M --wait >/dev/null 2>~/$N.err || { echo "      cycle $i: wake failed: $(cat ~/$N.err)"; failed=$((failed + 1)); }
  c=$(ms); sql "insert into t (x) select repeat('x', 100) from generate_series(1, $ROWS)" || failed=$((failed + 1)); d=$(ms)
  h+=($((b - a))) w+=($((c - b))) q+=($((d - c)))
  if ((i == 1 || i % STEP == 0)); then printf '      %6d   %-28s   %-23s   %-14s   %s\n' $i "$(mid "${h[@]}")" "$(mid "${w[@]}")" "$(mid "${q[@]}")" "$(free_mib)"; h=() w=() q=(); fi
done
echo "      failures: $failed"; line "after $CYCLES cycles:   "
sleep 60; line "one minute later:     "
vx machine stop $M --wait >/dev/null 2>&1; vx machine start $M --wait >/dev/null 2>&1; sleep 60; line "stopped and started, and one minute:"
echo "      now its parts go, one by one:"
trap - EXIT; vx machine stop $M --wait >/dev/null 2>&1; for i in 1 2 3 4 5 6 7 8; do vx machine remove $M >/dev/null 2>&1 && break; sleep 1; done; sleep 10; line "machine removed:      "
for part in boot data; do d=$(vx disk list --json | jq -r ".disks[]|select(.name==\"$N-$part\").id"); for i in 1 2 3 4 5 6 7 8; do vx disk remove $d >/dev/null 2>&1 && break; sleep 1; done; sleep 10; line "$part disk removed:    "; done
M=none; remove
[[ $failed == 0 ]] && echo "POOL MEASURED"; exit $((failed > 0))
