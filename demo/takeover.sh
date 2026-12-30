#!/usr/bin/env bash
# The demo of the zero-loss mode, for a recording of under 3 minutes without speaking.
#
#   demo/takeover.sh prepare FIRST SECOND   makes the database on FIRST and its standby on SECOND
#   demo/takeover.sh run                    the demo. It DELETES the server FIRST and its disk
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
  declare -p A B DB M PW PORT | sed "s/^declare -- //" >"$STATE/ids"
  printf '%s\n' "${LINE//$T/$STATE}" >"$STATE/line"; printf '%s\n' "${OLD//$T/$STATE}" >"$STATE/old"
  touch "$STATE/ready"; echo "Ready: demo/takeover.sh run deletes the server $A and its disk, for real."; exit 0
fi
[[ ${1:-} == run && -e $STATE/ready ]] || fail "Run demo/takeover.sh prepare first."
. "$STATE/ids"; rm "$STATE/ready"; LINE=$(cat "$STATE/line") OLD=$(cat "$STATE/old") LOG=$STATE/rows.log; : >"$LOG"
trap 'stop_writer 2>/dev/null; printf "\e[?25h\e[0m"; rm -rf "$T"' EXIT
Bo=$'\e[1m' G=$'\e[1;32m' R=$'\e[1;31m' Y=$'\e[1;33m' C=$'\e[1;36m' N=$'\e[0m'
printf '\e[?25l'
scene() { clear; printf '\n \e[1;97;44m  %s  \e[0m %s%s%s\n' "$1" "$Bo" "$2" "$N"; [[ -z "${3:-}" ]] || printf '       %s%s%s\n' "$C" "$3" "$N"; }
note() { printf '\n  %s%s%s\n' "$Y" "$*" "$N"; }
tidy() { sed -uE 's#(postgres://[^:/ ]*:)[^@]*@#\1****@#; s/^/  /' | while IFS= read -r l; do printf '%s\n' "${l:0:79}"; done; }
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

scene 2 "Let the second server take over by itself." "This is off unless you switch it on."
show "$B" "bin/akuda takeover $SHOP --auto on"
note "A client writes. A row counts only once the database has confirmed it."
start_writer "$LOG"; count 7

scene 3 "Now delete the first server and its disk. For real." "Nobody types anything after this."
printf '\n%scloud $%s %sgcloud compute instances delete %s --delete-disks=all%s\n\n' "$G" "$N" "$R" "$A" "$N"
gcloud compute instances delete "$A" --zone $ZONE --delete-disks=all --quiet >"$T/gone" 2>&1 & deletion=$!
last=$(rows "$LOG") still=$(now) stopped= end=$((SECONDS + 150))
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
count 5; stop_writer

scene 4 "Is every confirmed row there?" "Each one is looked up in the database on $B."
DATABASE_URL=$LINE $WRITER verify --log "$LOG" >"$T/verify" 2>&1; printf '\n'
printf '  Confirmed: %s. Found: %s.\n\n' "$(sed -n 's/^newest confirmed.*, //p' "$T/verify")" "$(sed -n 's/^newest restored.*, //p' "$T/verify")"
python3 demo/big.py '1;32' "$(value "$T/verify" "rows lost")" "rows lost" '1;32' "$(value "$T/verify" holes)" "holes" '1;33' "$(gap)" "seconds without writes"
wait $deletion
printf '\n  Servers named %s in Google Cloud: %s. Disks: %s.\n' "$A" "$(gcloud compute instances list --filter="name=$A" --format='value(name)' 2>/dev/null | wc -l)" "$(gcloud compute disks list --filter="name=$A" --format='value(name)' 2>/dev/null | wc -l)"
sleep 6

scene 5 "Now somebody drops a table." "A second server does not help here: it would drop it too. The backups do."
at=$("$PSQL" "$LINE" -XAtqc "select to_char(clock_timestamp() at time zone 'utc', 'YYYY-MM-DD\"T\"HH24:MI:SS.MS\"Z\"')")
sql "$LINE" "select count(*) from customers"
sleep 1; sql "$LINE" "drop table customers"
sql "$LINE" "select count(*) from customers"
note "A moment can be restored once it is in the bucket, about 10 s later."
within 40 on "$B" "bin/akuda restore $SHOP --at $at --kit ~/$SHOP.kit.json --dry-run"
note "Back to $at, just before the drop:"
show "$B" "bin/akuda restore $SHOP --at $at --replace --from $ME/32 --kit ~/$SHOP.kit.json"
sql "$LINE" "select count(*) from customers"
sleep 5

scene 6 "Lose the server. Keep every confirmed write."
note "One commit now, without a second server to wait for:"
commits "$LINE" off
note "Limits, all in the README:"
cat <<X
  - Writes are slower, and stop while the second server is away.
  - Lose both servers at once, and the last seconds are lost.
  - After a takeover it is off until there is a second server again.
X
printf '\n  %sgithub.com/linoxbt/Akuda%s\n' "$C$Bo" "$N"
sleep 7
