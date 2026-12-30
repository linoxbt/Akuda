#!/usr/bin/env bash
# Hibernates and wakes one small machine many times. Its root disk is read-only, because each
# hibernation keeps at least 128 MiB of the pool for every disk that was written to. So the
# pool does not run full, and what is left is the count itself. Runs on the server itself.
#
# usage: wakes.sh CYCLES
set -uo pipefail
. ~/akuda-env.sh; N=zl-wakes CYCLES=$1
line() { echo "      $1  $(vx node get worker-0 | awk -F': ' '/Pool free|Memory in use|Disk used/ {gsub(/^ +/, "", $1); printf "%s %s, ", $1, $2}')"; }
ms() { awk '{print int($1 * 1000)}' /proc/uptime; }
mid() { printf '%s\n' "$@" | sort -n | awk '{a[NR]=$1} END {print a[int((NR+1)/2)], a[NR]}'; }
line "empty server:   "
D=$(vx disk from-image docker.io/library/busybox:1.37 --name $N --json 2>/dev/null | jq -r .id); vx disk wait $D >/dev/null 2>&1
W=$(vx network create --name $N --json | jq -r .id)
M=$(vx machine create $D --name $N --cpus 1 --memory 128M --net eth0=$W --egress eth0=none --wait --json --command sh -- -c 'n=0; while :; do n=$((n+1)); echo $n >/dev/shm/n; sleep 0.1; done' 2>/dev/null | jq -r .id)
trap 'vx machine stop $M --force --wait >/dev/null 2>&1; for i in 1 2 3 4 5 6 7 8; do vx machine remove $M --disks all >/dev/null 2>&1 && break; sleep 1; done; vx network remove $W >/dev/null' EXIT
count() { vx machine exec $M -- cat /dev/shm/n 2>/dev/null; }
sleep 2; vx machine exec $M -- sh -c "sync; mount -o remount,ro /" || exit 1
line "one machine:    "
echo "      cycles   hibernate ms (median, worst)   wake ms (median, worst)   first command ms   pool free"
h=() w=() q=() failed=0 last=0; STEP=$((CYCLES / 20))
for ((i = 1; i <= CYCLES; i++)); do
  a=$(ms); vx machine hibernate $M --wait >/tmp/$N.err 2>&1 || { echo "      cycle $i: hibernate failed: $(tail -2 /tmp/$N.err)"; failed=$((failed + 1)); }
  b=$(ms); vx machine wake $M --wait >/tmp/$N.err 2>&1 || { echo "      cycle $i: wake failed: $(tail -2 /tmp/$N.err)"; failed=$((failed + 1)); }
  c=$(ms); n=$(count); d=$(ms)
  # It must go on counting where it was. A machine that had booted again would begin at 1.
  [[ "$n" =~ ^[0-9]+$ ]] && ((n >= last)) || { echo "      cycle $i: it counted to $last before, and now to ${n:-nothing}"; failed=$((failed + 1)); }
  last=${n:-0}; h+=($((b - a))) w+=($((c - b))) q+=($((d - c)))
  ((failed < 20)) || { echo "      too many failures, stopping"; break; }
  if ((i == 1 || i % STEP == 0)); then printf '      %6d   %-28s   %-23s   %-16s   %s\n' $i "$(mid "${h[@]}")" "$(mid "${w[@]}")" "$(mid "${q[@]}")" "$(vx node get worker-0 | sed -n 's/^ *Pool free: //p')"; h=() w=() q=(); fi
done
line "after $((i - 1)) cycles:"
echo "      failures: $failed"; [[ $failed == 0 ]] && echo "WAKES MEASURED"; exit $((failed > 0))
