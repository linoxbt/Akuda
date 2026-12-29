#!/usr/bin/env bash
# How much a restore loses: the writer runs while the database is killed, and the
# verifier compares its log with the restored database.
# A local check, not a final result: see lib.sh.
. "$(dirname "$0")/lib.sh"

stack_up
put_lineage $LIN_A owner
put_machine owner $LIN_A
put_database $LIN_A "$(date -u +%FT%TZ)"
add_pg owner $IMAGE
within 40 started owner
give_certificate owner

echo "--- the writer rides out a restart of Postgres"
start_writer 5ms
reach 200
docker restart -t 10 $P-owner >/dev/null
N=$(rows); reach $((N + 100))
grep -e 'not confirmed' -e 'is back' "$TMP/writer.out" | cut -c1-150 | sed 's/^/      /'
check "base backup" 0 "$(wal owner backup)"

echo "--- the server is lost while the writer runs"
sleep 14 # longer than archive_timeout
docker kill $P-owner >/dev/null
sleep 1
check "writer keeps trying" yes "$(kill -0 $writer 2>/dev/null && echo yes || echo no)"
stop_writer
tail -2 "$TMP/writer.out" | cut -c1-150 | sed 's/^/      /'
echo "      $(rows) rows confirmed"

echo "--- restore --latest"
check "akuda restore --latest" 0 "$(restore latest --latest)"
grep '^recovery' "$TMP/latest.out" | sed 's/^/      /'
check "verify" 0 "$(verify latest)"
result
check "holes" 0 "$(value holes)"
check "seconds lost, at most 15" yes "$(value 'seconds lost' | awk '{print ($1 <= 15) ? "yes" : "no"}')"

echo "--- the writer does not write on over a loss"
if [[ $(value 'rows lost') -gt 0 ]]; then
  code=0; DATABASE_URL=$(url latest) timeout 20 bin/writer write --log "$LOG" >"$TMP/again.out" 2>&1 || code=$?
  check "writer on the restored database" 1 $code
  sed 's/^/      /' "$TMP/again.out"
else
  check "rows were lost, which this check needs" yes no
fi

echo "--- restore --at the time of a row between backup and end"
ROW=$(($(value 'newest restored' | sed 's/.*, \([0-9]*\) rows/\1/') - 100))
T=$(sed -n "${ROW}p" "$LOG" | cut -d' ' -f2)
check "akuda restore --at" 0 "$(restore at --at $T --replace)"
check "verify --at" 0 "$(verify at --at $T)"
result

echo "--- a commit whose confirmation never arrived"
# The table has one row more than this log, as after a connection that broke
# between the commit and the answer.
HAS=$(vm at psql -U postgres -d app -XAtc "select max(n) from akuda_writer")
head -n $((HAS - 1)) "$LOG" >"$TMP/short.log"
check "writer goes on" 0 "$(c=0; DATABASE_URL=$(url at) bin/writer write --log "$TMP/short.log" --every 5ms --for 1s >"$TMP/again.out" 2>&1 || c=$?; echo $c)"
check "same line as before" "$(sed -n "${HAS}p" "$LOG")" "$(sed -n "${HAS}p" "$TMP/short.log")"
check "verify" 0 "$(LOG=$TMP/short.log verify at)"
echo "      $(value 'newest restored')"
vm at psql -U postgres -d app -Xqc "delete from akuda_writer where n > $HAS"

echo "--- the verifier finds what is wrong"
check "another time than the target" 1 "$(verify latest --at $T)"
check "  rows after the target" yes "$([[ $(value 'after the target') -gt 0 ]] && echo yes || echo no)"
vm at psql -U postgres -d app -Xqc "delete from akuda_writer where n = 150; update akuda_writer set at = at + interval '1 us' where n = 151"
check "a deleted and a changed row" 1 "$(verify at)"
check "  holes" 1 "$(value holes)"
check "  changed rows" 1 "$(value 'changed rows')"

[[ $failed == 0 ]] || { echo "--- log"; tail -5 "$TMP"/*.err "$TMP/writer.out"; result; }
exit $failed
