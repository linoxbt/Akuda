# Shared by the local tests: a gateway for a closed network of "VMs".
#
# The bucket is a stand-in (Versity), or the real R2 bucket in R2_BUCKET if
# AKUDA_TEST_R2=1. Callers are identified by a file in place of virtax, so what
# passes here is never a final result.
#
# On R2 each run makes its own lineages and machines, and removes only those.
# KEEP=1 leaves them for a look.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../.."

RUN=$$$RANDOM
P=akuda-t$RUN
M=mch_t$RUN
TMP=$(mktemp -d)
chmod 755 "$TMP"
SUBNET=172.31.$((RANDOM % 200 + 20))
# free_port FROM: a port of the 5000 from there that nothing listens on. Below
# 32768, where Linux takes ports for outgoing connections.
free_port() {
  local port
  while port=$((RANDOM % 5000 + $1)); (: <>/dev/tcp/127.0.0.1/$port) 2>/dev/null; do :; done
  echo $port
}
METRICS=127.0.0.1:$(free_port 20000)
GW=http://$SUBNET.1:9000
lineage() { echo "lin_01$(head -c 400 /dev/urandom | tr -dc 0-9A-HJKMNP-TV-Z | head -c 24)"; }
LIN_A=$(lineage)
LIN_B=$(lineage)
DB=db_t$RUN
failed=0
vms=0

if [[ "${AKUDA_TEST_R2:-}" == 1 ]]; then
  : "${R2_ENDPOINT:?}" "${R2_BUCKET:?}" "${R2_KEY_ID:?}" "${R2_SECRET:?}"
  R2_ENDPOINT=${R2_ENDPOINT%/}
  WHERE="real R2"
else
  R2_ENDPOINT=http://127.0.0.1:$(free_port 25000)
  R2_BUCKET=akuda-local
  R2_KEY_ID=local$RANDOM
  R2_SECRET=$(head -c 24 /dev/urandom | base64 | tr -dc A-Za-z0-9)
  WHERE="stand-in for R2, so this is a rehearsal"
fi
export R2_KEY_ID R2_SECRET # for docker -e NAME, which keeps the values off command lines
BUCKET=$R2_BUCKET

cleanup() {
  [[ -z "${writer:-}" ]] || kill $writer 2>/dev/null || true
  docker ps -aq --filter "name=^$P-" | xargs -r docker rm -fv >/dev/null 2>&1 || true
  docker network rm $P-vms >/dev/null 2>&1 || true
  docker rmi $P-gw:dev >/dev/null 2>&1 || true
  if [[ "${AKUDA_TEST_R2:-}" == 1 && "${KEEP:-}" != 1 ]]; then
    local prefix key n=0 lineages="$LIN_A $LIN_B"
    # A restore makes lineages of its own. The records of this run's machines
    # name them.
    for key in $(keys "akuda/v1/machines/${M}_"); do
      lineages+=" $(operator GET "/$key" | grep -o '"own":"lin_[0-9A-Z]*"' | cut -d'"' -f4)"
    done
    for prefix in $(printf 'akuda/v1/lineages/%s/ ' $(tr ' ' '\n' <<<"$lineages" | sort -u)) akuda/v1/databases/$DB akuda/v1/machines/${M}_; do
      for key in $(keys "$prefix"); do operator DELETE "/$key" >/dev/null && n=$((n + 1)); done
    done
    echo "removed the $n objects of this run from the bucket"
  fi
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

# operator METHOD PATH [CURL-ARGS...]: straight to the bucket, with its keys.
operator() {
  local method=$1 path=$2; shift 2
  curl -sS --fail-with-body --retry 10 --retry-connrefused --retry-delay 1 -X "$method" --aws-sigv4 aws:amz:auto:s3 \
    -K <(printf 'user = "%s:%s"\n' "$R2_KEY_ID" "$R2_SECRET") "$@" "$R2_ENDPOINT/$BUCKET$path"
}

# keys PREFIX: the first 1000 object keys under it.
keys() { operator GET "?list-type=2&prefix=${1//\//%2F}" | grep -o '<Key>[^<]*' | sed 's/<Key>//' || true; }

stack_up() {
  echo "--- bucket: $WHERE"
  # The VMs' network has no way out, like egress "none". The gateway runs on the
  # host and listens on the host's address in it, as a virtax host service does.
  # Another run can have the same subnet.
  until docker network create --internal --subnet $SUBNET.0/24 --gateway $SUBNET.1 $P-vms >/dev/null 2>"$TMP/net.err"; do
    grep -qi overlap "$TMP/net.err" || { cat "$TMP/net.err"; return 1; }
    SUBNET=172.31.$((RANDOM % 200 + 20)); GW=http://$SUBNET.1:9000
  done
  docker build -q -t $P-gw:dev --build-arg BINARY=akuda-gateway-dev -f images/gateway/Dockerfile . >/dev/null
  if [[ "${AKUDA_TEST_R2:-}" != 1 ]]; then
    # Another run can have taken the port since.
    until docker run -d --name $P-s3 -p "${R2_ENDPOINT#http://}:9000" -e ROOT_ACCESS_KEY=$R2_KEY_ID -e ROOT_SECRET_KEY="$R2_SECRET" \
      versity/versitygw:latest --port :9000 --region auto posix /tmp >/dev/null 2>"$TMP/s3.err"; do
      grep -q 'already in use\|already allocated' "$TMP/s3.err" || { cat "$TMP/s3.err"; return 1; }
      docker rm -fv $P-s3 >/dev/null
      R2_ENDPOINT=http://127.0.0.1:$(free_port 25000)
    done
    until curl -s -o /dev/null "$R2_ENDPOINT"; do sleep 0.2; done
    operator PUT "" --data-binary "<CreateBucketConfiguration><LocationConstraint>auto</LocationConstraint></CreateBucketConfiguration>" >/dev/null
  fi
  echo '{}' >"$TMP/callers.json"
  echo "{\"port\":9000,\"metrics_port\":${METRICS#*:},\"bucket\":\"$BUCKET\",\"endpoint\":\"$R2_ENDPOINT\"}" >"$TMP/config.json"
  echo "{\"network\":\"$P-vms\",\"subnet\":\"$SUBNET\",\"image\":\"$IMAGE\",\"callers\":\"$TMP/callers.json\",\"prefix\":\"$P-\",\"id_prefix\":\"${M}_\"}" >"$TMP/docker.json"
  # The container has its own CA list, and this machine may need another one and
  # a proxy to reach the internet.
  docker run -d --name $P-gw --network host -v "$TMP:/etc/akuda:ro" -e R2_KEY_ID -e R2_SECRET \
    -e HTTPS_PROXY -e NO_PROXY -v /etc/ssl/certs/ca-certificates.crt:/etc/ssl/certs/ca-certificates.crt:ro \
    $P-gw:dev --listen=$SUBNET.1 --config=/etc/akuda/config.json --worker=/none --dev-callers=/etc/akuda/callers.json >/dev/null
}

# add_vm NAME DOCKER-ARGS...: a container that the gateway knows as ${M}_NAME.
add_vm() {
  local name=$1 address; shift
  vms=$((vms + 1)); address=$SUBNET.$((vms + 9))
  sed -i "s|}\$|$([[ $vms -gt 1 ]] && echo ,)\"$address\":\"${M}_$name\"}|" "$TMP/callers.json"
  docker run -d --name $P-$name --network $P-vms --ip $address "$@" >/dev/null
}

vm() { local name=$1; shift; docker exec $P-$name "$@"; }

# add_pg NAME DOCKER-ARGS...: a VM with the Postgres image. VMKEY replaces KEY.
KEY=$(head -c 32 /dev/urandom | od -An -tx1 | tr -d ' \n')
IMAGE=akuda-postgres:local
echo "{\"id\":\"$DB\",\"name\":\"shop\",\"key\":\"$KEY\"}" >"$TMP/kit.json"
add_pg() {
  local name=$1; shift
  add_vm "$name" --init -e AKUDA_GATEWAY=$GW -e AKUDA_BUCKET=$BUCKET -e WALG_LIBSODIUM_KEY="${VMKEY-$KEY}" -e AKUDA_CLIENT_PASSWORD=local "$@"
}
started() { vm "$1" psql -h 127.0.0.1 -U postgres -c 'select 1'; }
give_certificate() { test/certificate.sh docker exec "$P-$1"; }
sql() { vm owner psql -U postgres -d app -XAtc "$1"; }
archived() { [[ "$(sql "select last_archived_wal >= '$1' from pg_stat_archiver")" == t ]]; }
# wal VM ARGS...: runs akuda-wal as Postgres does, and prints its exit code.
wal() { local name=$1 code=0; shift; docker exec -u postgres $P-$name akuda-wal "$@" >>"$TMP/wal.log" 2>&1 || code=$?; echo $code; }

# put_lineage LINEAGE OWNER
put_lineage() { operator PUT /akuda/v1/lineages/$1/meta.json --data-binary "{\"id\":\"$1\",\"owner_machine\":\"${M}_$2\"}"; }

# put_database LINEAGE FROM [ID]: the record of a database called "shop".
put_database() {
  local id=${3:-$DB}
  operator PUT /akuda/v1/databases/$id.json --data-binary "{\"id\":\"$id\",\"name\":\"shop\",\"pg_major\":17,\"cpus\":1,\"memory\":\"1G\",\"data_disk\":\"20G\",\"current_lineage\":\"$1\",\"history\":[{\"lineage\":\"$1\",\"from\":\"$2\"}]}"
}

# akuda ARGS...: the CLI as the operator runs it, with Docker for virtax.
akuda() {
  R2_ENDPOINT=$R2_ENDPOINT R2_BUCKET=$BUCKET AKUDA_GATEWAY=$GW AKUDA_DEV_DOCKER=$TMP/docker.json bin/akuda-dev "$@"
}

# restore MACHINE ARGS...: prints the exit code. The output goes to files.
restore() {
  local name=$1 code=0; shift
  akuda restore shop --kit "${KIT:-$TMP/kit.json}" --name "$name" --public "$@" >"$TMP/$name.out" 2>"$TMP/$name.err" || code=$?
  echo $code
}

# put_machine NAME OWN [READ [UNTIL]]
put_machine() {
  local read=[] until=null
  if [[ $# -gt 2 ]]; then read="[\"$3\"]"; until="\"${4:-$(date -u -d '+6 hours' +%FT%TZ)}\""; fi
  operator PUT /akuda/v1/machines/${M}_$1.json --data-binary "{\"machine\":\"${M}_$1\",\"own\":\"$2\",\"read\":$read,\"read_until\":$until}"
}

# current [ID]: the lineage that the database record names.
current() { operator GET /akuda/v1/databases/${1:-$DB}.json | grep -o '"current_lineage":"[^"]*"' | cut -d'"' -f4; }
machines() { keys akuda/v1/machines/${M}_ | wc -l; }

# shop_up DOCKER-ARGS...: the database "shop" on the machine owner, with a
# finished first backup.
shop_up() {
  stack_up
  put_lineage $LIN_A owner
  put_machine owner $LIN_A
  put_database $LIN_A "$(date -u +%FT%TZ)"
  add_pg owner "$@" $IMAGE
  within 60 started owner
  give_certificate owner
  sql "create extension pgcrypto; create table bulk (b bytea)" >/dev/null
  check "first backup" 0 "$(wal owner backup)"
}
# segment MEGABYTES: writes that much random data, ends the segment and prints
# its name.
segment() {
  sql "insert into bulk select gen_random_bytes(1024) from generate_series(1, $1 * 1000)" >/dev/null
  local name; name=$(sql "select pg_walfile_name(pg_current_wal_lsn())")
  sql "select pg_switch_wal()" >/dev/null
  echo $name
}
gateway_log() { docker logs $P-gw 2>&1; }

# The writer and its verifier.
LOG=$TMP/rows.log
url() { echo "postgres://app:local@$(docker inspect -f "{{(index .NetworkSettings.Networks \"$P-vms\").IPAddress}}" $P-$1):5432/app?sslmode=require"; }
start_writer() { # PAUSE
  touch "$LOG"
  DATABASE_URL=$(url owner) bin/writer write --log "$LOG" --every $1 >"$TMP/writer.out" 2>&1 & writer=$!
}
stop_writer() { local code=0; kill $writer; wait $writer || code=$?; check "writer stops when asked" 0 $code; }
# verify VM ARGS...: prints the exit code. The result goes to $TMP/result.
verify() { local vm=$1 code=0; shift; DATABASE_URL=$(url $vm) bin/writer verify --log "$LOG" "$@" >"$TMP/result" 2>&1 || code=$?; echo $code; }
result() { sed 's/^/      /' "$TMP/result"; }
value() { grep "^$1  " "$TMP/result" | sed "s/^$1 *//"; }
rows() { wc -l <"$LOG"; }
reach() { local n=$1; until [[ $(rows) -ge $n ]]; do sleep 0.1; done; }

# finish: ends a test, with what is needed to see why it failed.
finish() {
  [[ $failed == 0 ]] || { echo "--- log"; tail -n 8 "$TMP"/*.err "$TMP"/writer.out 2>/dev/null; docker logs --tail 15 $P-owner 2>&1; gateway_log | grep -v '"INFO"' | tail -5 | cut -c1-400; }
  exit $failed
}
