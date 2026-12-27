#!/usr/bin/env bash
# T2: does WhoIs give a fork another id than its parent?
set -euo pipefail
. ~/virtax-one/env.sh
SVC=http://10.64.255.200:9000
id() { jq -r .id; }
say() { echo; echo "--- $*"; }
who() { vx machine exec "$1" -- wget -qO- "$SVC/who?tag=$2"; }

NET=$(vx network create --name t2-parent --json | id)
NET2=$(vx network create --name t2-fork --json | id)
BOOT=$(vx disk copy "$(cat ~/virtax-one/disk-busybox)" --name t2-boot --json | id); vx disk wait "$BOOT"

# NONCE lives only in the shell's memory, so a line that carries it comes from
# the process that was started in the parent.
P=$(vx machine create "$BOOT" --name t2-parent --net "eth0=$NET" --egress eth0=none --wait --json -- \
  sh -c 'NONCE=$(head -c 6 /dev/urandom | od -An -tx1 | tr -d " \n"); while :; do echo "loop nonce=$NONCE $(wget -T 3 -qO- "http://10.64.255.200:9000/who?tag=loop-$NONCE" 2>&1)"; sleep 1; done' | id)
echo "parent $P"
say "parent asks"; who "$P" parent-before
sleep 3
say "fork: capture, copy the disk, start on a separate network"
T0=$(date +%s%N)
POINT=$(vx machine capture "$P" --name t2-point --json | id); vx point wait "$POINT"
COPY=$(vx disk copy "$(vx point get "$POINT" --json | jq -r '.disks[]|select(.name=="boot").disk')" --name t2-fork-boot --json | id); vx disk wait "$COPY"
F=$(vx machine create "$COPY" --point "$POINT" --name t2-fork --net "eth0=$NET2" --egress eth0=none --wait --json | id)
echo "fork $F, $(( ($(date +%s%N)-T0)/1000000 )) ms from capture to running"
sleep 4
say "fork asks";   who "$F" fork
say "parent asks"; who "$P" parent-after
say "the loop that the parent started, last 3 lines in the parent"; vx machine logs "$P" | tail -3
say "the same loop, last 3 lines in the fork";                      vx machine logs "$F" | tail -3
say "machines as the control API lists them"
vx machine get "$P" | grep -E 'ID|Name|eth0'; vx machine get "$F" | grep -E 'ID|Name|eth0'
printf 'P=%s\nF=%s\nPOINT=%s\nNET=%s\nNET2=%s\n' "$P" "$F" "$POINT" "$NET" "$NET2" > ~/akuda/spike/out/t2.env

PID=$(who "$P" verdict | jq -r .id); FID=$(who "$F" verdict | jq -r .id)
LOOP=$(vx machine logs "$F" | tail -1 | grep -o '"id":"[^"]*"' | cut -d'"' -f4)
say "verdict"
echo "parent $PID | fork, new process $FID | fork, process from the parent's memory $LOOP"
if [[ $PID == "$P" && $FID == "$F" && $LOOP == "$F" && $PID != "$FID" ]]; then echo "T2 PASS"; else echo "T2 FAIL"; exit 1; fi
