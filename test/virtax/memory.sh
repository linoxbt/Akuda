#!/usr/bin/env bash
# What a database may use of the server's memory: its own share and no more, a fork the
# same, and a database that does not fit is refused. Needs what test/failure/lib.sh needs.
. "$(dirname "$0")/../failure/lib.sh"
echo "      virtax $(vx version)"; node() { vx node get worker-0 --json; }
node | jq -r '"      the server has \(.memoryTotal / 1073741824 * 10 | round / 10) GiB, and promises machines at most \(.overcommit) times that"'
shop_up; F=$RUN-fork
bin/akuda fork "$NAME" --name "$F" --from "$ONLY_ME" --cert "$TMP/fork.crt" --json >"$TMP/fork.out" 2>"$TMP/fork.err" || { show "$TMP/fork.err"; exit 1; }
FM=$(jq -r .machine "$TMP/fork.out"); OWNERS+=("$FM")
for m in "$M" "$FM"; do
  echo "--- $([[ $m == "$M" ]] && echo the database || echo its fork), $m"
  check "memory and CPUs of the machine" "1073741824 1" "$(vx machine get "$m" --json | jq -r '"\(.shape.memory) \(.shape.cpus)"')"
  kb=$(in_machine "$m" -- awk '/MemTotal/ {print $2}' /proc/meminfo); echo "      the system in it sees $kb kB"
  check "no more than 1 GiB" yes "$([[ $kb -le 1048576 ]] && echo yes || echo no)"
  c=0; in_machine "$m" -- sh -c 'echo 1000 >/proc/self/oom_score_adj; head -c 2G /dev/zero | tail >/dev/null' >/dev/null 2>&1 || c=$?
  check "a program in it that takes 2 GB is killed, exit code" 137 $c
  check "Postgres in it still answers" 1 "$(on "$m" 'select 1')"
done
echo "--- a database that is larger than what is free"
free=$(node | jq '(.memoryTotal - .memoryInUse) / 1073741824 | floor'); before=$(machines); c=0
bin/akuda create "$RUN-big" --memory $((free + 1))G --from "$ONLY_ME" --kit "$TMP/big.json" --kit-saved >"$TMP/big" 2>&1 || c=$?
echo "      free: $free GiB, asked for: $((free + 1)) GiB"; tail -2 "$TMP/big" | show; check "exit code" 1 $c; check "it says that there is no room" yes "$(yes_no grep -q 'no worker has room' "$TMP/big")"
check "machines made" 0 $(($(machines) - before)); check "the database is still" PROTECTED "$(bin/akuda status "$NAME" --json | jq -r .state)"
finish
