#!/usr/bin/env bash
# The demo of the zero-loss mode, for a recording of under 3 minutes without speaking.
#
#   demo/takeover.sh prepare FIRST SECOND   makes the database on FIRST and its standby on SECOND
#   demo/takeover.sh run                    the demo. It CUTS THE POWER of the server FIRST
#   demo/takeover.sh clean                  removes the database from both servers and the bucket
#
# The power cut is a reset by the kernel, as in test/zero-loss/cuts.sh: nothing is shut down,
# written or announced. FIRST starts again after it, and holds the old database.
#
# It runs on a third computer, as the tests in test/zero-loss do, and needs both servers
# ready, see test/zero-loss/server.sh. Every command is real and so is its output: only
# long lines are cut and passwords hidden.
. "$(dirname "$0")/../test/zero-loss/lib.sh"
STATE=$HOME/akuda-demo/takeover SHOP=demo-shop ZONE=europe-west1-b PSQL=${PSQL:-psql} PGBENCH=${PGBENCH:-pgbench}
umask 077; mkdir -p "$STATE"
fail() { echo "$*"; exit 1; }
if [[ ${1:-} == prepare ]]; then
  A=$2 B=$3; [[ $A == akuda-[23] && $B == akuda-[23] && $A != "$B" ]] || fail "only akuda-2 and akuda-3 are test servers"
  rm -rf "$STATE"/*; setup "$A" "$B" $SHOP || exit 1
  cp "$T/$SHOP.crt" "$STATE/"
  "$PSQL" "$OLD" -XAtqc "create table customers as select n as id, 'customer ' || n as name from generate_series(1, 1000) n" -c "create table one (n bigserial, at timestamptz)" || exit 1
  on "$B" "bin/akuda takeover $SHOP --auto off" >/dev/null 2>&1
  ssh -T "$A" 'cat >~/akuda/bin/put && chmod 755 ~/akuda/bin/put' <demo/put.sh || exit 1
  declare -p A B DB M PW PORT LIN STARTED | sed "s/^declare -- //" >"$STATE/ids"
  printf '%s\n' "${LINE//$T/$STATE}" >"$STATE/line"; printf '%s\n' "${OLD//$T/$STATE}" >"$STATE/old"
  echo "Waiting until the standby sleeps, as it does nearly all the time."
  within 600 on "$B" "vx machine list --json | jq -e '.machines[] | select(.name == \"$SHOP-standby\") | tostring | test(\"hibernated\")'" || fail "the standby does not sleep"
  sleep 60 # while it falls asleep, commits are slower: its memory goes to the receiver's disk
  touch "$STATE/ready"; echo "Ready: demo/takeover.sh run cuts the power of the server $A, for real."; exit 0
fi
if [[ ${1:-} == clean ]]; then
  . "$STATE/ids"; clear_server "$A" $SHOP $SHOP-test; clear_server "$B" $SHOP $(on "$B" "vx machine list --json" | jq -r --arg n "$SHOP" '.machines[].name | select(test("^" + $n + "-[0-9-]+$"))'); clear_bucket "$DB"
  [[ -z ${FORK:-} ]] || operator DELETE "/akuda/v1/machines/$FORK.json" >/dev/null # the fork's own record
  sleep 20; sweep # an upload can still be on its way
  left=$({ sort -u "$T/lineages" | while read -r l; do keys "akuda/v1/lineages/$l/"; done; [[ -z ${FORK:-} ]] || keys "akuda/v1/machines/$FORK.json"; } | wc -l)
  echo "left in the bucket: $left"; rm -rf "$T"; [[ $left == 0 ]]; exit
fi
[[ ${1:-} == run && -e $STATE/ready ]] || fail "Run demo/takeover.sh prepare first."
GATEWAY_LOG=$(sed -n "s/^GATEWAY_LOG=//p" test/failure/lib.sh | head -1)
. "$STATE/ids"; rm "$STATE/ready"; LINE=$(cat "$STATE/line") OLD=$(cat "$STATE/old") LOG=$STATE/rows.log; : >"$LOG"
trap 'stop_writer 2>/dev/null; printf "\e[?25h\e[0m"; rm -rf "$T"' EXIT
Bo=$'\e[1m' G=$'\e[1;32m' R=$'\e[1;31m' Y=$'\e[1;33m' C=$'\e[1;36m' N=$'\e[0m'
printf '\e[?25l'
scene() { clear; printf '\n \e[1;97;44m  %s  \e[0m %s%s%s\n' "$1" "$Bo" "$2" "$N"; [[ -z "${3:-}" ]] || printf '       %s%s%s\n' "$C" "$3" "$N"; }
note() { printf '\n  %s%s%s\n' "$Y" "$*" "$N"; }
tidy() { sed -uE 's#(postgres://[^:/ ]*:)[^@]*@#\1****@#; s/^/  /' | while IFS= read -r l; do printf '%s\n' "${l:0:90}"; done; }
type_() { local i; printf '\n%s%s $%s ' "$G" "$1" "$N"; for ((i = 0; i < ${#2}; i++)); do printf '%s%s%s' "$Bo" "${2:i:1}" "$N"; sleep 0.012; done; echo; }
show() { type_ "$1" "$2"; on "$1" "$2" 2>&1 | tidy; return "${PIPESTATUS[0]}"; }
sql() { type_ client "psql \"\$URL\" -c '$2'"; "$PSQL" "$1" -XAtc "$2" 2>&1 | tidy; }
comma() { rows "$LOG" | sed -E ':a; s/^([0-9]+)([0-9]{3})/\1,\2/; ta'; }
count() { local end=$((SECONDS + $1)); while ((SECONDS < end)); do printf '\r  rows confirmed: %s%s%s   ' "$G" "$(comma)" "$N"; sleep 0.1; done; echo; }
# commits URL: how long one client waits for one small commit, for 3 seconds.
echo 'insert into one values (default, now());' >"$T/one.sql"
commits() { $PGBENCH -n -c 1 -T 3 -f "$T/one.sql" -l --log-prefix="$T/c$2" "$1" >"$T/c$2.out" 2>&1 || { tail -2 "$T/c$2.out" | tidy; return; }
  cat "$T/c$2".[0-9]* | awk '{print $3 / 1000}' | sort -n | awk -v c="$C" -v n="$N" '{v[NR] = $1} END {printf "  one commit takes %s%.1f ms%s (median), 99%% take less than %s%.1f ms%s, %d commits\n", c, v[int((NR + 1) / 2)], n, c, v[int(NR * .99)], n, NR}'; }
# gap: the longest time between two confirmed rows.
gap() { python3 - "$LOG" <<'P'
import sys, re, datetime
at = [datetime.datetime.fromisoformat(re.search(r'\d{4}-\d\d-\d\dT[\d:.]+', l).group()[:26]).timestamp() for l in open(sys.argv[1])]
print(f"{max(b - a for a, b in zip(at, at[1:])):.1f}")
P
}

scene 1 "A server dies. No confirmed write may be lost." "A shop's Postgres runs on $A. The second server, $B, confirms each write."
show "$A" "bin/akuda status $SHOP"
note "What the second confirmation costs, one client, one row in each commit:"
commits "$OLD" on
sleep 5

scene 2 "Fork the live database. The fork must not touch its backups." "It is a full copy, but virtax gives it a machine ID of its own."
show "$A" "bin/akuda fork $SHOP --name $SHOP-test --from $ME/32"
F=$(on "$A" "vx machine list --json" | jq -r --arg n "$SHOP-test" '.machines[] | select(.name == $n) | .id')
echo "FORK=$F" >>"$STATE/ids"
note "The fork ($F) tries to write into the original's backups:"
show "$A" "bin/put $F $LIN"
note "Akuda's gateway asks virtax who is calling, and logs why it refused:"
on "$A" "sudo tail -n 400 $GATEWAY_LOG" | grep "\"$F\"" | jq -r 'select(.action == "put_object" and .status == 403) | "\(.decision) \(.status), \(.reason)"' | tail -1 | tidy
sleep 5

scene 3 "Let the second server take over by itself." "This is off unless you switch it on."
show "$B" "bin/akuda takeover $SHOP --auto on"
note "A client writes. A row counts only once the database has confirmed it."
start_writer "$LOG"; count 6
note "Now cut the first server's power. Nobody types anything after this."
printf '\n%s%s $%s %ssudo sh -c "echo b >/proc/sysrq-trigger"%s\n\n' "$G" "$A" "$N" "$R" "$N"
last=$(rows "$LOG") still=$(now) stopped= end=$((SECONDS + 60)) cut=$(now)
timeout 3 ssh -n -o BatchMode=yes "$A" "sudo sh -c 'echo b >/proc/sysrq-trigger'" >/dev/null 2>&1 &
while ((SECONDS < end)); do
  n=$(rows "$LOG")
  if [[ $n != "$last" ]]; then
    [[ -z $stopped ]] || break
    last=$n still=$(now); printf '\r  rows confirmed: %s%s%s                                   ' "$G" "$(comma)" "$N"
  elif s=$(since "$still"); awk -v s="$s" 'BEGIN {exit !(s > 1.5)}'; then
    stopped=1; printf '\r  rows confirmed: %s%s%s   no answer for %s%s s%s   ' "$R" "$(comma)" "$N" "$R" "$s" "$N"
  fi
  sleep 0.1
done
echo; note "$B has taken over by itself:"
watcher "$B" $SHOP | grep -E 'has not answered|confirms nothing|s: checked' | tidy
count 4; stop_writer

scene 4 "Is every confirmed row there?" "Each one is looked up in the database on $B."
DATABASE_URL=$LINE $WRITER verify --log "$LOG" >"$T/verify" 2>&1; printf '\n'
printf '  Confirmed: %s. Found: %s.\n\n' "$(sed -n 's/^newest confirmed.*, //p' "$T/verify")" "$(sed -n 's/^newest restored.*, //p' "$T/verify")"
python3 demo/big.py '1;32' "$(value "$T/verify" "rows lost")" "rows lost" '1;32' "$(value "$T/verify" holes)" "holes" '1;33' "$(gap)" "seconds without writes"
sleep 7

scene 5 "Now somebody drops a table." "A second server does not help here: it would drop it too. The backups do."
at=$("$PSQL" "$LINE" -XAtqc "select to_char(clock_timestamp() at time zone 'utc', 'YYYY-MM-DD\"T\"HH24:MI:SS.MS\"Z\"')")
sql "$LINE" "select count(*) from customers"
sleep 1; sql "$LINE" "drop table customers"
sql "$LINE" "select count(*) from customers"
note "A moment can be restored once it is in the bucket, about 10 s later."
within 40 on "$B" "bin/akuda restore $SHOP --at $at --kit ~/$SHOP.kit.json --dry-run"
sleep 3
scene 5 "Back to just before the drop." "The new database is checked before anybody can connect."
show "$B" "bin/akuda restore $SHOP --at $at --replace --from $ME/32 --kit ~/$SHOP.kit.json"
sql "$LINE" "select count(*) from customers"
sleep 5

scene 6 "Lose the server. Keep every confirmed write."
note "One commit on $B now, without a second server to wait for:"
commits "$LINE" off
note "Tested with 58 real power cuts: 0 of 49,824 confirmed writes lost, 0 holes."
note "Limits, all in the README:"
cat <<X
  - Writes are slower, and stop while the second server is away.
  - Lose both servers at once, and the last seconds are lost.
  - After a takeover the mode is off until there is a second server again.
  - It takes over by itself only when nothing answers for the first server any more.
X
printf '\n  %sgithub.com/linoxbt/Akuda%s\n' "$C$Bo" "$N"
sleep 7
