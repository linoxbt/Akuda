#!/usr/bin/env bash
# T3: a machine with egress "none" reaches the host service, and R2 through it,
# but not the internet or the server.
set -euo pipefail
. "$(dirname "$0")/lib.sh"; r2
LIN=$(lineage); M=none
trap 'remove_objects akuda/v1/lineages/$LIN/ akuda/v1/machines/$M.json' EXIT
NET=$(vx network create --name t3 --json | id)
machine() { local n=$1 b; shift; b=$(vx disk copy "$(cat ~/virtax-one/disk-busybox)" --name "$n-boot" --json | id); vx disk wait "$b" >/dev/null 2>&1; vx machine create "$b" --name "$n" --net eth0="$NET" "$@" --wait --json -- sleep 600 2>/dev/null | id; }
M=$(machine t3-closed --egress eth0=none); C=$(machine t3-open)
vx machine get "$M" | grep -E ' ID|eth0'; vx machine get "$C" | grep -E ' ID|eth0'
x() { vx machine exec "$1" -- sh -c "$2" 2>&1; }
internet='wget -T 5 -qO- http://1.1.1.1/cdn-cgi/trace >/dev/null && echo reached || echo "not reached"'
echo "--- the internet"
echo "      from the machine with egress none: $(x "$M" "$internet" | tr '\n' ' ')"
check "control: a machine without egress none" reached "$(x "$C" "$internet" | tail -1)"
check "the machine with egress none" "not reached" "$(x "$M" "$internet" | tail -1)"
check "the server's SSH port" "not reached" "$(x "$M" 'nc -w 5 10.132.0.2 22 </dev/null | grep -q SSH && echo reached || echo "not reached"' | tail -1)"
echo "--- the host service, and R2 through it"
WHO=$(x "$M" "wget -T 5 -qO- $GW/whoami"); echo "      $WHO"
check "the gateway knows the machine" "$M" "$(jq -r .machine <<<"$WHO")"
put "/akuda/v1/lineages/$LIN/meta.json" "{\"id\":\"$LIN\",\"owner_machine\":\"$M\"}"
put "/akuda/v1/machines/$M.json" "{\"machine\":\"$M\",\"own\":\"$LIN\",\"read\":[],\"read_until\":null}"
WORD=$(head -c 8 /dev/urandom | od -An -tx1 | tr -d ' \n')
put "/akuda/v1/lineages/$LIN/walg/t3-probe" "$WORD"
check "an object that the operator put into R2, read by the machine" "$WORD" "$(x "$M" "wget -T 10 -qO- $GW/$R2_BUCKET/akuda/v1/lineages/$LIN/walg/t3-probe")"
verdict T3
