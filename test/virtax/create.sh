#!/usr/bin/env bash
# akuda create, the recovery kit and akuda status, on virtax with the real
# bucket: asks for the kit, crashes twice in the middle and goes on, and shows
# each state. Needs what test/failure/lib.sh needs.
. "$(dirname "$0")/../failure/lib.sh"

args="$NAME --disk 5G --from $ONLY_ME --kit $KIT"
# create NAME ARGS...: prints the exit code. The output goes to files.
create() { local n=$1 c=0; shift; echo "\$ akuda create ${*//$TMP\//}" >"$TMP/$n.err"; bin/akuda create "$@" >"$TMP/$n.out" 2>>"$TMP/$n.err" </dev/null || c=$?; echo $c; }
# answer NAME TEXT: create on a terminal, where the user types TEXT.
answer() { local c=0; script -qec "bin/akuda create $args" /dev/null <<<"$2" >"$TMP/$1.err" 2>&1 || c=$?; echo $c; }
# crash NAME COMMAND...: kill -9 to akuda create once the command succeeds.
crash() {
  local n=$1 pid; shift
  bin/akuda create $args --kit-saved >"$TMP/$n.out" 2>"$TMP/$n.err" </dev/null & pid=$!
  until "$@"; do kill -0 $pid 2>/dev/null || break; sleep 0.05; done
  kill -9 $pid && echo "      killed" || echo "      it had ended by then"
  wait $pid 2>/dev/null || true
}
disks() { [[ $(mine disk disks | wc -l) -ge 2 ]]; }
backing_up() { grep -q 'taking the first base backup' "$TMP/crash2.err"; }
line() { bin/akuda status "$NAME" | show; }

echo "--- the user must say that the kit is saved: $(vx version | cut -d, -f1), bucket on ${R2_ENDPOINT##*.r2.}"
check "without a terminal" 2 "$(create no $args)"; show "$TMP/no.err"
check "the kit was written" no "$(yes_no test -e "$KIT")"
check "on a terminal, the wrong answer" 4 "$(answer wrong nope)"; tr -d '\r' <"$TMP/wrong.err" | sed "s|$TMP/||" | show
check "made on the server" 0 "$(onserver | wc -l)"
check "status" 3 "$(c=0; status >/dev/null 2>"$TMP/none.err" || c=$?; echo $c)"; show "$TMP/none.err"
cp "$KIT" "$TMP/first.json"

echo "--- kill -9 to akuda create after it made two disks"
crash crash1 disks
check "disks left on the server" yes "$(yes_no disks)"
echo "--- again, and kill -9 while it takes the first base backup"
crash crash2 backing_up; sed "s|$TMP/||" "$TMP/crash2.err" | show
onserver | sort >"$TMP/half"
check "one of each and two disks on the server" 5 "$(wc -l <"$TMP/half")"
echo "--- again, to the end"
check "akuda create" 0 "$(create done $args --kit-saved --json)"; show "$TMP/done.err"
shop_is "$TMP/done.out"
check "it went on with the same machine, disks and network" 0 "$(onserver | sort | comm -3 "$TMP/half" - | wc -l)"
check "the kit is still the first one" yes "$(yes_no cmp "$KIT" "$TMP/first.json")"
check "the kit's fields and access rights" "id key name, 600" "$(jq -r 'keys | join(" ")' "$KIT"), $(stat -c %a "$KIT")"
check "the kit's ID is the database's" "$DB" "$(jq -r .id "$KIT")"
check "what is left of the journal, which held the password" 0 "$(find "$XDG_STATE_HOME" -name '*.json' | wc -l)"

echo "--- the result"
KEY=$(jq -r .key "$KIT")
check "the lineage's owner, and the machine's own lineage" "$M $LIN" "$(operator GET "/akuda/v1/lineages/$LIN/meta.json" | jq -r .owner_machine) $(operator GET "/akuda/v1/machines/$M.json" | jq -r .own)"

login() { vx machine exec "$M" -- bash -c "PGPASSWORD=$1 psql -h \$(hostname -i | cut -d' ' -f1) -U postgres -XAtc 'select 1'" 2>&1 | tail -1; }
check "the password works over the network" 1 "$(login "$PASSWORD")"
check "a wrong password" yes "$(login wrong | grep -q 'password authentication failed' && echo yes || echo no)"
check "the port leads to, and lets in" "$M $ONLY_ME" "$(port_to) $(port_of "$DB" | jq -r '.from | join(" ")')"
check "key or password in what virtax shows, in the bucket's records or in akuda's messages" 0 \
  "$({ vx machine get "$M" --json; vx machine logs "$M" 2>&1; for o in "databases/$DB" "machines/$M" "lineages/$LIN/meta"; do operator GET "/akuda/v1/$o.json"; done; cat "$TMP"/*.err; } | grep -cF -e "$KEY" -e "$PASSWORD" || true)"

echo "--- the name and the kit's file are taken"
check "create again" 4 "$(create again $NAME --disk 5G --kit "$TMP/other.json" --kit-saved)"; show "$TMP/again.err"
check "another database, the same kit file" 4 "$(create samekit "$RUN-other" --kit "$KIT" --kit-saved)"; sed "s|$TMP/||" "$TMP/samekit.err" | show
check "the kit is still the first one" yes "$(yes_no cmp "$KIT" "$TMP/first.json")"

echo "--- akuda status, while everything is archived"
settled() { [[ "$(status | jq -r .seconds_at_risk)" == 0 ]]; }
check "all archived" yes "$(yes_no within 30 settled)"; line
check "state" PROTECTED "$(status | jq -r .state)"

echo "--- the archiver is held, and a row is written"
vx machine exec "$M" -- pkill -STOP -f '^postgres: archiver'
sql "create table t (n int)" >/dev/null; wrote=$(date +%s%N)
sleep 5
risk=$(status | jq -r .seconds_at_risk); real=$((($(date +%s%N) - wrote) / 1000000))
echo "      akuda says $risk s, this test measured $real ms"
check "right to 1.5 s" yes "$(awk -v a="$risk" -v b=$real 'BEGIN {d = a - b / 1000; print (d < 1.5 && d > -1.5) ? "yes" : "no"}')"
check "state after 5 s" PROTECTED "$(status | jq -r .state)"
sleep $((63 - (($(date +%s%N) - wrote) / 1000000000)))
check "state after 63 s" LAGGING "$(status | jq -r .state)"; line
vx machine exec "$M" -- pkill -CONT -f '^postgres: archiver'
check "all archived once it goes on" yes "$(yes_no within 90 settled)"
check "state" PROTECTED "$(status | jq -r .state)"

echo "--- no complete backup"
sentinel=$(keys "akuda/v1/lineages/$LIN/walg/basebackups_005/" | grep sentinel)
operator GET "/$sentinel" >"$TMP/sentinel"; operator DELETE "/$sentinel"
check "state without the backup's last file" UNPROTECTED "$(status | jq -r .state)"; line
operator PUT "/$sentinel" --data-binary @"$TMP/sentinel" >/dev/null
check "state with it" PROTECTED "$(status | jq -r .state)"

echo "--- restore moves the port, and status follows"
port=$(port_of "$DB" | jq -r '"\(.id) \(.port)"')
check "akuda restore --latest" 0 "$(restore latest --latest)"; show "$TMP/latest.err" "$TMP/latest.out"
check "the same port" "$port" "$(port_of "$DB" | jq -r '"\(.id) \(.port)"')"
check "leads to the new machine" "$(machine latest)" "$(port_to)"
check "status names the new machine" "$(machine latest)" "$(status | jq -r .machine)"
remove_machines "$(machine latest)"
check "state once that is gone" LAGGING "$(status | jq -r .state)"; line
finish
