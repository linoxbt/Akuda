#!/usr/bin/env bash
# The second bucket, the alerts and the pruning. Runs on a server whose gateway has
# two test buckets: R2_BUCKET, which this test may empty, and R2_COPY_BUCKET. The
# second one can be locked. Needs what test/failure/lib.sh needs, R2_COPY_KEY_ID,
# R2_COPY_SECRET, and ONLY_ME, the server's own address/32.
. "$(dirname "$0")/../failure/lib.sh"
: "${R2_COPY_BUCKET:?}" "${R2_COPY_KEY_ID:?}" "${R2_COPY_SECRET:?}"; export R2_COPY_BUCKET R2_COPY_KEY_ID R2_COPY_SECRET
echo "      server $(hostname -s), commit $(git rev-parse HEAD), gateway $(go version -m $GATEWAY | awk -F= '/vcs.revision/ {print substr($2,1,12)}')"
second() { R2_BUCKET=$R2_COPY_BUCKET R2_KEY_ID=$R2_COPY_KEY_ID R2_SECRET=$R2_COPY_SECRET "$@"; }
trap 'CODE=$?; [[ -z "${watch:-}" ]] || kill $watch 2>/dev/null || true; second_clean; cleanup' EXIT
second_clean() { second belongings $(mine machine machines) "${OWNERS[@]}" >"$TMP/second" 2>/dev/null || true; export -f operator
  second xargs -r -P 8 -I{} bash -c 'operator DELETE "/{}" >/dev/null 2>&1 || echo {}' <"$TMP/second" >"$TMP/second.left" || true
  echo "second bucket: $(wc -l <"$TMP/second") objects, of which $(wc -l <"$TMP/second.left") are locked and stay until their lock ends"; }
based() { [[ "$(keys "akuda/v1/lineages/$1/walg/" | grep -c backup_stop_sentinel)" -ge ${2:-1} ]]; }
same() { [[ -n "$(keys "akuda/v1/lineages/$1/")" && "$(keys "akuda/v1/lineages/$1/")" == "$(second keys "akuda/v1/lineages/$1/")" ]]; }
is_protected() { [[ "$(status | jq -r .state)" == PROTECTED ]]; }
alerted() { grep -q "^$1 " "$TMP/alerts"; }
count() { grep -c "^$1 " "$TMP/alerts" || true; }
backup() { in_machine "$1" --user postgres -- akuda-wal backup >"$TMP/backup" 2>&1 || { show "$TMP/backup"; failed=1; }; }

shop_up; start_writer 20ms; reach 300; segment 1 >/dev/null; within 60 based "$LIN" || true
echo "--- the gateway copies each object to the second bucket by itself"
check "the second bucket has all that the first has, within 60 s" yes "$(yes_no within 60 same "$LIN")"
echo "      objects in each: $(keys "akuda/v1/lineages/$LIN/" | wc -l)"
echo "\$ akuda status $NAME"; bin/akuda status "$NAME" 2>&1 | show

echo "--- the server's database is lost, and all of it in the first bucket is deleted, while a client writes"
lose_shop; kill $writer; wait $writer 2>/dev/null || true; writer=
echo "      rows that the client was told are saved: $(rows)"
belongings "$M" >"$TMP/gone"; export -f operator
xargs -r -P 8 -I{} bash -c 'operator DELETE "/{}" >/dev/null || echo "left: {}"' <"$TMP/gone"
check "objects of $NAME left in the first bucket" 0 "$(belongings "$M" | wc -l)"
check "akuda restore --latest" 3 "$(restore none --latest)"; show "$TMP/none.err"
check "akuda restore --latest --from-copy" 0 "$(restore latest --latest --from-copy)"; show "$TMP/latest.err"
check "verify" 0 "$(verify latest)"; show "$TMP/result"; check "holes" 0 "$(value holes)"
M=$(machine latest); LIN=$(current); LINS+=("$LIN"); OWNERS+=("$M")
check "the new machine's keys for a bucket" 0 "$(in_machine "$M" -- env | grep -c R2_ || true)"
within 90 based "$LIN" || true; within 60 same "$LIN" || true
echo "\$ akuda drill $NAME --from-copy"; code=0; bin/akuda drill "$NAME" --kit "$KIT" --from-copy >"$TMP/drill" 2>&1 || code=$?
check "akuda drill --from-copy, of the new archive" 0 $code; show "$TMP/drill"

echo "--- akuda watch: a drill that must fail, then archiving that stops"
touch "$TMP/alerts"; within 60 is_protected || true
echo "\$ akuda watch $NAME --kit kit.json --every 3s --drill-every 20s --alert '...'"
ALERTS=$TMP/alerts bin/akuda watch "$NAME" --kit "$KIT" --every 3s --drill-every 20s --alert '{ printf "%s " "$AKUDA_ALERT"; head -1; } >>"$ALERTS"' >"$TMP/watch" 2>&1 & watch=$!
passed() { grep -q 'passed a drill' "$TMP/watch"; }
check "it does a drill by itself, and that passes" yes "$(yes_no within 90 passed)"
check "alerts so far" 0 "$(wc -l <"$TMP/alerts")"
VICTIM=$(keys "akuda/v1/lineages/$LIN/walg/wal_005/" | tail -1)
operator GET "/$VICTIM" -o "$TMP/victim"; operator DELETE "/$VICTIM" >/dev/null; echo "      deleted from the first bucket: $VICTIM"
sql "create table later as select 1" >/dev/null; sql "select pg_switch_wal()" >/dev/null
check "an alert that a drill failed, within 90 s" yes "$(yes_no within 90 alerted drill-failed)"
operator PUT "/$VICTIM" --data-binary "@$TMP/victim" >/dev/null; echo "      put back"
quiet() { [[ $(count recovered) == $(($(count drill-failed) + $(count not-protected))) ]]; }
check "an alert that it recovered from each, within 120 s" yes "$(yes_no within 120 quiet)"
n=$(count not-protected); again() { [[ $(count not-protected) -gt $n ]]; }
NEXT=akuda/v1/lineages/$LIN/walg/wal_005/$(sql "select pg_walfile_name(pg_current_wal_lsn())").zst
operator PUT "/$NEXT" --data-binary forged >/dev/null; echo "      with the bucket's key, a forged object takes the name of the next segment: $NEXT"
sql "create table later2 as select 1" >/dev/null; sql "select pg_switch_wal()" >/dev/null
# A write that waits for less than 2 minutes is normal, so the alert comes after that.
check "an alert that it is not protected, within 180 s" yes "$(yes_no within 180 again)"
operator DELETE "/$NEXT" >/dev/null; echo "      the forged object is deleted"
check "an alert that it recovered, within 120 s" yes "$(yes_no within 120 quiet)"
kill $watch; code=0; wait $watch || code=$?; watch=
echo "      what the alert command got:"; show "$TMP/alerts"
# The forged object blocks drills too.
check "alerts that a drill failed: at most one for each time" yes "$([[ $(count drill-failed) =~ ^[12]$ ]] && echo yes || echo no)"
check "alerts that it is not protected: at most one for each time" yes "$([[ $(count not-protected) -le 2 ]] && echo yes || echo no)"

echo "--- akuda prune: three backups, and a window that begins after the second"
start_more() { DATABASE_URL=$(url "$M") bin/writer write --log "$LOG" --every 20ms >"$TMP/writer.out" 2>&1 & writer=$!; }
: >"$LOG"; sql "truncate akuda_writer" >/dev/null; start_more; reach 200; EARLY=$(utc); reach 300
backup "$M"; reach 600; sql "select pg_switch_wal()" >/dev/null; sleep 65; begin=$(date +%s); MIDDLE=$(utc); sleep 5; backup "$M"; reach 900; stop_writer
last=$(segment 1); within 60 archived "$last" || true
based "$LIN" 3 || true; echo "      backups: $(keys "akuda/v1/lineages/$LIN/walg/" | grep -c backup_stop_sentinel), objects: $(keys "akuda/v1/lineages/$LIN/" | wc -l)"
until ((($(date +%s) - begin) % 60 < 3)); do sleep 1; done; keep=$((($(date +%s) - begin) / 60))m; [[ $keep != 0m ]] || keep=1m
echo "\$ akuda prune $NAME --kit kit.json --keep $keep"
code=0; bin/akuda prune "$NAME" --kit "$KIT" --keep $keep >"$TMP/prune" 2>&1 || code=$?; check "akuda prune, without --yes" 0 $code; show "$TMP/prune"
n=$(keys "akuda/v1/lineages/$LIN/" | wc -l)
code=0; bin/akuda prune "$NAME" --kit "$KIT" --keep $keep --yes >"$TMP/prune" 2>&1 || code=$?; check "akuda prune --yes" 0 $code; show "$TMP/prune"
m=$(keys "akuda/v1/lineages/$LIN/" | wc -l); echo "      objects before: $n, after: $m"
check "it deleted some" yes "$([[ $m -lt $n ]] && echo yes || echo no)"
check "akuda restore --at a time before the window" 2 "$(restore early --at "$EARLY" --replace)"; show "$TMP/early.err"
check "akuda restore --at the start of the window" 0 "$(restore start --at "$MIDDLE" --replace)"; show "$TMP/start.err"
whole start --at "$MIDDLE"
check "akuda restore --latest of what it was before, by its time" 0 "$(restore end --at "$(tail -1 "$LOG" | cut -d' ' -f2)" --replace)"; show "$TMP/end.err"
whole end --at "$(tail -1 "$LOG" | cut -d' ' -f2)"
finish
