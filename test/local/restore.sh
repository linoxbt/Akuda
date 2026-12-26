#!/usr/bin/env bash
# akuda restore, --latest and --at, into an empty container.
# A local check, not a final result: see lib.sh.
. "$(dirname "$0")/lib.sh"

stack_up
put_lineage $LIN_A owner
put_machine owner $LIN_A
put_database $LIN_A "$(date -u +%FT%TZ)"
echo "{\"id\":\"$DB\",\"name\":\"shop\",\"key\":\"$KEY\"}" >"$TMP/kit.json"
add_pg owner $IMAGE
within 40 started owner

on() { vm "$1" psql -U postgres -XAtc "$2"; }
# add VM FROM TO: rows with these numbers, each committed by itself.
add() { vm "$1" psql -U postgres -Xqc "do \$\$ begin for i in $2..$3 loop insert into orders values (i, clock_timestamp(), md5(i::text)); commit; end loop; end \$\$"; }
now() { on "$1" "select to_char(clock_timestamp() at time zone 'UTC', 'YYYY-MM-DD\"T\"HH24:MI:SS.US\"Z\"')"; }
rows() { on "$1" "select count(*) || ' rows, ' || coalesce(min(id), 0) || ' to ' || coalesce(max(id), 0) from orders"; }
# sum VM LAST: a checksum of the rows up to a number.
sum() { on "$1" "select md5(string_agg(o::text, ',' order by id)) from orders o where id <= $2"; }
archive_all() { # VM
  local seg; seg=$(on "$1" "select pg_walfile_name(pg_current_wal_lsn())")
  on "$1" "select pg_switch_wal()" >/dev/null
  within 30 sh -c "[ \"\$(docker exec $P-$1 psql -U postgres -XAtc \"select last_archived_wal >= '$seg' from pg_stat_archiver\")\" = t ]"
}
# restore MACHINE ARGS...: prints the exit code. The output goes to files.
restore() {
  local name=$1 code=0; shift
  akuda restore shop --kit "${KIT:-$TMP/kit.json}" --name "$name" "$@" >"$TMP/$name.out" 2>"$TMP/$name.err" || code=$?
  echo $code
}
show() { cat "$TMP/$1.err" "$TMP/$1.out" | cut -c1-400 | sed 's/^/      /'; }
# owned MACHINE: the lineage that its record names.
owned() { operator GET /akuda/v1/machines/${M}_$1.json | grep -o '"own":"[^"]*"' | cut -d'"' -f4; }
current() { operator GET /akuda/v1/databases/$DB.json | grep -o '"current_lineage":"[^"]*"' | cut -d'"' -f4; }
field() { grep -o "\"$2\":\"[^\"]*\"" "$TMP/$1.out" | head -1 | cut -d'"' -f4; }

echo "--- history: rows 1-100, backup, 101-200, time T, 201-300, backup, 301-400"
on owner "create table orders (id int primary key, at timestamptz, body text)" >/dev/null
on owner "create database second" >/dev/null
add owner 1 100
BEFORE=$(now owner)
sleep 1
check "first backup" 0 "$(wal owner backup)"
add owner 101 200
T=$(now owner)
sleep 0.2
add owner 201 300
check "second backup" 0 "$(wal owner backup)"
add owner 301 400
IDLE=$(now owner)
sleep 1.5
archive_all owner
SUM_ALL=$(sum owner 400) SUM_T=$(sum owner 200)

echo "--- refused before anything is made"
check "time in the future" 2 "$(restore refused --at 2099-01-01T00:00:00Z)"; show refused
check "time before the first backup" 2 "$(restore refused --at $BEFORE)"
check "time without a zone" 2 "$(restore refused --at 2026-12-30T14:32:07)"
check "another database's kit" 2 "$(c=0; akuda restore other --latest --kit "$TMP/kit.json" 2>/dev/null || c=$?; echo $c)"
check "machines made" 1 "$(keys akuda/v1/machines/${M}_ | wc -l)"

echo "--- restore --latest"
docker stop -t 1 $P-owner >/dev/null # as if the server was lost
# Two that must fail run at the same time, because the wrong key takes a minute.
echo "{\"id\":\"$DB\",\"name\":\"shop\",\"key\":\"${KEY//[0-4]/5}\"}" >"$TMP/badkit.json"
KIT=$TMP/badkit.json restore badkey --latest >"$TMP/badkey.code" & badkey=$!
restore idle --at $IDLE >"$TMP/idle.code" & idle=$!
sleep 1
check "akuda restore --latest" 0 "$(restore latest --latest --json)"
show latest
LIN_NEW=$(field latest lineage)
check "rows" "400 rows, 1 to 400" "$(rows latest)"
check "their content" "$SUM_ALL" "$(sum latest 400)"
check "takes writes" "INSERT 0 1" "$(vm latest psql -U postgres -c "insert into orders values (401, now(), 'new')")"
check "database record names" "$LIN_NEW" "$(current)"
check "amcheck left behind" 0 "$(on latest "select count(*) from pg_extension where extname = 'amcheck'")"

echo "--- restore --at T, from the lineage that was current then"
check "akuda restore --at" 0 "$(restore at --at $T --json)"
show at
check "from the first lineage" $LIN_A "$(field at from_lineage)"
check "rows" "200 rows, 1 to 200" "$(rows at)"
check "their content" "$SUM_T" "$(sum at 200)"

echo "--- restore the restored database, which was restored to a time"
add at 201 250
archive_all at
SUM_AGAIN=$(sum at 250)
check "akuda restore --latest" 0 "$(restore again --latest)"
show again
check "rows" "250 rows, 1 to 250" "$(rows again)"
check "their content" "$SUM_AGAIN" "$(sum again 250)"

echo "--- restores that fail"
wait $badkey $idle
check "wrong key" 1 "$(cat "$TMP/badkey.code")"
show badkey | tail -4
check "no commit after the target" 1 "$(cat "$TMP/idle.code")"
show idle | tail -4
check "neither changed the database record" 0 "$(operator GET /akuda/v1/databases/$DB.json | grep -c -e "$(owned badkey)" -e "$(owned idle)" || true)"

[[ $failed == 0 ]] || { echo "--- log"; cat "$TMP"/*.err; docker logs $P-gw 2>&1 | grep -v '"INFO"' | tail -5 | cut -c1-300; }
exit $failed
