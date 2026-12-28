#!/usr/bin/env bash
# F4: delete one WAL object. A restore must stop at the continuity check and name
# the missing segment.
. "$(dirname "$0")/lib.sh"

shop_up
start_writer 5ms
# later: the time of a row that is written from now on.
later() { local n=$(($(rows) + 50)); reach $n; sed -n ${n}p "$LOG" | cut -d' ' -f2; }
archiver() { vx machine exec "$M" -- pkill "-$1" -f '^postgres: archiver'; }

segment 1 >/dev/null
EARLY=$(later)
last=$(segment 1); within 30 archived "$last"
# The next segment is uploaded late. Rows from before that upload, but after the
# end of the segment, are in the one that will be deleted. The times in the
# bucket do not show that.
archiver STOP
last=$(segment 1)
UNCLEAR=$(later)
GONE=$(sql "select pg_walfile_name(pg_current_wal_lsn())")
sleep 3
archiver CONT
check "$last archived, 3 s late" yes "$(yes_no within 30 archived "$last")"
segment 1 >/dev/null
sleep 1.5
LATE=$(later)
last=$(segment 1)
stop_writer
check "$last archived" yes "$(yes_no within 30 archived "$last")"
before=$(onserver | sort)
port=$(port_to)

echo "--- delete $GONE"
operator DELETE "/akuda/v1/lineages/$LIN/walg/wal_005/$GONE.zst"
check "akuda restore --latest" 4 "$(restore latest --latest)"; show "$TMP/latest.err"
check "names the segment" 1 "$(grep -c "WAL segment $GONE is missing" "$TMP/latest.err" || true)"
check "akuda restore --at a time after it" 4 "$(restore late --at "$LATE")"; show "$TMP/late.err"
check "names the segment" 1 "$(grep -c "WAL segment $GONE is missing" "$TMP/late.err" || true)"
check "made on the server" 0 "$(onserver | sort | comm -3 <(echo "$before") - | wc -l)"
check "the record names" "$LIN" "$(current)"
echo "\$ akuda status $NAME"; bin/akuda status "$NAME" | show
check "status" LAGGING "$(status | jq -r .state)"

lose_shop
echo "--- a time of which only recovery can tell that it is in the gap"
restore early --at "$EARLY" >"$TMP/early.code" & early=$! # the next step, at the same time
check "akuda restore --at" 11 "$(restore unclear --at "$UNCLEAR")"; show "$TMP/unclear.err"
check "names the segment" 1 "$(grep -c "^error: WAL segment $GONE is missing" "$TMP/unclear.err" || true)"
check "promoted" no "$(promoted unclear)"
check "Postgres runs there" no "$(yes_no running "$(machine unclear)")"

echo "--- a time before the gap can still be restored"
wait $early || true
check "akuda restore --at" 0 "$(cat "$TMP/early.code")"; show "$TMP/early.err"
whole early --at "$EARLY"
check "the port now leads to" "$(machine early)" "$(port_to)"
finish
