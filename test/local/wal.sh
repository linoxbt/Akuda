#!/usr/bin/env bash
# akuda-wal push and fetch with real Postgres and real WAL-G, through the
# gateway. A local check, not a final result: see lib.sh.
. "$(dirname "$0")/lib.sh"

IMAGE=akuda-postgres:local
KEY=$(head -c 32 /dev/urandom | od -An -tx1 | tr -d ' \n')
WAL_005=/akuda/v1/lineages/$LIN_A/walg/wal_005
stack_up
pg() { local name=$1; shift; add_vm "$name" --init -e AKUDA_GATEWAY=$GW -e AKUDA_BUCKET=$BUCKET -e WALG_LIBSODIUM_KEY="${VMKEY-$KEY}" -e POSTGRES_PASSWORD=local "$@"; }
sql() { vm owner psql -U postgres -XAtc "$1"; }
wal() { local name=$1 code=0; shift; docker exec -u postgres $P-$name akuda-wal "$@" >>"$TMP/wal.log" 2>&1 || code=$?; echo $code; }
sum() { vm "$1" sha256sum "$2" | cut -d' ' -f1; }

echo "--- start"
pg owner $IMAGE
within 10 sh -c "docker logs $P-owner 2>&1 | grep 'owns no lineage yet'"
check "waits while it has no role" "no data directory" "$(vm owner test -e /var/lib/postgresql/data/pgdata/PG_VERSION && echo started || echo no data directory)"
put_lineage $LIN_A owner
put_machine owner $LIN_A
within 30 vm owner psql -h 127.0.0.1 -U postgres -c 'select 1'
check "starts when it has one" "on, 10s" "$(sql "select current_setting('archive_mode') || ', ' || current_setting('archive_timeout')")"

echo "--- push"
sql "create table notes(t text); insert into notes select 'akuda-plaintext-marker-' || i from generate_series(1, 50000) i" >/dev/null
SEG=$(sql "select pg_walfile_name(pg_current_wal_lsn())")
sql "select pg_switch_wal()" >/dev/null
vm owner cat /var/lib/postgresql/data/pgdata/pg_wal/$SEG >"$TMP/segment"
SUM=$(sha256sum "$TMP/segment" | cut -d' ' -f1)
archived() { [[ "$(sql "select last_archived_wal >= '$1' from pg_stat_archiver")" == t ]]; }
within 30 archived $SEG
check "Postgres archived it, failures" 0 "$(sql "select failed_count from pg_stat_archiver")"
operator GET $WAL_005/$SEG.zst >"$TMP/object"
check "marker in the segment"  yes "$(grep -qa akuda-plaintext-marker "$TMP/segment" && echo yes || echo no)"
check "zstd can read the object, so not encrypted" no "$(head -c4 "$TMP/object" | od -An -tx1 | grep -q '28 b5 2f fd' && echo yes || echo no)"
echo "      segment $(stat -c %s "$TMP/segment") bytes, object $(stat -c %s "$TMP/object") bytes"
D=/var/lib/postgresql/data/pgdata
check "push the same again" 0 "$(wal owner push $D/pg_wal/$SEG)"
docker exec -u postgres $P-owner bash -c "mkdir -p /tmp/w/archive_status && head -c 16777216 /dev/urandom >/tmp/w/$SEG"
check "push other data under its name" 1 "$(wal owner push /tmp/w/$SEG)"
check "object after that" "$(sha256sum "$TMP/object" | cut -d' ' -f1)" "$(operator GET $WAL_005/$SEG.zst | sha256sum | cut -d' ' -f1)"

echo "--- machines that must not write"
pg fork --entrypoint sleep $IMAGE 600
vm owner cat /run/akuda/identity.json | docker exec -i $P-fork tee /run/akuda/identity.json >/dev/null
NEXT=000000010000000000000099
docker exec -u postgres $P-fork bash -c "mkdir -p /tmp/w/archive_status && head -c 16777216 /dev/urandom >/tmp/w/$NEXT"
check "fork with its parent's identity" 1 "$(wal fork push /tmp/w/$NEXT)"
VMKEY= pg nokey --entrypoint sleep $IMAGE 600
put_machine nokey $LIN_A
vm owner cat /run/akuda/identity.json | docker exec -i $P-nokey tee /run/akuda/identity.json >/dev/null
check "no encryption key" 1 "$(wal nokey push /tmp/w/$NEXT)"
check "their segment in the archive" 404 "$(docker exec $P-op curl -s -o /dev/null -w '%{http_code}' --aws-sigv4 aws:amz:auto:s3 --user "$S3_KEY:$S3_SECRET" http://$P-s3:9000/$BUCKET$WAL_005/$NEXT.zst)"

echo "--- fetch"
put_lineage $LIN_B restore
put_machine restore $LIN_B $LIN_A
pg restore --entrypoint sleep $IMAGE 600
vm restore akuda-wal identity 2>>"$TMP/wal.log"
docker exec -u postgres $P-restore mkdir -p /tmp/pg_wal
R=/tmp/pg_wal/RECOVERYXLOG
check "archived segment" 0 "$(wal restore fetch $SEG $R)"
check "content" "$SUM" "$(sum restore $R)"
check "over a left-over file" 0 "$(wal restore fetch $SEG $R)"
check "not in the archive" 1 "$(wal restore fetch 0000000100000000000000FF $R)"
check "no such timeline file" 1 "$(wal restore fetch 00000002.history $R)"
check "check-new, archive empty" 0 "$(wal restore check-new)"
check "check-new, archive in use" 1 "$(wal owner check-new)"

echo "--- fetch when something is wrong (each takes 6 attempts)"
VMKEY=${KEY//[0-4]/5} pg badkey --entrypoint sleep $IMAGE 600
put_machine badkey $LIN_B $LIN_A
vm restore cat /run/akuda/identity.json | docker exec -i $P-badkey tee /run/akuda/identity.json >/dev/null
pg expired --entrypoint sleep $IMAGE 600
put_machine expired $LIN_B $LIN_A 2020-01-01T00:00:00Z
vm restore cat /run/akuda/identity.json | docker exec -i $P-expired tee /run/akuda/identity.json >/dev/null
docker exec -u postgres $P-badkey mkdir -p /tmp/pg_wal; docker exec -u postgres $P-expired mkdir -p /tmp/pg_wal
wal badkey fetch $SEG $R >"$TMP/c1" & c1=$!
wal expired fetch $SEG $R >"$TMP/c2" & c2=$!
# Nothing listens on this port, like a gateway that has stopped.
down() { local code=0; docker exec -u postgres -e AKUDA_GATEWAY=$GW"9" $P-restore akuda-wal "$@" >>"$TMP/wal.log" 2>&1 || code=$?; echo $code; }
START=$SECONDS
down fetch $SEG $R >"$TMP/c3" & c3=$!
down fetch 0000000100000000000000FE /tmp/pg_wal/X >"$TMP/c4" & c4=$!
wait $c3 $c4
TOOK=$((SECONDS - START))
wait $c1 $c2
check "wrong encryption key" 255 "$(cat "$TMP/c1")"
check "read grant has ended" 255 "$(cat "$TMP/c2")"
check "gateway is down, archived segment" 255 "$(cat "$TMP/c3")"
check "gateway is down, no such segment" 255 "$(cat "$TMP/c4")"
echo "      gave up after $TOOK s"

[[ $failed == 0 ]] || { echo "--- log"; tail -40 "$TMP/wal.log"; docker logs $P-owner 2>&1 | tail -20; }
exit $failed
