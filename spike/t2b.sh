#!/usr/bin/env bash
# T2b: can a fork be taken for its parent by using the parent's address? Needs
# the machines of t2.sh. Requests are found in the gateway's log by source port.
set -euo pipefail
. "$(dirname "$0")/lib.sh"; . ./.t2.env
addr() { vx machine get "$1" --json | jq -r '.shape.devices[] | select(.kind == "net").address'; }
PA=$(addr $P); FA=$(addr $F); echo "parent $P at $PA, fork $F at $FA"
SEEN=$(sudo cat $GWLOG | wc -l)
log() { sudo tail -n +$((SEEN + 1)) $GWLOG | grep "\"remote\":\"[0-9.]*:$1\"" || true; }
# stdin stays open, because a caller that hangs up cancels the lookup.
ask() { echo "(printf 'GET /whoami HTTP/1.0\r\n\r\n'; sleep 3) | timeout 6 nc -s $1 -p $2 10.64.255.200 9000 | tail -1"; }
echo "--- control: the fork asks with nc from its own address"
C=$(vx machine exec $F -- sh -c "$(ask $FA 20001)"); echo "$C"
check "the answer names the fork" $F "$(jq -r .machine <<<"$C")"
echo "--- the fork takes the parent's address inside itself and asks from it"
S=$(vx machine exec $F -- sh -c "ip addr add $PA/32 dev eth0; ip -4 addr show eth0 | grep inet; $(ask $PA 20002)" 2>&1 || true); echo "$S"
vx machine exec $F -- ip addr del $PA/32 dev eth0
check "answers it got" 0 "$(grep -c '"machine"' <<<"$S" || true)"
echo "--- what the gateway saw"
log 20001; log 20002
check "control requests in the gateway's log" 1 "$(log 20001 | wc -l)"
check "requests from the parent's address in the gateway's log" 0 "$(log 20002 | wc -l)"
echo "--- ask virtax for a machine on another network with the parent's address"
B=$(vx disk copy "$(cat ~/virtax-one/disk-busybox)" --name t2b-boot --json | id); vx disk wait $B >/dev/null 2>&1
code=0; A=$(vx machine create $B --name t2b-same-address --net "eth0=$NET2:$PA" --egress eth0=none --wait --json -- sleep 600 2>&1) || code=$?
echo "$A"; echo "exit code $code"
check "refused because of the address" yes "$([[ $code != 0 && $A == *"has the address"* ]] && echo yes || echo no)"
check "the parent still gets its own ID" $P "$(vx machine exec $P -- wget -qO- $GW/whoami | jq -r .machine)"
echo "--- every distinct answer in the fork's log, with counts. The first lines are the parent's, copied with its memory"
vx machine logs $F 2>/dev/null | grep -o '{.*}\|wget:.*' | uniq -c
check "the fork's own answers that name the parent, after its first" 0 "$(vx machine logs $F 2>/dev/null | grep -o '"machine":"[^"]*"' | awk -v f="\"machine\":\"$F\"" '$0 == f {seen = 1} seen && $0 != f {n++} END {print n + 0}')"
verdict T2b
