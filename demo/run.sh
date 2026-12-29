#!/usr/bin/env bash
# The demo, for a screen recording of under 2:45 without speaking. Runs on akuda-1
# after prepare.sh. Every command is real and so is its output: only long lines are
# cut and passwords hidden. It DELETES the server akuda-3 and its disk.
. "$(dirname "$0")/lib.sh"
[[ -e "$STATE/ready" ]] || { echo "Run demo/prepare.sh first."; exit 1; }
. "$STATE/ids"
[[ "$(gc instances describe $LOST --zone $ZONE --format='value(id)')" == "$(cat "$STATE/instance")" ]] || { echo "$LOST is not the server that prepare.sh set up."; exit 1; }
rm "$STATE/ready" # one run for each preparation
B=$'\e[1m' G=$'\e[1;32m' R=$'\e[1;31m' Y=$'\e[1;33m' C=$'\e[1;36m' N=$'\e[0m'
writer=; trap 'printf "\e[?25h\e[0m"; [[ -z "$writer" ]] || kill $writer 2>/dev/null || true' EXIT
printf '\e[?25l'

# scene NUMBER CAPTION [SECOND LINE]
scene() { clear; printf '\n \e[1;97;44m  %s  \e[0m %s%s%s\n' "$1" "$B" "$2" "$N"; [[ -z "${3:-}" ]] || printf '       %s%s%s\n' "$C" "$3" "$N"; }
note() { printf '\n  %s%s%s\n' "$Y" "$*" "$N"; }
tidy() { sed -uE 's#(postgres://[^:/ ]*:)[^@]*@#\1****@#; s/^/  /' | while IFS= read -r l; do printf '%s\n' "${l:0:79}"; done; }
# show SERVER COMMAND: types it, runs it there and prints what it prints.
show() {
  local i code=0; printf '\n%s%s $%s ' "$G" "$1" "$N"
  for ((i = 0; i < ${#2}; i++)); do printf '%s%s%s' "$B" "${2:i:1}" "$N"; sleep 0.012; done; echo
  if [[ $1 == akuda-3 ]]; then akuda3 "$2" 2>&1 | tidy || code=$?; else (eval "$2") 2>&1 | tidy || code=$?; fi
  return $code
}
# psql3 MACHINE STATEMENT
psql3() { show akuda-3 "vx machine exec $1 -- psql -h /var/run/postgresql -U postgres -d app -Atc '$2'" || true; }
confirmed() { rows | sed -E ':a; s/^([0-9]+)([0-9]{3})/\1,\2/; ta'; }
# count SECONDS: the writer's rows, live. A row counts once the server confirmed it.
count() { local end=$((SECONDS + $1)); while ((SECONDS < end)); do printf '\r  rows confirmed by the database: %s%s%s   ' "$G" "$(confirmed)" "$N"; sleep 0.1; done; }

scene 1 "A server dies. Its disk dies with it. Where is your database?" "A shop's Postgres runs on akuda-3. A client on akuda-1 writes to it."
touch "$LOG"
printf '\n%sakuda-1 $%s %sbin/writer write --log rows.log --every 5ms%s\n\n' "$G" "$N" "$B" "$N"
DATABASE_URL=$(cat "$STATE/url") bin/writer write --log "$LOG" --every 5ms >"$TMP/writer.out" 2>&1 & writer=$!
count 8

scene 2 "Akuda copies every change to a bucket, away from the server." "The seconds at risk are what a crash right now would lose."
show akuda-3 "bin/akuda status $SHOP"
sleep 6

scene 3 "Fork the live database, and break the fork."
show akuda-3 "bin/akuda fork $SHOP --name $SHOP-test --from $HERE/32"
F=$(akuda3 "vx machine list --json" | jq -r --arg n "$SHOP-test" '.machines[] | select(.name == $n) | .id'); OWNERS+=("$F")
sed -i "s/OWNERS=(\(.*\)) M=/OWNERS=(\1 $F) M=/" "$STATE/ids"
note "In the fork: drop a table."
psql3 "$F" "drop table customers"
note "In the original: still there."
psql3 "$M" "select count(*) from customers"
sleep 6

scene 4 "The fork cannot touch the original's backups." "It is a full copy, but virtax gives it a machine ID of its own."
printf '\n  original  %s%s%s\n  fork      %s%s%s\n' "$G" "$M" "$N" "$R" "$F" "$N"
show akuda-3 "bin/put $F $LIN"
note "Akuda's gateway asks virtax who is calling, and logs why it refused:"
akuda3 "sudo tail -n 400 $GATEWAY_LOG" | grep "\"$F\"" | jq -r 'select(.action == "put_object" and .status == 403) | "machine   \(.machine)\nanswer    \(.decision) \(.status), \(.reason)\n          \(.lineage)"' | tail -3 | tidy
sleep 8

scene 5 "Now delete the server and its disk. For real."
printf '\n%sakuda-1 $%s %sgcloud compute instances delete %s --delete-disks=all%s\n\n' "$G" "$N" "$R" "$LOST" "$N"
gc instances delete $LOST --zone $ZONE --delete-disks=all >"$TMP/delete.out" 2>&1 & deletion=$!
last=0 since=$SECONDS
while ((SECONDS - since < 4)); do
  now=$(rows); [[ $now == "$last" ]] || { last=$now since=$SECONDS; }
  printf '\r  rows confirmed by the database: %s%s%s   ' "$G" "$(confirmed)" "$N"; sleep 0.1
done
printf '\r  rows confirmed by the database: %s%s, and no more%s\n' "$R" "$(confirmed)" "$N"
note "The server is gone. Left: the bucket and the recovery kit."
sleep 2

scene 6 "Bring it back on another server: akuda-1." "virtax and Akuda were already installed here. The database was not."
kill $writer; wait $writer || true; writer=
restored=0
show akuda-1 "bin/akuda restore $SHOP --latest --from $HERE/32 --kit ~/akuda-demo/$SHOP.recovery.json" || restored=$?
sleep 2

scene 7 "What did the crash cost?" "Every confirmed row is looked up in the restored database."
printf '\n'
R2=$(mine machine machines | head -1)
DATABASE_URL="$(sed -E 's#(//[^@]*@).*#\1#' "$STATE/url")$(vx machine get "$R2" --json | jq -r '.shape.devices[] | select(.kind == "net").address'):5432/app?sslmode=require" \
  bin/writer verify --log "$LOG" >"$TMP/result" 2>&1 || true
[[ $restored == 0 && -n "$(value holes)" ]] || { cat "$TMP/result"; exit 1; }
printf '  Confirmed: %s. Restored: %s.\n\n' "$(value 'newest confirmed' | sed 's/.*, //')" "$(value 'newest restored' | sed 's/.*, //')"
python3 demo/big.py '1;33' "$(value 'rows lost')" "rows lost" '1;33' "$(value 'seconds lost')" "seconds lost" '1;32' "$(value holes)" "holes"
note "Only the last moments are missing, with no gap before them."
wait $deletion || { cat "$TMP/delete.out"; exit 1; }
printf '  Servers named %s in Google Cloud: %s. Disks: %s.\n' "$LOST" "$(gc instances list --filter="name=$LOST" --format='value(name)' | wc -l)" "$(gc disks list --filter="name=$LOST" --format='value(name)' | wc -l)"
sleep 8

scene 8 "Lose the server. Keep the database."
printf '\n'
python3 demo/big.py '1;32' "10/10" "failure tests passed, on real virtax and Cloudflare R2"
note "Limits, all in the README:"
cat <<T
  - The last seconds of writes can be lost, and more during a bulk load.
  - It recovers a database. It is not high availability.
  - Only a lock on the bucket saves the backups from a stolen bucket key.
T
printf '\n  %sgithub.com/linoxbt/Akuda%s\n' "$C$B" "$N"
sleep 9
