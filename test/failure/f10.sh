#!/usr/bin/env bash
# F10: a whole server loses its power under load, its database is restored on
# this server, and then the old server comes back, with its own virtax, gateway
# and copy of the bucket's keys. It must write only to its old lineage.
#
# F10_SERVER is the old server's name for ssh. It has the repo in ~/akuda with the
# same build, and ~/akuda-env.sh, which sets what lib.sh asks for. Somebody must
# start that server again by hand: the script says when, and waits.
#
# F10_TRIAL=1 resets the old server instead, so nobody has to. It then comes back
# before the restore is done. That is a trial of this script and not the test.
: "${F10_SERVER:?}"
. "$(dirname "$0")/lib.sh"
trap 'CODE=$?; old_cleanup; cleanup' EXIT
OLD=none tunnel=
# old COMMAND: a shell command on the old server.
old() { ssh -n -o BatchMode=yes -o ConnectTimeout=5 -o ServerAliveInterval=5 -o ServerAliveCountMax=2 "$F10_SERVER" ". ~/akuda-env.sh && cd ~/akuda && { $1
}"; }
in_machine() { if [[ "$1" == "$OLD" ]]; then old "vx machine exec $(printf '%q ' "$@")"; else vx machine exec "$@"; fi; }
old_cleanup() {
  [[ -z "$tunnel" ]] || kill $tunnel 2>/dev/null || true
  [[ "${KEEP:-}" != 1 ]] || return 0
  old "$(declare -f mine onserver within remove_machines); RUN=$RUN
    remove_machines \$(mine machine machines)
    for x in \$(mine port ports); do vx port release \$x >/dev/null; done
    for x in \$(mine disk disks); do within 15 vx disk remove \$x; done
    for x in \$(mine network networks); do within 5 vx network remove \$x; done
    for x in \$(mine 'secret store' stores); do within 5 vx secret store remove \$x; done
    echo \"left on the old server: \$(onserver | wc -l)\"; [[ \$(onserver | wc -l) == 0 ]]" || { echo "CLEANUP of the old server FAILED"; [[ $CODE != 0 ]] || CODE=1; }
}
objects() { operator GET "?list-type=2&prefix=akuda%2Fv1%2Flineages%2F$1%2F" | sed 's/<Contents>/\n/g' | sed -n 's|.*<Key>\([^<]*\)</Key>.*<ETag>\([^<]*\)</ETag>.*|\1 \2|p' | sort; }
answers() { old true >/dev/null 2>&1; }
silent() { ! ping -c 1 -W 1 "$ADDRESS" >/dev/null 2>&1; }
boot_id() { old "cat /proc/sys/kernel/random/boot_id"; }
# old_log: what the old server's gateway logged since the test began. A loss of
# power leaves zero bytes at the end of what was written before it.
old_log() { old "sudo cat $GATEWAY_LOG" | tr -d '\0' | jq -cR --arg t "$BEGAN" 'fromjson? // empty | select(.time >= $t)'; }
wrote() { jq -r 'select(.decision == "allow" and (.action | test("put|multipart|part"))) | '"$1" | sort -u | xargs; }
BEGAN=$(utc)
POWER=o; [[ -z "${F10_TRIAL:-}" ]] || POWER=b # the kernel powers off, or resets, at once and without a sync

[[ -z "${F10_TRIAL:-}" ]] || echo "TRIAL with a reset. This does not count as F10."
echo "--- two servers, each with its own virtax cluster and gateway"
programs='sha256sum bin/akuda bin/akuda-wal bin/akuda-guest /opt/akuda/akuda-gateway | cut -c1-16 | xargs'
check "the old server runs the same build" "$(bash -c "$programs")" "$(old "$programs")"
echo "      old server: $(old '. /etc/os-release; echo "$PRETTY_NAME, kernel $(uname -r), $(vx version | cut -d, -f1), $(ip -4 -br a show ens4 | xargs)"')"
echo "      this server: $(. /etc/os-release; echo "$PRETTY_NAME, kernel $(uname -r), $(vx version | cut -d, -f1), $(ip -4 -br a show ens4 | xargs)")"
ADDRESS=$(ssh -T -G "$F10_SERVER" | sed -n 's/^hostname //p')
BOOT=$(boot_id)

echo "--- the database, on the old server"
echo "\$ akuda create $NAME --disk 5G --from $ADDRESS/32 --kit kit.json --kit-saved --json"
code=0; old "umask 077; mkdir -p /tmp/$RUN && bin/akuda create $NAME --disk 5G --from $ADDRESS/32 --kit /tmp/$RUN/kit.json --kit-saved --json" >"$TMP/create.out" 2>"$TMP/create.err" || code=$?
check "akuda create" 0 $code
[[ $code == 0 ]] || { show "$TMP/create.err"; exit 1; }
shop_is "$TMP/create.out"; OLD=$M OLDLIN=$LIN
old "cat /tmp/$RUN/kit.json && rm -r /tmp/$RUN" >"$KIT" # the operator keeps it, away from the server
sql "create extension pgcrypto; create table bulk (b bytea); alter table bulk owner to app" >/dev/null
# The writer runs on this server and reaches the old one through ssh.
HOST=$(old "vx machine get $OLD --json" | jq -r '.shape.devices[] | select(.kind == "net").address')
LOCAL=$((20000 + RANDOM % 10000))
ssh -N -o BatchMode=yes -o ExitOnForwardFailure=yes -o ServerAliveInterval=5 -L "127.0.0.1:$LOCAL:$HOST:5432" "$F10_SERVER" & tunnel=$!
within 10 bash -c "exec 3<>/dev/tcp/127.0.0.1/$LOCAL"
touch "$LOG"
DATABASE_URL="postgres://app:$PASSWORD@127.0.0.1:$LOCAL/app?sslmode=require" bin/writer write --log "$LOG" --every 5ms >"$TMP/writer.out" 2>&1 & writer=$!
reach 1000; S=$(segment 1); check "a segment is archived" yes "$(yes_no within 60 archived "$S")"
sleep 12

echo "--- the old server loses its power, while the writer writes"
ssh -n -o BatchMode=yes -o ConnectTimeout=5 -o ServerAliveInterval=2 -o ServerAliveCountMax=2 "$F10_SERVER" "sudo sh -c 'echo $POWER >/proc/sysrq-trigger'" >/dev/null 2>&1 || true
check "it is gone from the network" yes "$(yes_no within 60 silent)"
AT=$(rows); sleep 5
check "rows confirmed after that" 0 $(($(rows) - AT))
stop_writer; kill $tunnel 2>/dev/null || true; tunnel=

echo "--- its database is restored on this server"
check "akuda restore --latest" 0 "$(restore latest --latest)"; show "$TMP/latest.err" "$TMP/latest.out"
NEW=$(machine latest); NEWLIN=$(current)
check "verify" 0 "$(verify latest)"; show "$TMP/result"
check "holes" 0 "$(value holes)"
check "seconds lost, at most 15" yes "$(awk -v s="$(value 'seconds lost')" 'BEGIN {print (s <= 15) ? "yes" : "no"}')"
check "a new lineage" yes "$([[ "$NEWLIN" != "$OLDLIN" ]] && echo yes || echo no)"
objects "$NEWLIN" >"$TMP/new.before"; objects "$OLDLIN" >"$TMP/old.before"
if [[ -z "${F10_TRIAL:-}" ]]; then
  check "the old server is still off" yes "$(yes_no silent)"
  echo "--- START THE OLD SERVER NOW. Waiting for it, up to 24 hours"
fi
within 86400 answers

echo "--- the old server comes back"
check "it has booted again" yes "$([[ "$(boot_id)" != "$BOOT" ]] && echo yes || echo no)"
BACK=$(utc); echo "      it answers at $BACK, up since $(old 'uptime -s') UTC"
old_gateway() { [[ "$(old "curl -s -m 2 -o /dev/null -w '%{http_code}' $AKUDA_GATEWAY/")" == 403 ]]; }
check "its gateway runs again, with nobody's help" yes "$(yes_no within 180 old_gateway)"
old_phase() { old "vx machine get $OLD --json" | jq -r .phase; }
old_running() { [[ "$(old_phase)" == running ]]; }
if within 60 old_running; then echo "      the old machine runs again by itself"; else
  echo "      the old machine is $(old_phase), so it is started: vx machine start"
  old "vx machine start $OLD --wait" >/dev/null 2>&1 || true
fi
up() { [[ "$(on "$OLD" "select count(*) >= 1000 from akuda_writer")" == t ]]; }
check "its Postgres runs with its rows" yes "$(yes_no within 90 up)"
check "it is the old machine, and not a copy: archiving is on" on "$(on "$OLD" "show archive_mode")"
M=$OLD; S=$(segment 1)
check "it archives a new segment" yes "$(yes_no within 90 archived "$S")"
objects "$OLDLIN" >"$TMP/old.after"
echo "      new objects in the old lineage: $(comm -13 "$TMP/old.before" "$TMP/old.after" | wc -l)"
check "objects of the old lineage that are gone or differ" 0 "$(comm -23 "$TMP/old.before" "$TMP/old.after" | wc -l)"
echo "--- it tries to write to the new lineage"
check "a direct PUT of a new object" "HTTP/1.1 403 Forbidden" "$(put_from "$OLD" "akuda/v1/lineages/$NEWLIN/walg/wal_005/0000000100000000000000EE.zst")"
check "a direct PUT over an existing object" "HTTP/1.1 403 Forbidden" "$(put_from "$OLD" "$(awk '/wal_005/ {print $1; exit}' "$TMP/new.before")")"
echo "--- the new database goes on meanwhile"
M=$NEW; S=$(segment 1); check "it archives a new segment" yes "$(yes_no within 60 archived "$S")"
objects "$NEWLIN" >"$TMP/new.after"
echo "      new objects in the new lineage: $(comm -13 "$TMP/new.before" "$TMP/new.after" | wc -l)"
echo "--- who wrote where, by the logs of both gateways"
old_log >"$TMP/old.log"
echo "      requests in the old server's log since it came back: $(jq -c --arg t "$BACK" 'select(.time >= $t)' "$TMP/old.log" | wc -l)"
check "lineages that the old server's gateway let anyone write to" "$OLDLIN" "$(wrote .lineage <"$TMP/old.log")"
check "refusals to the old machine" 2 "$(jq -r --arg m "$OLD" --arg l "$NEWLIN" 'select(.machine == $m and .lineage == $l and .decision == "refuse") | .status' "$TMP/old.log" | grep -c 403)"
check "machines that wrote to the new lineage" "$NEW" "$( (cat "$TMP/old.log"; gateway_log .) | jq -c --arg l "$NEWLIN" 'select(.lineage == $l)' | wrote .machine)"
check "objects of the new lineage that are gone or differ" 0 "$(comm -23 "$TMP/new.before" "$TMP/new.after" | wc -l)"
check "the record names the new lineage, and this server's port leads to the new machine" "$NEWLIN $NEW" "$(current) $(port_to)"
check "the new database still has every restored row" 0 "$(verify latest)"
echo "      akuda status, on the old server:"; old "bin/akuda status $NAME" 2>&1 | show || true
echo "      akuda status, on this server:"; bin/akuda status "$NAME" 2>&1 | show || true
if [[ -n "${F10_TRIAL:-}" ]]; then [[ $failed == 0 ]] && echo "TRIAL OK. The real F10 has not been run." || echo "TRIAL FAILED"; exit $failed; fi
finish
