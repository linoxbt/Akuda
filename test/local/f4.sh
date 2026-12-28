#!/usr/bin/env bash
# F4: delete one WAL object. A restore must stop at the continuity check and name
# the missing segment. A rehearsal, not a final result: see lib.sh.
. "$(dirname "$0")/lib.sh"

shop_up
start_writer 5ms
# later: the time of a row that is written from now on.
later() { local n=$(($(rows) + 50)); reach $n; sed -n ${n}p "$LOG" | cut -d' ' -f2; }

segment 1 >/dev/null
EARLY=$(later)
within 30 archived "$(segment 1)"
# The next segment is uploaded late. Rows from before that upload, but after the
# end of the segment, are in the one that will be deleted. The times in the
# bucket do not show that.
docker pause $P-gw >/dev/null
last=$(segment 1)
UNCLEAR=$(later)
sleep 3
docker unpause $P-gw >/dev/null
within 30 archived $last
sleep 1.5
LATE=$(later)
GONE=$(segment 1)
later >/dev/null
stop_writer
within 30 archived "$(segment 1)"
before=$(machines)

echo "--- delete $GONE"
operator DELETE /akuda/v1/lineages/$LIN_A/walg/wal_005/$GONE.zst
check "restore --latest" 4 "$(restore latest --latest)"
sed 's/^/      /' "$TMP/latest.err"
check "names the segment" 1 "$(grep -c "WAL segment $GONE is missing" "$TMP/latest.err" || true)"
check "restore --at a time after it" 4 "$(restore late --at $LATE)"
check "names the segment" 1 "$(grep -c "WAL segment $GONE is missing" "$TMP/late.err" || true)"
check "machines made" 0 "$(($(machines) - before))"
check "database record names" $LIN_A "$(current)"

docker kill $P-owner >/dev/null # a restore refuses while it runs
echo "--- a time of which only recovery can tell that it is in the gap"
check "restore --at" 11 "$(restore unclear --at $UNCLEAR)"
grep '^error' "$TMP/unclear.err" | sed 's/^/      /' || true
check "names the segment" 1 "$(grep -c "^error: WAL segment $GONE is missing" "$TMP/unclear.err" || true)"
check "promoted" 0 "$(docker logs $P-unclear 2>&1 | grep -c 'selected new timeline\|archive recovery complete' || true)"
check "database record names" $LIN_A "$(current)"

echo "--- a time before the gap can still be restored"
check "restore --at a time before it" 0 "$(restore early --at $EARLY)"
check "verify" 0 "$(verify early --at $EARLY)"
check "rows lost" 0 "$(value 'rows lost')"
finish
