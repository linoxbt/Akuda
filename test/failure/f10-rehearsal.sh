#!/usr/bin/env bash
# A REHEARSAL of F10, on one server. It is not the test: there a whole server
# comes back, with its own virtax, gateway and copy of the bucket's keys. Here
# only the old machine is stopped, its database is restored on the same server,
# and the old machine is started again.
. "$(dirname "$0")/lib.sh"

objects() { operator GET "?list-type=2&prefix=akuda%2Fv1%2Flineages%2F$1%2F" | sed 's/<Contents>/\n/g' | sed -n 's|.*<Key>\([^<]*\)</Key>.*<ETag>\([^<]*\)</ETag>.*|\1 \2|p' | sort; }
echo "REHEARSAL on one server. This does not count as F10."
shop_up
start_writer 5ms; reach 500; stop_writer
S=$(segment 1); check "last segment archived" yes "$(yes_no within 60 archived "$S")"
OLD=$M OLDLIN=$LIN
echo "--- the old machine is ended without a shutdown, and the database restored"
vx machine stop "$OLD" --force --wait >/dev/null 2>&1
check "akuda restore --latest" 0 "$(restore latest --latest)"
NEW=$(machine latest); NEWLIN=$(current); whole latest
check "a new lineage" yes "$([[ "$NEWLIN" != "$OLDLIN" ]] && echo yes || echo no)"
objects "$NEWLIN" >"$TMP/new.before"; objects "$OLDLIN" >"$TMP/old.before"

echo "--- the old machine comes back"
vx machine start "$OLD" --wait >/dev/null 2>&1
up() { [[ "$(on "$OLD" "select count(*) >= 500 from akuda_writer")" == t ]]; }
check "its Postgres runs with its rows" yes "$(yes_no within 60 up)"
M=$OLD; S=$(segment 1)
check "it archives a new segment" yes "$(yes_no within 60 archived "$S")"
objects "$OLDLIN" >"$TMP/old.after"
echo "      new objects in the old lineage: $(comm -13 "$TMP/old.before" "$TMP/old.after" | wc -l)"
check "a direct PUT from it into the new lineage" "HTTP/1.1 403 Forbidden" "$(put_from "$OLD" "akuda/v1/lineages/$NEWLIN/walg/wal_005/0000000100000000000000EE.zst")"
check "lineages that the gateway let it write to" "$OLDLIN" "$(gateway_log "\"$OLD\"" | jq -r 'select(.decision == "allow" and (.action | test("put|multipart|part"))) | .lineage' | sort -u | xargs)"
objects "$NEWLIN" >"$TMP/new.after"
check "objects of the new lineage that are gone or differ" 0 "$(comm -23 "$TMP/new.before" "$TMP/new.after" | wc -l)"
check "machines that wrote to the new lineage" "$NEW" "$(gateway_log "$NEWLIN" | jq -r 'select(.decision == "allow" and (.action | test("put|multipart|part"))) | .machine' | sort -u | xargs)"
check "the record names the new lineage, and the port leads to the new machine" "$NEWLIN $NEW" "$(current) $(port_to)"
[[ $failed == 0 ]] && echo "REHEARSAL OK. The real F10 has not been run." || echo "REHEARSAL FAILED"
exit $failed
