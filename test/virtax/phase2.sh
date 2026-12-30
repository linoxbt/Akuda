#!/usr/bin/env bash
# Phase 2: data returns. A writer commits rows to a database in a virtax machine.
# The machine and all that it had on the server are destroyed under it, and
# `akuda restore` builds the database again from the real R2 bucket.
#
# Needs what phase1.sh needs, and `make build`. Run it on the server: the writer
# connects to the machine's private address. KEEP=1 leaves the machines (stopped)
# and the objects.
set -euo pipefail
: "${AKUDA_PG_DISK:?}" "${R2_ENDPOINT:?}" "${R2_BUCKET:?}" "${R2_KEY_ID:?}" "${R2_SECRET:?}"
cd "$(dirname "${BASH_SOURCE[0]}")/../.."
export AKUDA_PG_DISK R2_ENDPOINT R2_BUCKET R2_KEY_ID R2_SECRET AKUDA_GATEWAY=http://10.64.255.200:9000
ONLY_ME=${ONLY_ME:-$(ip route get 1.1.1.1 | grep -oP 'src \K\S+')/32} # this server, the only one that its ports let in
D=/var/lib/postgresql/data/pgdata
RUN=p2-$RANDOM; TMP=$(mktemp -d); LOG=$TMP/rows.log; failed=0; writer=; ALL=()
umask 077
id() { jq -r .id; }
rand() { head -c 400 /dev/urandom | tr -dc 0-9A-HJKMNP-TV-Z | head -c 24; }
LIN=lin_01$(rand); DB=db_01$(rand)
check() { if [[ "$3" == "$2" ]]; then echo "ok    $1: $3"; else echo "FAIL  $1: got '$3', want '$2'"; failed=1; fi; }
within() { local end=$((SECONDS + $1)); shift; until "$@" >/dev/null 2>&1; do ((SECONDS < end)) || return 1; sleep 0.5; done; }
operator() { local m=$1 p=$2; shift 2; curl -sS --fail-with-body --retry 3 -X "$m" --aws-sigv4 aws:amz:auto:s3 -K <(printf 'user = "%s:%s"\n' "$R2_KEY_ID" "$R2_SECRET") "$@" "$R2_ENDPOINT/$R2_BUCKET$p"; }
keys() { operator GET "?list-type=2&prefix=${1//\//%2F}" | grep -o '<Key>[^<]*' | sed 's/<Key>//' || true; }
create() { operator PUT "/$1" -H 'If-None-Match: *' --data-binary "$2" >/dev/null; }
yes_no() { "$@" >/dev/null 2>&1 && echo yes || echo no; }
utc() { date -u +%FT%T.%6NZ; }
show() { sed 's/^/      /' "$@"; }

# mine KIND LIST: IDs of what this run has on the server, by its name.
mine() { vx $1 list --json | jq -r --arg r "$RUN-" ".$2[] | select((.name // \"\") | startswith(\$r)) | .id"; }
onserver() { mine machine machines; mine disk disks; mine network networks; mine "secret store" stores; }
remove_all() { # [stop options]: everything of this run on the server
  local m x
  for m in $(mine machine machines); do vx machine stop "$m" --wait "$@" >/dev/null 2>&1 & done; wait $(jobs -p | grep -vx "${writer:-none}") || true
  for m in $(mine machine machines); do within 15 vx machine remove "$m" --disks all || echo "left: $m"; done
  for x in $(mine disk disks); do within 15 vx disk remove "$x" || echo "left: $x"; done
  for x in $(mine network networks); do within 5 vx network remove "$x" || echo "left: $x"; done
  for x in $(mine "secret store" stores); do within 5 vx secret store remove "$x" || echo "left: $x"; done
}
cleanup() {
  local m key n=0 lineages=$LIN
  [[ -z "$writer" ]] || kill "$writer" 2>/dev/null || true
  writer=
  ALL+=($(mine machine machines))
  # A restore gives the database a public port if it has none.
  for m in $(vx port list --json | jq -r --arg a "$DB" --arg b "${BIG:-none}" '.ports[] | select(.labels["akuda-db"] | . == $a or . == $b) | .id'); do vx port release "$m" >/dev/null; done
  if [[ "${KEEP:-}" == 1 ]]; then
    for m in $(mine machine machines); do vx machine stop "$m" --wait >/dev/null 2>&1 || true; done
    echo "--- kept: database $DB, machines $RUN-* (stopped), and their objects"
  else
    remove_all
    for m in $(printf '%s\n' "${ALL[@]}" | sort -u); do
      lineages+=" $(operator GET "/akuda/v1/machines/$m.json" 2>/dev/null | jq -r '.own // empty' 2>/dev/null || true)"
    done
    for key in akuda/v1/databases/$DB.json ${BIG:+akuda/v1/databases/$BIG.json} $(for m in $(printf '%s\n' "${ALL[@]}" | sort -u); do keys "akuda/v1/machines/$m.json"; done) \
      $(for m in $(tr ' ' '\n' <<<"$lineages" | grep . | sort -u); do keys "akuda/v1/lineages/$m/"; done); do
      operator DELETE "/$key" >/dev/null && n=$((n + 1))
    done
    echo "removed the $n objects of this run from the bucket"
  fi
  rm -rf "$TMP"
}
trap cleanup EXIT

machine() { vx machine list --json | jq -r --arg n "$RUN-$1" '.machines[] | select(.name == $n) | .id'; }
sql() { vx machine exec "$(machine "$1")" -- psql -h /var/run/postgresql -U postgres -d app -XAtc "$2"; }
url() { echo "postgres://app:$PASSWORD@$(vx machine get "$(machine "$1")" --json | jq -r '.shape.devices[] | select(.kind == "net").address'):5432/app?sslmode=require"; }
# restore NAME ARGS...: prints the exit code. The output goes to files.
restore() { local n=$1 c=0; shift; echo "\$ akuda restore shop --kit $(basename "${KIT:-kit.json}") --name $RUN-$n --from $ONLY_ME $*" >"$TMP/$n.err"; bin/akuda restore shop --kit "${KIT:-$TMP/kit.json}" --name "$RUN-$n" --from $ONLY_ME "$@" >"$TMP/$n.out" 2>>"$TMP/$n.err" || c=$?; echo $c; }
verify() { local n=$1 c=0; shift; echo "\$ writer verify --log rows.log $*" >"$TMP/result"; DATABASE_URL=$(url "$n") bin/writer verify --log "$LOG" "$@" >>"$TMP/result" 2>&1 || c=$?; echo $c; }
value() { grep "^$1  " "$TMP/result" | sed "s/^$1 *//"; }
current() { operator GET "/akuda/v1/databases/$DB.json" | jq -r .current_lineage; }
times() { show "$TMP/$1.out"; jq -r '"last commit \(.last_commit); seconds: \(.seconds | map_values(. * 10 | round / 10) | tojson)"' "$TMP/$1.out" | show; }
field() { jq -r ".$2" "$TMP/$1.out"; }

echo "--- database shop: $(vx version | cut -d, -f1), bucket on ${R2_ENDPOINT##*.r2.}"
KEY=$(head -c 32 /dev/urandom | od -An -tx1 | tr -d ' \n'); PASSWORD=$(rand)
printf %s "$KEY" >"$TMP/key"; printf %s "$PASSWORD" >"$TMP/password"
echo "{\"id\":\"$DB\",\"name\":\"shop\",\"key\":\"$KEY\"}" >"$TMP/kit.json"
STORE=$(vx secret store create --name "$RUN-shop" --secret key="$TMP/key" --secret password="$TMP/password" --json | id)
NET=$(vx network create --name "$RUN-shop" --json | id)
boot=$(vx disk copy "$AKUDA_PG_DISK" --name "$RUN-shop-boot" --json | id); data=$(vx disk create 5G --name "$RUN-shop-data" --json | id)
vx disk wait "$boot" >/dev/null 2>&1; vx disk wait "$data" >/dev/null 2>&1
M=$(vx machine create "$boot" --name "$RUN-shop" --memory 1G --net eth0="$NET" --egress eth0=none \
  --block data="$data:/var/lib/postgresql/data" --env PGDATA=$D --env AKUDA_GATEWAY=$AKUDA_GATEWAY --env AKUDA_BUCKET="$R2_BUCKET" \
  --env-secret WALG_LIBSODIUM_KEY="$STORE/key" --env-secret AKUDA_CLIENT_PASSWORD="$STORE/password" --wait --json --command akuda-entrypoint -- postgres 2>/dev/null | id)
ALL+=("$M")
check "programs and settings on the boot disk are those of this build" yes "$([[ "$(vx machine exec "$M" -- cat /usr/local/bin/akuda-{wal,entrypoint,verify} /etc/akuda/pg_hba.conf /docker-entrypoint-initdb.d/client.sql | sha256sum)" == "$(cat bin/akuda-wal images/postgres/{entrypoint,verify}.sh images/postgres/{pg_hba.conf,client.sql} | sha256sum)" ]] && echo yes || echo no)"
NOW=$(utc)
create "akuda/v1/lineages/$LIN/meta.json" "{\"id\":\"$LIN\",\"db\":\"$DB\",\"owner_machine\":\"$M\",\"reason\":\"create\",\"parent\":null,\"restored_to\":null,\"created_at\":\"$NOW\"}"
create "akuda/v1/databases/$DB.json" "{\"id\":\"$DB\",\"name\":\"shop\",\"pg_major\":17,\"cpus\":1,\"memory\":\"1G\",\"data_disk\":\"5G\",\"current_lineage\":\"$LIN\",\"history\":[{\"lineage\":\"$LIN\",\"from\":\"$NOW\"}]}"
create "akuda/v1/machines/$M.json" "{\"machine\":\"$M\",\"own\":\"$LIN\",\"read\":[],\"read_until\":null}"
tcp() { vx machine exec "$M" -- psql -h 127.0.0.1 -U postgres -c 'select 1'; }
within 60 tcp || { vx machine logs "$M" 2>&1 | tail -20; exit 1; }
echo "      machine $M, lineage $LIN"

test/certificate.sh vx machine exec "$M" -- # as akuda create does it
echo "--- a writer on the server, outside the machine, and a base backup under it"
touch "$LOG"
DATABASE_URL=$(url shop) bin/writer write --log "$LOG" --every 5ms >"$TMP/writer.out" 2>&1 & writer=$!
rows() { wc -l <"$LOG"; }
more() { [[ $(rows) -ge $1 ]]; }
within 20 more 200 || { cat "$TMP/writer.out"; exit 1; }
BEFORE=$(utc)
vx machine exec "$M" --user postgres -- akuda-wal backup >"$TMP/backup" 2>&1 && code=0 || code=$?
check "akuda-wal backup" 0 $code; show "$TMP/backup"
sleep 14 # longer than archive_timeout

echo "--- the machine is ended at once, without a shutdown, and all it had is removed"
echo "      last archived by then: $(sql shop "select last_archived_wal || ', ' || (now() - last_archived_time) || ' ago' from pg_stat_archiver")"
vx machine stop "$M" --force --wait >/dev/null 2>&1; LOST=$(date +%s%N)
kill -0 $writer 2>/dev/null && alive=yes || alive=no
remove_all --force
check "the writer was still trying" yes $alive
kill $writer; wait $writer || true; writer=
check "machines, disks, networks and secret stores of shop on the server" 0 "$(onserver | wc -l)"
echo "      $(rows) rows confirmed, the last at $(tail -1 "$LOG" | cut -d' ' -f2)"

echo "--- refused before anything is made"
check "a time in the future" 2 "$(restore no --at 2099-01-01T00:00:00Z)"; show "$TMP/no.err"
check "a time before the first backup" 2 "$(restore no --at "$BEFORE")"; show "$TMP/no.err"
check "made on the server" 0 "$(onserver | wc -l)"

# For later: a copy of the record, of a time when no machine of the database runs.
BIG=db_01$(rand)
operator GET "/akuda/v1/databases/$DB.json" | jq -c --arg id "$BIG" '.id = $id | .cpus = 999' >"$TMP/big.json"
create "akuda/v1/databases/$BIG.json" "$(cat "$TMP/big.json")"

echo "--- akuda restore shop --latest, and at the same time one with a wrong key"
echo "{\"id\":\"$DB\",\"name\":\"shop\",\"key\":\"$(tr 0-9a-f 1-9a-f0 <<<"$KEY")\"}" >"$TMP/badkit.json"
KIT=$TMP/badkit.json restore badkey --latest >"$TMP/badkey.code" & bad=$!
check "akuda restore --latest" 0 "$(restore latest --latest --json)"
UP=$(date +%s%N); show "$TMP/latest.err"; times latest
check "verify" 0 "$(verify latest)"; show "$TMP/result"
check "holes" 0 "$(value holes)"
check "seconds lost, at most 15" yes "$(value 'seconds lost' | awk '{print ($1 <= 15) ? "yes" : "no"}')"
echo "      from the loss to a verified, backed up database: $(((UP - LOST) / 1000000)) ms"
check "the record names the new lineage" "$(field latest lineage)" "$(current)"
check "takes writes" "INSERT 0 1" "$(sql latest "create table after_restore (n int); insert into after_restore values (1)" | tail -1)"
check "internet from the new machine" closed "$(vx machine exec "$(machine latest)" -- timeout 4 bash -c 'exec 3<>/dev/tcp/1.1.1.1/443' >/dev/null 2>&1 && echo open || echo closed)"

echo "--- akuda restore shop --at the time of a row in the middle"
ROW=$(($(value 'newest restored' | sed 's/.*, \([0-9]*\) rows/\1/') - 500)); T=$(sed -n "${ROW}p" "$LOG" | cut -d' ' -f2)
echo "      row $ROW, committed at $T"
check "the verifier refuses the --latest database for this time" 1 "$(verify latest --at "$T")"
echo "      it finds rows after the target: $(value 'after the target')"
check "without --replace, while the first restore runs here" 4 "$(restore beside --at "$T")"; show "$TMP/beside.err"
check "akuda restore --at --replace" 0 "$(restore at --at "$T" --replace --json)"; show "$TMP/at.err"; times at
check "verify --at" 0 "$(verify at --at "$T")"; show "$TMP/result"
check "holes" 0 "$(value holes)"
check "from the lineage that was current then" "$LIN" "$(field at from_lineage)"

echo "--- a machine that virtax refuses, after its disks were made"
jq --arg id "$BIG" '.id = $id' "$TMP/kit.json" >"$TMP/bigkit.json"
onserver | sort >"$TMP/before"
check "akuda restore" 1 "$(KIT=$TMP/bigkit.json restore big --latest)"; show "$TMP/big.err"
check "things it left on the server" 0 "$(onserver | sort | comm -13 "$TMP/before" - | wc -l)"

echo "--- restore the restored database, to a time after which nothing was committed"
sql at "insert into akuda_writer select max(n) + 1, now() from akuda_writer" >/dev/null
sleep 1; IDLE=$(utc); sleep 2
SEG=$(sql at "select pg_walfile_name(pg_current_wal_lsn())"); sql at "select pg_switch_wal()" >/dev/null
archived() { [[ "$(sql at "select last_archived_wal >= '$SEG' from pg_stat_archiver")" == t ]]; }
within 30 archived || true
KEPT=$(current)
check "akuda restore --at that time" 11 "$(restore idle --at "$IDLE" --replace)"; show "$TMP/idle.err"
check "says why, from the log of a machine that has stopped" yes "$(grep -q 'recovery ended before configured recovery target' "$TMP/idle.err" && echo yes || echo no)"
back() { [[ "$(sql at "select 1")" == 1 ]]; }
check "the database that --replace had stopped was started again" yes "$(yes_no within 90 back)"
wait $bad || true
check "the wrong key" 1 "$(cat "$TMP/badkey.code")"; show "$TMP/badkey.err"
check "the record after both" "$KEPT" "$(current)"
check "keys in the output of akuda" 0 "$(cat "$TMP"/*.err "$TMP"/*.out | grep -cF -e "$KEY" -e "$R2_SECRET" -e "$R2_KEY_ID" || true)"
# On the whole server, so no other test may run at the same time.
check "vx log followers left running" 0 "$(pgrep -fc 'vx machine logs .* --follow' || true)"

[[ $failed == 0 ]] && echo "PHASE 2 PASS" || { echo "PHASE 2 FAILED"; tail -5 "$TMP"/*.err "$TMP/backup" "$TMP/writer.out"; exit 1; }
