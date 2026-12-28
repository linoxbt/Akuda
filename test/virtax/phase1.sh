#!/usr/bin/env bash
# Phase 1: data leaves the server. A database in a virtax machine with egress
# "none" ships an encrypted base backup and its WAL to the real R2 bucket.
#
# Needs: VIRTAX_API and VIRTAX_API_KEY, the akuda-gateway host service,
# AKUDA_PG_DISK (see deploy/postgres-disk.sh), and the bucket's R2_ENDPOINT,
# R2_BUCKET, R2_KEY_ID and R2_SECRET. Run it on the server, because it reads the
# gateway's log. KEEP=1 leaves the machine's disks and the objects.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../.."
: "${AKUDA_PG_DISK:?}" "${R2_ENDPOINT:?}" "${R2_BUCKET:?}" "${R2_KEY_ID:?}" "${R2_SECRET:?}"
GW=http://10.64.255.200:9000
GWLOG=/var/lib/virtax/services/host/akuda-gateway/log
D=/var/lib/postgresql/data/pgdata
RUN=p1-$RANDOM; TMP=$(mktemp -d); failed=0; MACHINES=()
id() { jq -r .id; }
rand() { head -c 400 /dev/urandom | tr -dc 0-9A-HJKMNP-TV-Z | head -c 24; }
LIN=lin_01$(rand); DB=db_01$(rand); ROOT=akuda/v1/lineages/$LIN
check() { if [[ "$3" == "$2" ]]; then echo "ok    $1: $3"; else echo "FAIL  $1: got '$3', want '$2'"; failed=1; fi; }
within() { local end=$((SECONDS + $1)); shift; until "$@" >/dev/null 2>&1; do ((SECONDS < end)) || return 1; sleep 0.5; done; }
operator() { local m=$1 p=$2; shift 2; curl -sS --fail-with-body --retry 3 -X "$m" --aws-sigv4 aws:amz:auto:s3 -K <(printf 'user = "%s:%s"\n' "$R2_KEY_ID" "$R2_SECRET") "$@" "$R2_ENDPOINT/$R2_BUCKET$p"; }
objects() { operator GET "?list-type=2&prefix=${1//\//%2F}" | sed 's/<Contents>/\n/g' | sed -n 's|.*<Key>\([^<]*\)</Key>.*<Size>\([0-9]*\)</Size>.*|\2 \1|p'; }
create() { operator PUT "/$1" -H 'If-None-Match: *' --data-binary "$2" >/dev/null; }

cleanup() {
  local m d n=0 key
  for m in "${MACHINES[@]}"; do vx machine stop "$m" --wait >/dev/null 2>&1 || true; done
  if [[ "${KEEP:-}" == 1 ]]; then
    echo "--- kept: database $DB, machine ${MACHINES[0]:-} (stopped), objects under $ROOT"
  else
    for m in "${MACHINES[@]}"; do within 15 vx machine remove "$m" --disks all || echo "left: $m"; done
    [[ -z "${NET:-}" ]] || vx network remove "$NET" >/dev/null || true
    [[ -z "${STORE:-}" ]] || vx secret store remove "$STORE" >/dev/null || true
    for key in $(objects "$ROOT/" | cut -d' ' -f2) $(for m in "${MACHINES[@]}"; do objects "akuda/v1/machines/$m.json" | cut -d' ' -f2; done); do
      operator DELETE "/$key" >/dev/null && n=$((n + 1))
    done
    echo "removed the $n objects of this run from the bucket"
  fi
  rm -rf "$TMP"
}
trap cleanup EXIT

machine() { # NAME [ARGS...]: like `akuda create` will do
  local name=$1 boot data; shift
  boot=$(vx disk copy "$AKUDA_PG_DISK" --name "$name-boot" --json | id); data=$(vx disk create 5G --name "$name-data" --json | id)
  vx disk wait "$boot" >/dev/null 2>&1; vx disk wait "$data" >/dev/null 2>&1
  vx machine create "$boot" --name "$name" --memory 1G --net eth0="$NET" --egress eth0=none \
    --block data="$data:/var/lib/postgresql/data" --env PGDATA=$D --env AKUDA_GATEWAY=$GW --env AKUDA_BUCKET="$R2_BUCKET" \
    --env-secret WALG_LIBSODIUM_KEY="$STORE/key" --env-secret AKUDA_CLIENT_PASSWORD="$STORE/password" --wait --json "$@" 2>/dev/null | id
}
x() { vx machine exec "$M" "$@"; }
logs() { vx machine logs "$M" 2>&1; } # what the machine wrote to stderr comes on stderr
sql() { x -- psql -h /var/run/postgresql -U postgres -d app -XAtc "$1"; }
started() { x -- psql -h 127.0.0.1 -U postgres -c 'select 1'; }
archived() { [[ "$(sql "select last_archived_wal >= '$1' from pg_stat_archiver")" == t ]]; }

echo "--- a database machine: $(vx version | cut -d, -f1), $(uname -r), bucket on ${R2_ENDPOINT##*.r2.}"
umask 077
head -c 32 /dev/urandom | od -An -tx1 | tr -d ' \n' >"$TMP/key"; printf %s "$(rand)" >"$TMP/password"
STORE=$(vx secret store create --name "$RUN" --secret key="$TMP/key" --secret password="$TMP/password" --json | id)
NET=$(vx network create --name "$RUN" --json | id)
M=$(machine "$RUN-shop" --command akuda-entrypoint -- postgres); MACHINES+=("$M")
vx machine get "$M" | grep -E ' ID|Memory|boot|data|eth0'
check "programs and settings on the boot disk are those of this build" yes "$([[ "$(vx machine exec "$M" -- cat /usr/local/bin/akuda-{wal,entrypoint,verify} /etc/akuda/pg_hba.conf /docker-entrypoint-initdb.d/client.sql | sha256sum)" == "$(cat bin/akuda-wal images/postgres/{entrypoint,verify}.sh images/postgres/{pg_hba.conf,client.sql} | sha256sum)" ]] && echo yes || echo no)"
waits() { logs | grep 'owns no lineage yet'; }
within 20 waits || true
echo "      its log: $(logs | tail -1)"
check "waits while it has no role" no "$(x -- test -e $D/PG_VERSION && echo yes || echo no)"
create "$ROOT/meta.json" "{\"id\":\"$LIN\",\"db\":\"$DB\",\"owner_machine\":\"$M\",\"reason\":\"create\",\"parent\":null,\"restored_to\":null,\"created_at\":\"$(date -u +%FT%TZ)\"}"
create "akuda/v1/machines/$M.json" "{\"machine\":\"$M\",\"own\":\"$LIN\",\"read\":[],\"read_until\":null}"
within 60 started || { logs | tail -20; exit 1; }
echo "      its log: $(logs | grep -m1 'owns lineage')"
check "Postgres" "17.12, archive_mode on, archive_timeout 10s" "$(sql "select split_part(current_setting('server_version'),' ',1) || ', archive_mode ' || current_setting('archive_mode') || ', archive_timeout ' || current_setting('archive_timeout')")"
check "internet from the machine" closed "$(x -- timeout 4 bash -c 'exec 3<>/dev/tcp/1.1.1.1/443' >/dev/null 2>&1 && echo open || echo closed)"

echo "--- base backup"
sql "create extension pgcrypto; create table notes (id bigserial, at timestamptz default now(), t text, b bytea)" >/dev/null
fill() { sql "insert into notes (t, b) select 'akuda-plaintext-marker', gen_random_bytes(1024) from generate_series(1, $1)" >/dev/null; }
fill 20000
T=$(date +%s%N)
x --user postgres -- akuda-wal backup >"$TMP/backup" 2>&1 && code=0 || code=$?
check "akuda-wal backup" 0 $code
echo "      took $((($(date +%s%N) - T) / 1000000)) ms"; sed 's/^/      /' "$TMP/backup"

echo "--- WAL, through Postgres's own archive_command"
for _ in 1 2 3 4 5 6 7 8 9 10 11; do fill 6000; SEG=$(sql "select pg_walfile_name(pg_current_wal_lsn())"); sql "select pg_switch_wal()" >/dev/null; done
within 90 archived "$SEG" || true
check "archived up to $SEG" t "$(sql "select last_archived_wal >= '$SEG' from pg_stat_archiver")"
sql "insert into notes (t) values ('one small write')" >/dev/null; SEG=$(sql "select pg_walfile_name(pg_current_wal_lsn())")
T=$(date +%s%N); within 40 archived "$SEG" || true
echo "      one small write, no switch by hand: in the bucket after $((($(date +%s%N) - T) / 1000000)) ms"
sql "select 'pg_stat_archiver: ' || archived_count || ' archived, ' || failed_count || ' failed, last ' || last_archived_wal from pg_stat_archiver" | sed 's/^/      /'
check "failed pushes" 0 "$(sql "select failed_count from pg_stat_archiver")"

echo "--- in the bucket, as the operator sees it"
objects "$ROOT/" | tee "$TMP/objects" | awk '{printf "      %10d  %s\n", $1, $2}'
grep -o 'wal_005/[0-9A-F]\{24\}\.zst' "$TMP/objects" | cut -c9-32 | sort >"$TMP/wal"
check "finished base backups" 1 "$(grep -c stop_sentinel "$TMP/objects")"
check "at least 10 WAL segments" yes "$([[ $(wc -l <"$TMP/wal") -ge 10 ]] && echo yes || echo no)"
check "gaps between them" 0 "$(while read -r s; do echo $((16#${s:8:8} * 256 + 16#${s:16:8})); done <"$TMP/wal" | awk 'NR > 1 && $1 != p + 1 {n++} {p = $1} END {print n + 0}')"

echo "--- encrypted, and no keys where they must not be"
S=$(sed -n 5p "$TMP/wal")
operator GET "/$ROOT/walg/wal_005/$S.zst" -o "$TMP/object"
check "first bytes of an object are a zstd header" no "$([[ "$(head -c4 "$TMP/object" | od -An -tx1 | tr -d ' ')" == 28b52ffd ]] && echo yes || echo no)"
inside() { x -- bash -c 'cat /proc/[0-9]*/environ /run/akuda/* /etc/akuda/* 2>/dev/null | tr "\0" "\n"'; logs; vx machine get "$M"; }
inside >"$TMP/inside"; sudo cat $GWLOG >"$TMP/gateway"
sudo bash -c 'cat /proc/$(pgrep -f ^/opt/akuda/akuda-gateway | head -1)/environ' | tr '\0' '\n' >"$TMP/holder"
leaks() { grep -cF -f <(printf '%s\n' "$R2_SECRET" "$R2_KEY_ID") "$1" || true; }
check "bucket keys in the gateway's process, where they belong" 2 "$(leaks "$TMP/holder")"
check "the search reads the machine's processes, files and log" "yes yes yes" "$(for w in ^WALG_LIBSODIUM_KEY= archive_command 'ready to accept'; do grep -q "$w" "$TMP/inside" && echo yes || echo no; done | xargs)"
check "bucket keys in the machine's processes, files or log" 0 "$(leaks "$TMP/inside")"
check "bucket keys in the gateway's log, $(wc -l <"$TMP/gateway") lines" 0 "$(leaks "$TMP/gateway")"

echo "--- another machine in the same network, which owns nothing"
O=$(machine "$RUN-other" --command sleep -- 600); MACHINES+=("$O")
x --user root -- cat /run/akuda/identity.json | vx machine exec "$O" --input -- bash -c 'mkdir -p /run/akuda && cat >/run/akuda/identity.json && chmod 644 /run/akuda/identity.json'
NEXT=0000000100000000000000EE
vx machine exec "$O" --user postgres -- bash -c "mkdir -p /tmp/w/archive_status && head -c 16777216 /dev/urandom >/tmp/w/$NEXT && akuda-wal push /tmp/w/$NEXT" >"$TMP/other" 2>&1 && code=0 || code=$?
check "akuda-wal push with the owner's identity file" 1 $code
# WAL-G looks before it writes, so it stops at a refused read. Write directly too.
check "a direct PUT" "HTTP/1.1 403 Forbidden" "$(vx machine exec "$O" -- bash -c "exec 3<>/dev/tcp/10.64.255.200/9000; printf 'PUT /$R2_BUCKET/$ROOT/walg/wal_005/$NEXT.zst HTTP/1.1\r\nHost: gw\r\nContent-Length: 1\r\nConnection: close\r\n\r\nx' >&3; head -1 <&3" | tr -d '\r')"
sudo grep "$O" $GWLOG | tail -2 | jq -c '{machine, action, role, decision, reason, status}' | sed 's/^/      /'
check "its writes the gateway let through" 0 "$(sudo grep "$O" $GWLOG | jq -r 'select(.decision == "allow" and .action != "whoami") | .action' | wc -l)"
check "its segment in the bucket" 0 "$(objects "$ROOT/walg/wal_005/$NEXT" | wc -l)"

[[ $failed == 0 ]] && echo "PHASE 1 PASS" || { echo "PHASE 1 FAILED"; tail -5 "$TMP/backup" "$TMP/other"; logs | tail -15; exit 1; }
