#!/usr/bin/env bash
# F4: delete one WAL object. A restore must stop at the continuity check and name
# the missing segment. A rehearsal, not a final result: see lib.sh.
. "$(dirname "$0")/lib.sh"

shop_up
start_writer 5ms
segment 1 >/dev/null; reach 200
EARLY=$(sed -n 100p "$LOG" | cut -d' ' -f2)
within 30 archived "$(segment 1)"
sleep 1.5
GONE=$(segment 1); reach 400
LATE=$(sed -n 400p "$LOG" | cut -d' ' -f2)
segment 1 >/dev/null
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

echo "--- a time before the gap can still be restored"
check "restore --at a time before it" 0 "$(restore early --at $EARLY)"
check "verify" 0 "$(verify early --at $EARLY)"
check "rows lost" 0 "$(value 'rows lost')"
finish
