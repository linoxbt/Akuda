#!/usr/bin/env bash
# akuda drill, akuda backup, backups by schedule, and what kill -9 leaves of a
# drill and a fork. Needs what test/failure/lib.sh needs.
. "$(dirname "$0")/../failure/lib.sh"

backups() { keys "akuda/v1/lineages/$LIN/walg/basebackups_005/" | grep -c '_backup_stop_sentinel.json$' || true; }
drills() { keys "akuda/v1/drills/$DB/"; }
drill() { local n=$1 c=0; shift; echo "\$ akuda drill $NAME --kit kit.json $*" >"$TMP/$n.err"; bin/akuda drill "$NAME" --kit "$KIT" "$@" >"$TMP/$n.out" 2>>"$TMP/$n.err" || c=$?; echo $c; }
guest() { echo '{}' | vx machine call "$M" akuda-guest /akuda.v1.Guest/Status; }
every() { vx machine services "$M" akuda-guest --config "akuda-guest={\"gateway\":\"$AKUDA_GATEWAY\",\"bucket\":\"$R2_BUCKET\"$1}" >/dev/null; }
several() { [[ $(backups) -ge $1 ]]; }

shop_up
check "base backups, the first one is by the guest service" "1 1" "$(backups) $(guest | jq .backup.id)"

echo "--- akuda backup"
bin/akuda backup "$NAME" | show
check "base backups" 2 "$(backups)"
bin/akuda backup "$NAME" >/dev/null & one=$!; bin/akuda backup "$NAME" >/dev/null; wait $one
check "two at the same time take one" 3 "$(backups)"

echo "--- by schedule: the interval becomes 10 s"
every ',"backup_every":"10s"'
check "two more base backups within 70 s, without a command" yes "$(yes_no within 70 several 5)"
every ''

echo "--- akuda drill"
start_writer 5ms; reach 500; stop_writer
MIDDLE=$(sed -n 250p "$LOG" | cut -d' ' -f2); LAST=$(tail -1 "$LOG" | cut -d' ' -f2)
S=$(segment 1); check "last segment archived" yes "$(yes_no within 60 archived "$S")"
before="$(operator GET "/akuda/v1/databases/$DB.json" | sha256sum) $(port_of "$DB" | jq -r .to.machine) $(onserver | wc -l)"
(until D=$(machine shop-drill) && [[ -n "$D" ]] && running "$D"; do sleep 0.2; done 2>/dev/null
  until operator GET "/akuda/v1/machines/$D.json" >"$TMP/drill.record" 2>/dev/null; do sleep 0.2; done
  echo "$D" >"$TMP/drill.machine"; put_from "$D" "akuda/v1/lineages/$LIN/walg/wal_005/0000000100000000000000EE.zst" >"$TMP/drill.put") & spy=$!
check "akuda drill" 0 "$(drill latest)"; show "$TMP/latest.err" "$TMP/latest.out"
wait $spy
check "what its machine owned, and could read" "null $LIN" "$(jq -r '"\(.own) \(.read | join(" "))"' "$TMP/drill.record")"
check "a direct PUT from it" "HTTP/1.1 403 Forbidden" "$(cat "$TMP/drill.put")"
check "its writes that the gateway let through" 0 "$(let_through "$(cat "$TMP/drill.machine")")"
check "the database's record and port, and what is on the server, are as before" "$before" "$(operator GET "/akuda/v1/databases/$DB.json" | sha256sum) $(port_of "$DB" | jq -r .to.machine) $(onserver | wc -l)"
check "its machine's record is gone" 0 "$(keys "akuda/v1/machines/$(cat "$TMP/drill.machine").json" | wc -l)"
operator GET "/$(drills | tail -1)" >"$TMP/record"; jq -c . "$TMP/record" | show
check "its record in the bucket" "passed" "$(jq -r .result "$TMP/record")"
check "it got as far as the last row" yes "$([[ "$(jq -r .last_commit "$TMP/record")" > "$LAST" ]] && echo yes || echo no)"
check "akuda drill --at" 0 "$(drill at --at "$MIDDLE")"; show "$TMP/at.err" "$TMP/at.out"
commit=$(operator GET "/$(drills | tail -1)" | jq -r .last_commit)
check "its last commit is not after the target" yes "$([[ ! "$commit" > "$MIDDLE" ]] && echo yes || echo no)"

echo "--- kill -9 to a drill and to a fork, half way, and once more"
crash() { # NAME COMMAND...
  local n=$1 pid; shift
  bin/akuda "$@" >"$TMP/$n.out" 2>"$TMP/$n.err" & pid=$!
  until [[ -n "$(machine "$n")" ]]; do kill -0 $pid; sleep 0.05; done
  kill -9 $pid; wait $pid 2>/dev/null || true
  # What virtax was asked to do goes on for a moment.
  sleep 3
}
n=$(onserver | wc -l)
crash shop-drill drill "$NAME" --kit "$KIT" & c1=$!
crash fork fork "$NAME" --name "$RUN-fork" --from $ONLY_ME & c2=$!
wait $c1; wait $c2
check "left on the server" yes "$([[ $(onserver | wc -l) -gt $n ]] && echo yes || echo no)"; echo "      $(($(onserver | wc -l) - n)) things more than before"
drill again >"$TMP/again.code" & c1=$!
code=0; bin/akuda fork "$NAME" --name "$RUN-fork" --from $ONLY_ME --cert "$TMP/fork.crt" --json >"$TMP/fork.out" 2>"$TMP/fork.err" || code=$?
wait $c1
check "akuda drill, again" 0 "$(cat "$TMP/again.code")"; head -2 "$TMP/again.err" | show
check "akuda fork, again" 0 $code; show "$TMP/fork.err"
# A fork is a machine, two disks, a network and a port.
check "things on the server more than before: only the fork's" 5 "$(($(onserver | wc -l) - n))"

echo "--- a drill that must fail"
cp "$KIT" "$TMP/good.json"; jq -c '.key |= (.[1:] + .[:1])' "$TMP/good.json" >"$KIT"
check "with a wrong key" 1 "$(drill wrong)"; cut -c1-200 "$TMP/wrong.err" | tail -3 | show
cp "$TMP/good.json" "$KIT"
check "its record in the bucket" failed "$(operator GET "/$(drills | tail -1)" | jq -r .result)"
check "and nothing of it is left" 5 "$(($(onserver | wc -l) - n))"
check "of a database that does not exist, a fork" 3 "$(c=0; bin/akuda fork "$RUN-none" --name "$RUN-x" --from $ONLY_ME 2>"$TMP/none.err" >/dev/null || c=$?; echo $c)"; show "$TMP/none.err"
check "the encryption key or the password in akuda's messages" 0 "$(cat "$TMP"/*.err | grep -cF -e "$(jq -r .key "$KIT")" -e "$PASSWORD" || true)"
bin/akuda status "$NAME" | show
finish
