#!/usr/bin/env bash
# What a stolen bucket key can do to a database whose backups are locked. Runs on a
# server whose gateway writes to a bucket with a lock rule for akuda/v1/lineages/,
# never to the bucket of a real database: what is locked stays for the rule's time.
# Needs what test/failure/lib.sh needs, and ONLY_ME, the server's own address/32.
LOCKED=1
. "$(dirname "$0")/../failure/lib.sh"
echo "      server $(hostname -s), commit $(git rev-parse HEAD), gateway $(go version -m $GATEWAY | awk -F= '/vcs.revision/ {print substr($2,1,12)}')"

# stolen METHOD KEY [CURL-ARGS...]: with the bucket's real key. Prints status and code.
stolen() { local m=$1 k=$2; shift 2; echo "$(curl -sS -w ' %{http_code}' -X "$m" --aws-sigv4 aws:amz:auto:s3 -K <(printf 'user = "%s:%s"\n' "$R2_KEY_ID" "$R2_SECRET") "$@" "$R2_ENDPOINT/$R2_BUCKET/$k" | tr -d '\n' | sed -E 's/.*<Code>([^<]*)<.* ([0-9]+)$/\2 \1/; s/^ //')"; }
objects() { operator GET "?list-type=2&prefix=akuda%2Fv1%2Flineages%2F$1%2F" | sed 's/<Contents>/\n/g' | sed -n 's|.*<Key>\([^<]*\)</Key>.*<ETag>\([^<]*\)</ETag>.*|\1 \2|p' | sort; }
owner_archived() { [[ "$(on "$1" "select last_archived_wal >= pg_walfile_name(pg_current_wal_lsn() - 1) from pg_stat_archiver")" == t ]]; }
based() { [[ -n "$(keys "akuda/v1/lineages/$1/walg/" | grep backup_stop_sentinel)" ]]; }

echo "\$ akuda lock-check"
code=0; bin/akuda lock-check >"$TMP/check" 2>&1 || code=$?; check "akuda lock-check" 0 $code; show "$TMP/check"
shop_up
start_writer 20ms; reach 200; segment 1 >/dev/null; reach 400; stop_writer
last=$(segment 1); within 60 archived "$last" || true
within 60 based "$LIN" || true

echo "--- with the bucket's real key: delete and overwrite everything that was stored"
objects "$LIN" >"$TMP/before"; echo "      objects of $NAME under the lock: $(wc -l <"$TMP/before")"
export -f stolen
try() { cut -d' ' -f1 "$TMP/before" | xargs -P 8 -I{} bash -c "stolen $1 '{}' $2" | sort | uniq -c | sed 's/^ *//' >"$TMP/try"; }
all="$(wc -l <"$TMP/before") 409 ObjectLockedByBucketPolicy"
try DELETE ""; check "delete each" "$all" "$(cat "$TMP/try")"
try PUT "--data-binary forged"; check "overwrite each" "$all" "$(cat "$TMP/try")"
objects "$LIN" >"$TMP/after"; check "objects that changed" 0 "$(comm -3 "$TMP/before" "$TMP/after" | wc -l)"

echo "--- the server is lost, and the thief deletes the database's record, which is not locked"
lose_shop
check "delete databases/$DB.json" 204 "$(stolen DELETE "akuda/v1/databases/$DB.json")"
check "akuda restore --latest" 0 "$(restore latest --latest)"; show "$TMP/latest.err"
whole latest
NEW=$(machine latest); LIN2=$(current); within 90 based "$LIN2" || true

echo "--- the thief puts a false record there, which names an archive of their own"
EVIL=lin_$(rand); operator GET "/akuda/v1/databases/$DB.json" >"$TMP/record"
jq -c --arg e "$EVIL" '.current_lineage = $e | .history = [{lineage: $e, from: "2026-01-01T00:00:00Z"}]' "$TMP/record" >"$TMP/false"
check "overwrite databases/$DB.json" 200 "$(stolen PUT "akuda/v1/databases/$DB.json" --data-binary "@$TMP/false")"
check "the bucket now names it" "$EVIL" "$(current)"
check "akuda restore --latest --replace" 0 "$(restore again --latest --replace)"; show "$TMP/again.err"
whole again
LIN3=$(current); check "the record names a real archive again" yes "$([[ "$LIN3" != "$EVIL" && "$LIN3" != "$LIN2" ]] && echo yes || echo "no, $LIN3")"
NEW=$(machine again); within 90 based "$LIN3" || true
on "$NEW" "create table after_the_restore as select 1" >/dev/null; on "$NEW" "select pg_switch_wal()" >/dev/null; within 60 owner_archived "$NEW" || true

echo "--- the thief adds a forged backup and a forged WAL segment, which a lock does not stop"
sleep 12; T=$(utc); sleep 1; on "$NEW" "create table after_the_target as select 1" >/dev/null; on "$NEW" "select pg_switch_wal()" >/dev/null; within 40 owner_archived "$NEW" || true; CLEAN=$(utc); sleep 2
W=akuda/v1/lineages/$LIN3/walg
seg=$(on "$NEW" "select pg_walfile_name(pg_current_wal_lsn())")
check "add a backup" 200 "$(stolen PUT "$W/basebackups_005/base_${seg}_backup_stop_sentinel.json" --data-binary forged)"
check "add a segment of the next timeline" 200 "$(stolen PUT "$W/wal_005/$(printf %08X $((16#${seg:0:8} + 1)))${seg:8}.zst" --data-binary forged)"
code=$(restore trap --at "$T" --replace); check "akuda restore --at $T, without --stored-before, fails" yes "$([[ $code != 0 ]] && echo yes || echo "no, $code")"; show "$TMP/trap.err"
check "akuda restore --at $T --stored-before $CLEAN" 0 "$(restore past --at "$T" --stored-before "$CLEAN" --replace)"; show "$TMP/past.err"
whole past

echo "--- akuda prune, with all of the first archive older than the window"
echo "\$ akuda prune $NAME --kit kit.json --keep 1m --yes"
objects "$LIN" >"$TMP/before"
within 70 bash -c "(( \$(date +%s) - $(date +%s) > 62 ))"
code=0; bin/akuda prune "$NAME" --kit "$KIT" --keep 1m --yes >"$TMP/prune" 2>&1 || code=$?
check "akuda prune" 0 $code; show "$TMP/prune"
check "it says that the lock keeps the rest" yes "$(yes_no grep -q "lock keeps the rest" "$TMP/prune")"
objects "$LIN" >"$TMP/after"; check "objects that it deleted" 0 "$(comm -3 "$TMP/before" "$TMP/after" | wc -l)"
finish
