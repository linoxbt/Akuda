# Shared by the failure tests on virtax. Each test creates its own database with
# `akuda create`, on the real cluster and the real bucket, breaks one thing,
# checks the result and removes what it made. KEEP=1 leaves it.
#
# Needs `make build`, vx signed in to the cluster (VIRTAX_API, VIRTAX_API_KEY),
# AKUDA_PG_DISK, R2_ENDPOINT, R2_BUCKET, R2_KEY_ID and R2_SECRET. Runs on the
# server, because the writer connects to machines' private addresses. F6 and F7
# stop the gateway for all databases, so nothing else may run then.
set -euo pipefail
: "${AKUDA_PG_DISK:?}" "${R2_ENDPOINT:?}" "${R2_BUCKET:?}" "${R2_KEY_ID:?}" "${R2_SECRET:?}"
cd "$(dirname "${BASH_SOURCE[0]}")/../.."
umask 077
TEST=$(basename "$0" .sh); RUN=$TEST-$RANDOM; NAME=$RUN-shop
TMP=$(mktemp -d); LOG=$TMP/rows.log; KIT=$TMP/kit.json
export AKUDA_PG_DISK R2_ENDPOINT R2_BUCKET R2_KEY_ID R2_SECRET AKUDA_GATEWAY=http://10.64.255.200:9000
export XDG_STATE_HOME=$TMP/state
ONLY_ME=${ONLY_ME:-$(ip route get 1.1.1.1 | grep -oP 'src \K\S+')/32} # this server: nobody outside the server gets through the ports of a test
GATEWAY=/opt/akuda/akuda-gateway
GATEWAY_LOG=/var/lib/virtax/services/host/akuda-gateway/log
failed=0; writer=; sampler=; DBS=(); LINS=()

check() { if [[ "$3" == "$2" ]]; then echo "ok    $1: $3"; else echo "FAIL  $1: got '$3', want '$2'"; failed=1; fi; }
# within SECONDS COMMAND...: waits until the command succeeds.
within() { local end=$((SECONDS + $1)); shift; until "$@" >/dev/null 2>&1; do ((SECONDS < end)) || return 1; sleep 0.3; done; }
yes_no() { "$@" >/dev/null 2>&1 && echo yes || echo no; }
show() { sed 's/^/      /' "$@"; }
utc() { date -u +%FT%T.%6NZ; }
rand() { head -c 400 /dev/urandom | tr -dc 0-9A-HJKMNP-TV-Z | head -c 24; }

# operator METHOD PATH [CURL-ARGS...]: straight to the bucket, with its keys.
operator() { local m=$1 p=$2; shift 2; curl -sS --fail-with-body --retry 3 -X "$m" --aws-sigv4 aws:amz:auto:s3 -K <(printf 'user = "%s:%s"\n' "$R2_KEY_ID" "$R2_SECRET") "$@" "$R2_ENDPOINT/$R2_BUCKET$p"; }
# keys PREFIX: the first 1000 object keys under it.
keys() { operator GET "?list-type=2&prefix=${1//\//%2F}" | grep -o '<Key>[^<]*' | sed 's/<Key>//' || true; }

# mine KIND LIST: IDs of what this run has on the server, by its name.
mine() { vx $1 list --json | jq -r --arg r "$RUN-" ".$2[] | select((.name // \"\") | startswith(\$r)) | .id"; }
onserver() { mine machine machines; mine port ports; mine point points; mine disk disks; mine network networks; mine "secret store" stores; }
machines() { mine machine machines | wc -l; }
machine() { vx machine list --json | jq -r --arg n "$RUN-$1" '.machines[] | select(.name == $n) | .id'; }
running() { [[ "$(vx machine get "$1" --json | jq -r .phase)" == running ]]; }
# remove_machines ID...: at once, as if the server had died, with their disks.
remove_machines() {
  local m jobs=()
  for m in "$@"; do { vx machine stop "$m" --force --wait >/dev/null 2>&1 || true; within 15 vx machine remove "$m" --disks all || echo "left: $m"; } & jobs+=($!); done
  [[ ${#jobs[@]} == 0 ]] || wait "${jobs[@]}"
}
port_of() { vx port list --json | jq -c --arg d "$1" '.ports[] | select(.labels["akuda-db"] == $d)'; } # DATABASE-ID

# belongings MACHINE...: the keys of all objects in the bucket that belong to this
# run: what is filed under its databases, every lineage that names one of them, and
# the records of its machines.
belongings() {
  local db lineage lineages dbs
  lineages=$(operator GET "?list-type=2&delimiter=%2F&prefix=akuda%2Fv1%2Flineages%2F") || return 1
  dbs=$(printf '%s\n' "${DBS[@]}" | sort -u | grep . || true)
  { printf 'akuda/v1/machines/%s.json\n' "$@" | sort -u | while read -r key; do keys "$key"; done
    for db in $dbs; do keys "akuda/v1/databases/$db.json"; keys "akuda/v1/drills/$db/"; done
    { grep -o '<Prefix>[^<]*/lin_[^<]*' <<<"$lineages" || true; } | sed 's/<Prefix>//' | while read -r lineage; do
      db=$(operator GET "/${lineage}meta.json" 2>/dev/null | jq -r .db 2>/dev/null || true)
      if [[ -n "$db" ]] && grep -qxF "$db" <<<"$dbs"; then
        keys "$lineage"
        # Its owner can be gone from the server by now.
        keys "akuda/v1/machines/$(operator GET "/${lineage}meta.json" | jq -r .owner_machine).json"
      fi
    done
    # Copies that a test made have no meta.json.
    for lineage in $(printf '%s\n' "${LINS[@]}" | sort -u); do keys "akuda/v1/lineages/$lineage/"; done
  } | sort -u
}
cleanup() {
  local code=${CODE:-$?} m x key all left
  [[ -z "$writer" ]] || kill $writer 2>/dev/null || true
  gateway_start
  if [[ "${KEEP:-}" == 1 ]]; then echo "--- kept: $RUN-*"; exit $code; fi
  all=$(mine machine machines)
  remove_machines $all
  for x in $(mine port ports); do vx port release "$x" >/dev/null || echo "left: $x"; done
  for x in $(mine point points); do within 15 vx point remove "$x" || echo "left: $x"; done
  for x in $(mine disk disks); do within 15 vx disk remove "$x" || echo "left: $x"; done
  for x in $(mine network networks); do within 5 vx network remove "$x" || echo "left: $x"; done
  for x in $(mine "secret store" stores); do within 5 vx secret store remove "$x" || echo "left: $x"; done
  export -f operator
  belongings $all "${OWNERS[@]}" >"$TMP/objects"
  xargs -r -P 8 -I{} bash -c 'operator DELETE "/{}" >/dev/null 2>&1 || echo "left: {}"' <"$TMP/objects" >"$TMP/left"
  if [[ "${LOCKED:-}" == 1 ]]; then # the lock keeps these, whoever asks
    grep -v '^left: akuda/v1/lineages/' "$TMP/left" || true
    echo "still locked, so they stay until their lock ends: $(grep -c '^left: akuda/v1/lineages/' "$TMP/left" || true) objects"
    left=$(belongings $all "${OWNERS[@]}" | grep -vc '^akuda/v1/lineages/' || true)
  else cat "$TMP/left"; left=$(belongings $all "${OWNERS[@]}" | wc -l); fi
  echo "removed: $(($(wc -l <"$TMP/objects") - $(wc -l <"$TMP/left"))) objects. Left in the bucket: $left, and on the server: $(onserver | wc -l)"
  [[ $left == 0 && $(onserver | wc -l) == 0 ]] || { echo "CLEANUP FAILED"; [[ $code != 0 ]] || code=1; }
  rm -rf "$TMP"
  exit $code
}
OWNERS=()
trap cleanup EXIT

# The gateway is a virtax host service, which the worker starts again when it
# ends. It stays away while its program is not there.
gateway_pid() { pgrep -f "^$GATEWAY " | head -1; }
gateway_up() { curl -s -m 1 -o /dev/null http://127.0.0.1:9001/; }
gateway_stop() {
  local pid; pid=$(gateway_pid)
  sudo mv $GATEWAY $GATEWAY.away; sudo kill -9 "$pid"
  while [[ -e /proc/$pid ]]; do sleep 0.01; done
  outage_watch
}
# While the gateway is away, it is asked twice a second at both of its addresses,
# until its program is put back. A line has the time in ms and what each answered:
# 000 is no answer.
outage_watch() {
  while true; do
    printf '%s %s %s\n' "$(date +%s%3N)" "$(curl -s -m 1 -o /dev/null -w '%{http_code}' http://127.0.0.1:9001/)" "$(curl -s -m 1 -o /dev/null -w '%{http_code}' $AKUDA_GATEWAY/)"
    sleep 0.45
  done >"$TMP/outage" & sampler=$!
}
outage_check() {
  kill $sampler; wait $sampler 2>/dev/null || true; sampler=
  awk '$3 == "" {next} {n++; if ($2 != "000") a++; if ($3 != "000") b++; if (n == 1) first = $1; else if ($1 - last > gap) gap = $1 - last; last = $1}
    END {printf "%d %d %d %.1f %.1f\n", n, a, b, (last - first) / 1000, gap / 1000}' "$TMP/outage" >"$TMP/outage.sum"
  local tries a b span gap; read -r tries a b span gap <"$TMP/outage.sum"
  echo "      asked $tries times over $span s at each of its 2 addresses, at most $gap s apart"
  check "answers from the gateway while it was stopped" 0 $((a + b))
  check "it was asked often enough to notice (3 times or more, never over 3 s apart)" yes "$(awk -v n=$tries -v g=$gap 'BEGIN {print (n >= 3 && g <= 3) ? "yes" : "no"}')"
}
gateway_start() {
  [[ -e $GATEWAY.away ]] || return 0
  local start
  [[ -z "$sampler" ]] || outage_check
  start=$(date +%s%N)
  sudo mv $GATEWAY.away $GATEWAY
  within 90 gateway_up || { echo "the gateway did not come back"; failed=1; }
  echo "      the gateway answers again $((($(date +%s%N) - start) / 1000000)) ms after its program was put back"
}
# gateway_log PATTERN: this run's requests, since the test began.
LOG_START=$(sudo stat -c %s $GATEWAY_LOG)
gateway_log() { sudo tail -c +$((LOG_START + 1)) $GATEWAY_LOG | grep "$1" || true; }

# shop_up: the database, made by akuda create. Sets DB, LIN, M and PASSWORD.
shop_up() {
  local code=0
  echo "--- database $NAME: $(vx version | cut -d, -f1), bucket on ${R2_ENDPOINT##*.r2.}"
  echo "\$ akuda create $NAME --disk ${DISK:-5G} --from ${FROM:-$ONLY_ME} --kit kit.json --kit-saved --json"
  bin/akuda create "$NAME" --disk "${DISK:-5G}" --from "${FROM:-$ONLY_ME}" --kit "$KIT" --kit-saved --json >"$TMP/create.out" 2>"$TMP/create.err" || code=$?
  check "akuda create" 0 $code
  [[ $code == 0 ]] || { show "$TMP/create.err"; exit 1; }
  shop_is "$TMP/create.out"
  check "programs and settings in the machine are those of this build" yes "$([[ "$(vx machine exec "$M" -- cat /usr/local/bin/akuda-{wal,guest,entrypoint,verify} /etc/akuda/{postgresql,pg_hba}.conf /docker-entrypoint-initdb.d/client.sql | sha256sum)" == "$(cat bin/akuda-{wal,guest} images/postgres/{entrypoint,verify}.sh images/postgres/{akuda,pg_hba}.conf images/postgres/client.sql | sha256sum)" ]] && echo yes || echo no)"
  sql "create extension pgcrypto; create table bulk (b bytea); alter table bulk owner to app" >/dev/null
}
shop_is() { # FILE: the JSON that akuda create printed
  DB=$(jq -r .database "$1"); LIN=$(jq -r .lineage "$1"); M=$(jq -r .machine "$1"); PASSWORD=$(jq -r .password "$1")
  DBS+=("$DB"); LINS+=("$LIN"); OWNERS+=("$M")
  echo "      $DB, machine $M, lineage $LIN, $(jq -r '.seconds | . * 10 | round / 10' "$1") s"
}
# lose_shop: ends the owner without a shutdown and removes it and its disks.
lose_shop() {
  echo "--- the machine is ended without a shutdown, and it and its disks are removed"
  remove_machines "$M"
}

# in_machine MACHINE -- COMMAND...
in_machine() { vx machine exec "$@"; }
# on MACHINE STATEMENT: as the superuser, inside the machine, in the clients' database.
on() { in_machine "$1" -- psql -h /var/run/postgresql -U postgres -d app -XAtc "$2"; }
sql() { on "$M" "$1"; }
archived() { [[ "$(sql "select last_archived_wal >= '$1' from pg_stat_archiver")" == t ]]; }
# segment MEGABYTES: writes that much random data, ends the segment and prints its name.
segment() {
  sql "insert into bulk select gen_random_bytes(1024) from generate_series(1, $1 * 1000)" >/dev/null
  local name; name=$(sql "select pg_walfile_name(pg_current_wal_lsn())")
  sql "select pg_switch_wal()" >/dev/null
  echo "$name"
}

# restore NAME ARGS...: prints the exit code. The output goes to files, and so
# does the whole log of the machine, which virtax forgets when it stops.
# OF and KIT choose another database.
restore() {
  local n=$1 c=0 follower; shift
  echo "\$ akuda restore ${OF:-$NAME} --kit $(basename "$KIT") --name $RUN-$n --from $ONLY_ME $*" >"$TMP/$n.err"
  follow "$n" & follower=$!
  bin/akuda restore "${OF:-$NAME}" --kit "$KIT" --name "$RUN-$n" --from $ONLY_ME "$@" >"$TMP/$n.out" 2>>"$TMP/$n.err" || c=$?
  sleep 1; pkill -P $follower 2>/dev/null || true; kill $follower 2>/dev/null || true; wait $follower 2>/dev/null || true
  echo $c
}
follow() { # NAME
  local m=
  until m=$(machine "$1") && [[ -n "$m" ]] && running "$m" 2>/dev/null; do sleep 0.3; done
  vx machine logs "$m" --follow >"$TMP/$1.log" 2>&1
}
# promoted NAME: whether Postgres on a restored machine ended recovery. The log
# must show that it began, or the answer would mean nothing. A promoted database
# would also have archived something.
promoted() {
  local lineage; lineage=$(operator GET "/akuda/v1/machines/$(machine "$1").json" | jq -r .own)
  if ! grep -q 'starting .*recovery' "$TMP/$1.log"; then echo "unknown, no recovery in its log"
  elif grep -q 'selected new timeline\|archive recovery complete' "$TMP/$1.log" || [[ -n "$(keys "akuda/v1/lineages/$lineage/walg/")" ]]; then echo yes
  else echo no; fi
}
current() { operator GET "/akuda/v1/databases/${1:-$DB}.json" | jq -r .current_lineage; }
port_to() { port_of "${1:-$DB}" | jq -r '.to.machine // "nowhere"'; }
status() { bin/akuda status "$NAME" --json; }

# put_from MACHINE KEY: a PUT to the gateway without any of Akuda's programs, and
# the first line of its answer.
put_from() {
  in_machine "$1" -- bash -c "exec 3<>/dev/tcp/10.64.255.200/9000; printf 'PUT /$R2_BUCKET/$2 HTTP/1.1\r\nHost: gw\r\nContent-Length: 1\r\nConnection: close\r\n\r\nx' >&3; head -1 <&3" | tr -d '\r'
}
# let_through MACHINE: how many of its writes the gateway let through.
let_through() { gateway_log "\"$1\"" | jq -r 'select(.decision == "allow" and (.action | test("^(whoami|get_object|head_object|list)") | not)) | .action' | wc -l; }
# login MACHINE PASSWORD: rows that a client writes over the network with it.
login() { local log=$TMP/login-$RANDOM; touch "$log"; DATABASE_URL=$(PASSWORD=$2 url "$1") timeout 20 bin/writer write --log "$log" --for 4s >"$TMP/login" 2>&1 || true; wc -l <"$log"; }

start_writer() { # PAUSE
  touch "$LOG"
  DATABASE_URL=$(url "$M") bin/writer write --log "$LOG" --every "$1" >"$TMP/writer.out" 2>&1 & writer=$!
}
stop_writer() { local c=0; kill "$writer"; wait "$writer" || c=$?; writer=; check "the writer stops when asked" 0 $c; }
url() { echo "postgres://app:$PASSWORD@$(vx machine get "$1" --json | jq -r '.shape.devices[] | select(.kind == "net").address'):5432/app?sslmode=require"; }
rows() { wc -l <"$LOG"; }
reach() { local end=$((SECONDS + 60)); until [[ $(rows) -ge $1 ]]; do ((SECONDS < end)) || { echo "the writer is stuck:"; tail -3 "$TMP/writer.out"; exit 1; }; sleep 0.05; done; }
# verify NAME ARGS...: prints the exit code. The result goes to $TMP/result.
verify() { local n=$1 c=0; shift; echo "\$ writer verify --log rows.log $*" >"$TMP/result"; DATABASE_URL=$(url "$(machine "$n")") bin/writer verify --log "$LOG" "$@" >>"$TMP/result" 2>&1 || c=$?; echo $c; }
value() { grep "^$1  " "$TMP/result" | sed "s/^$1 *//"; }
# whole NAME ARGS...: checks that a restored database has every confirmed row.
whole() {
  local n=$1
  check "verify" 0 "$(verify "$@")"; show "$TMP/result"
  check "rows lost" 0 "$(value 'rows lost')"
  check "holes" 0 "$(value holes)"
}

finish() {
  if [[ $failed == 0 ]]; then echo "${TEST^^} PASS"; else
    echo "${TEST^^} FAILED"; tail -n 8 "$TMP"/*.err "$TMP"/writer.out 2>/dev/null || true
  fi
  exit $failed
}
