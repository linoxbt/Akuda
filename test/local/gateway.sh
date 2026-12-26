#!/usr/bin/env bash
# Runs the gateway in containers against a local stand-in for R2 (Versity).
#
# This is a local check, not a final result. Callers are identified by a file in
# place of virtax, and the bucket is not R2.
set -euo pipefail
cd "$(dirname "$0")/../.."

P=akuda-gw-$$
TMP=$(mktemp -d)
BUCKET=akuda-local
KEY_ID=local$RANDOM
SECRET=$(head -c 24 /dev/urandom | base64 | tr -dc A-Za-z0-9)
LIN_A=lin_01JAAAAAAAAAAAAAAAAAAAAAAA
LIN_B=lin_01JBBBBBBBBBBBBBBBBBBBBBBB
WALG=akuda/v1/lineages/$LIN_A/walg
CURL=curlimages/curl:latest
failed=0

cleanup() {
  docker rm -f $P-s3 $P-gw $P-owner $P-fork $P-restore $P-op >/dev/null 2>&1 || true
  docker network rm $P-vms $P-out >/dev/null 2>&1 || true
  docker rmi $P:dev >/dev/null 2>&1 || true
  rm -rf "$TMP"
}
trap cleanup EXIT

# check NAME WANT GOT
check() {
  if [[ "$3" == "$2" ]]; then echo "ok    $1: $3"; else echo "FAIL  $1: got '$3', want '$2'"; failed=1; fi
}

# The VMs' network has no way out, like egress "none".
docker network create --internal $P-vms >/dev/null
docker network create $P-out >/dev/null
docker build -q -t $P:dev --build-arg BINARY=akuda-gateway-dev -f images/gateway/Dockerfile . >/dev/null
docker run -d --name $P-s3 --network $P-out -e ROOT_ACCESS_KEY=$KEY_ID -e ROOT_SECRET_KEY="$SECRET" \
  versity/versitygw:latest --port :9000 --region auto posix /tmp >/dev/null
docker run -d --name $P-op --network $P-out --entrypoint sleep $CURL 600 >/dev/null
for vm in owner fork restore; do
  docker run -d --name $P-$vm --network $P-vms --entrypoint sleep $CURL 600 >/dev/null
done
ip() { docker inspect -f "{{(index .NetworkSettings.Networks \"$P-$2\").IPAddress}}" $P-$1; }

# operator METHOD KEY [BODY]: straight to the bucket with the bucket's keys.
operator() {
  docker exec $P-op curl -sS --fail-with-body --retry 10 --retry-connrefused --retry-delay 1 -X "$1" \
    --aws-sigv4 aws:amz:auto:s3 --user "$KEY_ID:$SECRET" ${3+--data-binary "$3"} "http://$P-s3:9000/$BUCKET$2"
}
operator PUT "" "<CreateBucketConfiguration><LocationConstraint>auto</LocationConstraint></CreateBucketConfiguration>" >/dev/null
operator PUT /akuda/v1/lineages/$LIN_A/meta.json "{\"id\":\"$LIN_A\",\"owner_machine\":\"mch_owner\"}"
operator PUT /akuda/v1/lineages/$LIN_B/meta.json "{\"id\":\"$LIN_B\",\"owner_machine\":\"mch_restore\"}"
operator PUT /akuda/v1/machines/mch_owner.json "{\"machine\":\"mch_owner\",\"own\":\"$LIN_A\",\"read\":[],\"read_until\":null}"
operator PUT /akuda/v1/machines/mch_restore.json \
  "{\"machine\":\"mch_restore\",\"own\":\"$LIN_B\",\"read\":[\"$LIN_A\"],\"read_until\":\"$(date -u -d '+6 hours' +%FT%TZ)\"}"

echo "{\"$(ip owner vms)\":\"mch_owner\",\"$(ip fork vms)\":\"mch_fork\",\"$(ip restore vms)\":\"mch_restore\"}" >"$TMP/callers.json"
echo "{\"port\":9000,\"bucket\":\"$BUCKET\",\"endpoint\":\"http://$P-s3:9000\"}" >"$TMP/config.json"
chmod 755 "$TMP"
docker create --name $P-gw --network $P-vms -v "$TMP:/etc/akuda:ro" -e R2_KEY_ID=$KEY_ID -e R2_SECRET="$SECRET" \
  $P:dev --listen=0.0.0.0 --config=/etc/akuda/config.json --worker=/none --dev-callers=/etc/akuda/callers.json >/dev/null
docker network connect $P-out $P-gw
docker start $P-gw >/dev/null
GW=http://$(ip gw vms):9000

vm() { local name=$1; shift; docker exec $P-$name "$@"; }
# code VM ARGS...: the HTTP status that a VM gets from the gateway.
code() { local name=$1; shift; vm "$name" curl -s -o /dev/null -w '%{http_code}' --retry 5 --retry-connrefused --retry-delay 1 "$@"; }

echo "--- who calls"
check "owner's identity"   "{\"machine\":\"mch_owner\",\"own\":\"$LIN_A\",\"read\":[]}" "$(vm owner curl -s --retry 5 --retry-connrefused --retry-delay 1 $GW/whoami)"
check "fork's identity"    '{"machine":"mch_fork","own":null,"read":[]}' "$(vm fork curl -s $GW/whoami)"
check "restore's identity" "{\"machine\":\"mch_restore\",\"own\":\"$LIN_B\",\"read\":[\"$LIN_A\"]}" "$(vm restore curl -s $GW/whoami)"
check "caller not in the map" 403 "$(docker exec $P-op curl -s -o /dev/null -w '%{http_code}' http://$P-gw:9000/whoami)"

echo "--- a VM has no way round the gateway"
check "owner straight to the bucket" 000 "$(vm owner curl -s -o /dev/null -w '%{http_code}' -m 3 http://$(ip s3 out):9000/ || true)"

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
check "bucket secret in the log" 0 "$(grep -c -e "$SECRET" -e "$KEY_ID" "$TMP/log" || true)"
grep -m1 '"mch_fork".*put_object' "$TMP/log"
# The metrics are on the gateway's loopback only.
check "metrics from a VM" 000 "$(vm owner curl -s -o /dev/null -w '%{http_code}' -m 3 ${GW%:*}:9001/ || true)"
docker run --rm --network container:$P-gw $CURL -s http://127.0.0.1:9001/ | grep refused_writes

exit $failed
