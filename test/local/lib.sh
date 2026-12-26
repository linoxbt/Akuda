# Shared by the local tests: a gateway between a closed network of "VMs" and a
# local stand-in for R2 (Versity). Callers are identified by a file in place of
# virtax. What passes here is a local check, not a final result.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../.."

P=akuda-t$$
TMP=$(mktemp -d)
chmod 755 "$TMP"
SUBNET=172.31.$((RANDOM % 200 + 20))
BUCKET=akuda-local
S3_KEY=local$RANDOM
S3_SECRET=$(head -c 24 /dev/urandom | base64 | tr -dc A-Za-z0-9)
LIN_A=lin_01JAAAAAAAAAAAAAAAAAAAAAAA
LIN_B=lin_01JBBBBBBBBBBBBBBBBBBBBBBB
GW=http://$SUBNET.2:9000
failed=0
vms=0

cleanup() {
  docker ps -aq --filter "name=^$P-" | xargs -r docker rm -fv >/dev/null 2>&1 || true
  docker network rm $P-vms $P-out >/dev/null 2>&1 || true
  docker rmi $P-gw:dev >/dev/null 2>&1 || true
  rm -rf "$TMP"
}
trap cleanup EXIT

# check NAME WANT GOT
check() {
  if [[ "$3" == "$2" ]]; then echo "ok    $1: $3"; else echo "FAIL  $1: got '$3', want '$2'"; failed=1; fi
}

# within SECONDS COMMAND...: waits until the command succeeds.
within() {
  local end=$((SECONDS + $1)); shift
  until "$@" >/dev/null 2>&1; do ((SECONDS < end)) || return 1; sleep 0.3; done
}

# operator METHOD KEY [BODY]: straight to the bucket, with the bucket's keys.
operator() {
  docker exec -i $P-op curl -sS --fail-with-body --retry 10 --retry-connrefused --retry-delay 1 -X "$1" \
    --aws-sigv4 aws:amz:auto:s3 --user "$S3_KEY:$S3_SECRET" ${3+--data-binary "$3"} "http://$P-s3:9000/$BUCKET$2"
}

stack_up() {
  # The VMs' network has no way out, like egress "none".
  docker network create --internal --subnet $SUBNET.0/24 $P-vms >/dev/null
  docker network create $P-out >/dev/null
  docker build -q -t $P-gw:dev --build-arg BINARY=akuda-gateway-dev -f images/gateway/Dockerfile . >/dev/null
  docker run -d --name $P-s3 --network $P-out -e ROOT_ACCESS_KEY=$S3_KEY -e ROOT_SECRET_KEY="$S3_SECRET" \
    versity/versitygw:latest --port :9000 --region auto posix /tmp >/dev/null
  docker run -d --name $P-op --network $P-out --entrypoint sleep curlimages/curl:latest 1800 >/dev/null
  operator PUT "" "<CreateBucketConfiguration><LocationConstraint>auto</LocationConstraint></CreateBucketConfiguration>" >/dev/null

  echo '{}' >"$TMP/callers.json"
  echo "{\"port\":9000,\"bucket\":\"$BUCKET\",\"endpoint\":\"http://$P-s3:9000\"}" >"$TMP/config.json"
  docker create --name $P-gw --network $P-vms --ip $SUBNET.2 -v "$TMP:/etc/akuda:ro" \
    -e R2_KEY_ID=$S3_KEY -e R2_SECRET="$S3_SECRET" $P-gw:dev \
    --listen=0.0.0.0 --config=/etc/akuda/config.json --worker=/none --dev-callers=/etc/akuda/callers.json >/dev/null
  docker network connect $P-out $P-gw
  docker start $P-gw >/dev/null
}

# add_vm NAME DOCKER-ARGS...: a container that the gateway knows as mch_NAME.
add_vm() {
  local name=$1 address; shift
  vms=$((vms + 1)); address=$SUBNET.$((vms + 9))
  sed -i "s|}\$|$([[ $vms -gt 1 ]] && echo ,)\"$address\":\"mch_$name\"}|" "$TMP/callers.json"
  docker run -d --name $P-$name --network $P-vms --ip $address "$@" >/dev/null
}

vm() { local name=$1; shift; docker exec $P-$name "$@"; }

# put_lineage LINEAGE OWNER
put_lineage() { operator PUT /akuda/v1/lineages/$1/meta.json "{\"id\":\"$1\",\"owner_machine\":\"mch_$2\"}"; }

# put_machine NAME OWN [READ [UNTIL]]
put_machine() {
  local read=[] until=null
  if [[ $# -gt 2 ]]; then read="[\"$3\"]"; until="\"${4:-$(date -u -d '+6 hours' +%FT%TZ)}\""; fi
  operator PUT /akuda/v1/machines/mch_$1.json "{\"machine\":\"mch_$1\",\"own\":\"$2\",\"read\":$read,\"read_until\":$until}"
}
