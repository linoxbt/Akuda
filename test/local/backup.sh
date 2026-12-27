#!/usr/bin/env bash
# T4: a base backup of over 200 MB and WAL, up and down through the gateway.
# A local check, not a final result: see lib.sh.
. "$(dirname "$0")/lib.sh"

ROOT=akuda/v1/lineages/$LIN_A/walg
D=/var/lib/postgresql/data/pgdata
stack_up
put_lineage $LIN_A owner
put_machine owner $LIN_A
add_pg owner $IMAGE
within 40 started owner

echo "--- a database that does not compress"
sql "create extension pgcrypto;
  create table big(id int primary key, b bytea);
  insert into big select i, gen_random_bytes(1024) from generate_series(1, 215000) i;
  checkpoint" >/dev/null
echo "      $(sql "select pg_size_pretty(pg_database_size('postgres'))"), table big $(sql "select pg_size_pretty(pg_relation_size('big'))")"

echo "--- base backup"
START=$SECONDS
check "akuda-wal backup" 0 "$(wal owner backup)"
echo "      took $((SECONDS - START)) s"
LAST=$(sql "insert into big select -i, gen_random_bytes(1024) from generate_series(1, 9000) i; select pg_walfile_name(pg_current_wal_lsn())" | tail -1)
sql "select pg_switch_wal()" >/dev/null
within 90 archived $LAST || true
check "WAL archived up to the end, failures" "t, 0" "$(sql "select (last_archived_wal >= '$LAST')::text::char || ', ' || failed_count from pg_stat_archiver")"

echo "--- in the bucket"
operator GET "?list-type=2&prefix=${ROOT//\//%2F}%2F" >"$TMP/list"
sed 's/<Contents>/\n/g' "$TMP/list" | sed -n 's|.*<Key>'"$ROOT"'/\([^<]*\)</Key>.*<Size>\([0-9]*\)</Size>.*|\2 \1|p' >"$TMP/objects"
awk '{printf "      %10d  %s\n", $1, $2}' "$TMP/objects" | grep basebackups
WALS=$(grep -c ' wal_005/' "$TMP/objects")
echo "      and $WALS objects in wal_005/, $(awk '/ wal_005/ {s += $1} END {print s}' "$TMP/objects") bytes"
check "at least 10 WAL segments" yes "$([[ $WALS -ge 10 ]] && echo yes || echo "no, $WALS")"
check "backup is over 200 MB" yes "$(awk '/ basebackups/ {s += $1} END {print (s > 200e6) ? "yes" : "no, " s}' "$TMP/objects")"

count() { curl -s http://$METRICS/ | awk -v a="action=\"$1\"" -v c="code=\"$2\"" 'index($1, a) && index($1, c) {s += $2} END {print s + 0}'; }
echo "      multipart: $(count create_multipart 200) started, $(count upload_part 200) parts, $(count complete_multipart 200) completed"
check "multipart was used" yes "$([[ $(count complete_multipart 200) -gt 0 ]] && echo yes || echo no)"
check "uploads refused as overwrites" 0 "$(($(count put_object 412) + $(count complete_multipart 412)))"

echo "--- down again, on another machine"
put_lineage $LIN_B restore
put_machine restore $LIN_B $LIN_A
add_pg restore --entrypoint sleep $IMAGE 900
vm restore akuda-wal identity 2>>"$TMP/wal.log"
START=$SECONDS
check "akuda-wal fetch-backup" 0 "$(wal restore fetch-backup LATEST)"
echo "      took $((SECONDS - START)) s"
# The second insert only touched later blocks, so most of the table must be
# the same, byte for byte, as in the running database.
FILE=$(sql "select pg_relation_filepath('big')")
part() { vm $1 head -c 200000000 $D/$FILE | sha256sum | cut -d' ' -f1; }
sql checkpoint >/dev/null
check "first 200 MB of the table" "$(part owner)" "$(part restore)"
check "backup_label" yes "$(vm restore test -s $D/backup_label && echo yes || echo no)"

echo "--- a second backup into the same archive"
check "akuda-wal backup" 0 "$(wal owner backup)"
check "base backups" 2 "$(keys $ROOT/basebackups_005/ | grep -c 'stop_sentinel.json$')"
check "overwrites, still" 0 "$(($(count put_object 412) + $(count complete_multipart 412)))"

[[ $failed == 0 ]] || { echo "--- log"; tail -40 "$TMP/wal.log"; docker logs $P-gw 2>&1 | grep -v '"INFO"' | tail; }
exit $failed
