#!/usr/bin/env bash
# Runs the gateway in containers against a local stand-in for R2 (Versity).
#
# This is a local check, not a final result. Callers are identified by a file in
# place of virtax, and the bucket is not R2.
. "$(dirname "$0")/lib.sh"

CURL=curlimages/curl:latest
WALG=akuda/v1/lineages/$LIN_A/walg
stack_up
add_vm owner --entrypoint sleep $CURL 600
add_vm fork --entrypoint sleep $CURL 600
add_vm restore --entrypoint sleep $CURL 600
put_lineage $LIN_A owner
put_lineage $LIN_B restore
put_machine owner $LIN_A
put_machine restore $LIN_B $LIN_A
# code VM ARGS...: the HTTP status that a VM gets from the gateway.
code() { local name=$1; shift; vm "$name" curl -s -o /dev/null -w '%{http_code}' --retry 5 --retry-connrefused --retry-delay 1 "$@"; }

echo "--- who calls"
check "owner's identity"   "{\"machine\":\"mch_owner\",\"own\":\"$LIN_A\",\"read\":[]}" "$(vm owner curl -s --retry 5 --retry-connrefused --retry-delay 1 $GW/whoami)"
check "fork's identity"    '{"machine":"mch_fork","own":null,"read":[]}' "$(vm fork curl -s $GW/whoami)"
check "restore's identity" "{\"machine\":\"mch_restore\",\"own\":\"$LIN_B\",\"read\":[\"$LIN_A\"]}" "$(vm restore curl -s $GW/whoami)"
check "caller not in the map" 403 "$(docker exec $P-op curl -s -o /dev/null -w '%{http_code}' http://$P-gw:9000/whoami)"

echo "--- a VM has no way round the gateway"
check "owner straight to the bucket" 000 "$(vm owner curl -s -o /dev/null -w '%{http_code}' -m 3 http://$(docker inspect -f "{{(index .NetworkSettings.Networks \"$P-out\").IPAddress}}" $P-s3):9000/ || true)"

echo "--- 16 MiB segment"
SEG=$GW/$BUCKET/$WALG/wal_005/000000010000000000000003
vm owner dd if=/dev/urandom of=/tmp/seg bs=1M count=16 2>/dev/null
SUM=$(vm owner sha256sum /tmp/seg | cut -d' ' -f1)
check "fork uploads first"   403 "$(code fork -T /etc/hosts $SEG)"
check "owner uploads"        200 "$(code owner -T /tmp/seg $SEG)"
check "owner overwrites"     412 "$(code owner -T /etc/hosts $SEG)"
check "owner deletes"        403 "$(code owner -X DELETE $SEG)"
check "fork overwrites"      403 "$(code fork -T /etc/hosts $SEG)"
check "fork reads"           403 "$(code fork $SEG)"
check "restore writes to it" 403 "$(code restore -T /etc/hosts ${SEG}x)"
check "restore reads it"     "$SUM" "$(vm restore curl -s $SEG | sha256sum | cut -d' ' -f1)"
check "no such segment"      404 "$(code restore ${SEG}y)"

echo "--- multipart, 6 MiB + 1 MiB"
BIG=$GW/$BUCKET/$WALG/basebackups_005/part_001.tar
vm owner sh -c 'head -c 6291456 /tmp/seg >/tmp/p1; tail -c 1048576 /tmp/seg >/tmp/p2; cat /tmp/p1 /tmp/p2 >/tmp/big'
multipart() { # prints the status of the final request
  local id e1 e2
  id=$(vm owner curl -s -X POST "$BIG?uploads" | sed -n 's/.*<UploadId>\(.*\)<\/UploadId>.*/\1/p')
  e1=$(vm owner curl -s -D- -o /dev/null -T /tmp/p1 "$BIG?partNumber=1&uploadId=$id" | tr -d '\r' | sed -n 's/^etag: //Ip')
  e2=$(vm owner curl -s -D- -o /dev/null -T /tmp/p2 "$BIG?partNumber=2&uploadId=$id" | tr -d '\r' | sed -n 's/^etag: //Ip')
  code owner -X POST --data-binary "<CompleteMultipartUpload><Part><PartNumber>1</PartNumber><ETag>$e1</ETag></Part><Part><PartNumber>2</PartNumber><ETag>$e2</ETag></Part></CompleteMultipartUpload>" "$BIG?uploadId=$id"
}
check "owner completes"       200 "$(multipart)"
check "owner completes again" 412 "$(multipart)"
check "content"               "$(vm owner sha256sum /tmp/big | cut -d' ' -f1)" "$(vm restore curl -s "$BIG" | sha256sum | cut -d' ' -f1)"

echo "--- list and path tricks, as the owner"
LIST="$GW/$BUCKET?list-type=2&delimiter=%2F&prefix="
check "own archive" "wal_005/000000010000000000000003" "$(vm owner curl -s "${LIST}$WALG/wal_005/" | grep -o '<Key>[^<]*' | sed "s|<Key>$WALG/||")"
check "whole bucket"  403 "$(code owner "${LIST}akuda/")"
check "own meta.json" 403 "$(code owner --path-as-is $GW/$BUCKET/$WALG/../meta.json)"
check "encoded slash" 403 "$(code owner --path-as-is $GW/$BUCKET/$WALG/..%2fmeta.json)"

echo "--- log and metrics"
docker logs $P-gw >"$TMP/log" 2>&1
check "bucket secret in the log" 0 "$(grep -c -e "$S3_SECRET" -e "$S3_KEY" "$TMP/log" || true)"
grep -m1 '"mch_fork".*put_object' "$TMP/log"
# The metrics are on the gateway's loopback only.
check "metrics from a VM" 000 "$(vm owner curl -s -o /dev/null -w '%{http_code}' -m 3 ${GW%:*}:9001/ || true)"
docker run --rm --network container:$P-gw $CURL -s http://127.0.0.1:9001/ | grep refused_writes

exit $failed
