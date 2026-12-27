#!/usr/bin/env bash
# T3, second half, and T4: a base backup of over 200 MB, up and down with WAL-G
# through Akuda's gateway, from machines with egress none.
set -euo pipefail
cd "$(dirname "$0")"; . ~/virtax-one/env.sh; set -a; . ~/.config/akuda/r2.env; set +a
GW=http://10.64.255.200:9000; failed=0
id() { jq -r .id; }
check() { if [[ "$3" == "$2" ]]; then echo "ok    $1: $3"; else echo "FAIL  $1: got '$3', want '$2'"; failed=1; fi; }
operator() { local m=$1 p=$2; shift 2; curl -sS --fail-with-body --retry 3 -X "$m" --aws-sigv4 aws:amz:auto:s3 -K <(printf 'user = "%s:%s"\n' "$R2_KEY_ID" "$R2_SECRET") "$@" "$R2_ENDPOINT/$R2_BUCKET$p"; }
keys() { operator GET "?list-type=2&prefix=${1//\//%2F}" | grep -o '<Key>[^<]*' | sed 's/<Key>//' || true; }
lineage() { echo "lin_01$(head -c 400 /dev/urandom | tr -dc 0-9A-HJKMNP-TV-Z | head -c 24)"; }
LIN=$(lineage); LIN2=$(lineage); KEY=$(head -c 32 /dev/urandom | od -An -tx1 | tr -d ' \n'); MS=()
cleanup() { local n=0 k; for k in $(keys akuda/v1/lineages/$LIN/) $(keys akuda/v1/lineages/$LIN2/) $(for m in "${MS[@]}"; do keys akuda/v1/machines/$m.json; done); do operator DELETE /$k >/dev/null && n=$((n+1)); done; echo "removed the $n objects of this run from the bucket"; }
trap cleanup EXIT
NET=$(vx network create --name t4 --json | id)
E=(--env AWS_ENDPOINT=$GW --env AWS_S3_FORCE_PATH_STYLE=true --env AWS_REGION=auto --env AWS_ACCESS_KEY_ID=unused --env AWS_SECRET_ACCESS_KEY=unused
   --env AWS_REQUEST_CHECKSUM_CALCULATION=WHEN_REQUIRED --env AWS_RESPONSE_CHECKSUM_VALIDATION=WHEN_REQUIRED --env WALG_COMPRESSION_METHOD=zstd
   --env WALG_LIBSODIUM_KEY_TRANSFORM=hex --env WALG_LIBSODIUM_KEY=$KEY --env WALG_S3_PREFIX=s3://$R2_BUCKET/akuda/v1/lineages/$LIN/walg --env PGHOST=/var/run/postgresql --env PGUSER=postgres)
D=/var/lib/postgresql/data/pgdata
machine() { # NAME ARGS...: a Postgres machine with its own data disk and WAL-G
  local name=$1 b d m; shift
  b=$(vx disk copy "$(cat ~/virtax-one/disk-pg)" --name $name-boot --json | id); d=$(vx disk create 5G --name $name-data --json | id)
  vx disk wait $b >/dev/null 2>&1; vx disk wait $d >/dev/null 2>&1
  m=$(vx machine create $b --name $name --cpus 2 --memory 2G --net eth0=$NET --egress eth0=none --block data=$d:/var/lib/postgresql/data \
    --env PGDATA=$D --env POSTGRES_HOST_AUTH_METHOD=trust --wait --json "$@" 2>/dev/null | id)
  vx machine fs write $m /usr/local/bin/wal-g < bin/wal-g >/dev/null; vx machine exec $m -- chmod 755 /usr/local/bin/wal-g; echo $m
}
echo "--- two machines, egress none"
machine t4-owner > out/t4.owner & machine t4-restore --command sleep -- 3600 > out/t4.restore & wait
O=$(cat out/t4.owner); R=$(cat out/t4.restore); MS=($O $R); echo "owner $O, restore $R"
echo "--- T3, second half: a machine reaches R2 through the host service"
vx machine exec $O -- bash -c 'exec 3<>/dev/tcp/10.64.255.200/9000; printf "GET /r2 HTTP/1.0\r\n\r\n" >&3; cat <&3' | tail -1 | tee out/t4.r2
check "bucket answered" 200 "$(awk '{print $3}' out/t4.r2)"
put() { operator PUT $1 --data-binary "$2" >/dev/null; }
put /akuda/v1/lineages/$LIN/meta.json  "{\"id\":\"$LIN\",\"owner_machine\":\"$O\"}"
put /akuda/v1/lineages/$LIN2/meta.json "{\"id\":\"$LIN2\",\"owner_machine\":\"$R\"}"
put /akuda/v1/machines/$O.json "{\"machine\":\"$O\",\"own\":\"$LIN\",\"read\":[],\"read_until\":null}"
put /akuda/v1/machines/$R.json "{\"machine\":\"$R\",\"own\":\"$LIN2\",\"read\":[\"$LIN\"],\"read_until\":\"$(date -u -d '+1 hour' +%FT%TZ)\"}"
sql() { vx machine exec $O -- psql -h 127.0.0.1 -U postgres -XAtc "$1"; }
for i in $(seq 60); do sql 'select 1' >/dev/null 2>&1 && break; sleep 1; done
sql "create extension pgcrypto" >/dev/null
sql "create table big as select i, gen_random_bytes(1024) b from generate_series(1,215000) i" >/dev/null; sql checkpoint >/dev/null
echo "      table big: $(sql "select pg_size_pretty(pg_relation_size('big'))") of random data"
count() { curl -s http://127.0.0.1:9001/ | awk -v a="action=\"$1\"" -v c="code=\"$2\"" 'index($1,a) && index($1,c) {s+=$2} END {print s+0}'; }
MP=$(count create_multipart 200); UP=$(count upload_part 200); CM=$(count complete_multipart 200)
echo "--- WAL-G backup-push"
T=$(date +%s%N); code=0; vx machine exec $O --user postgres "${E[@]}" -- wal-g backup-push $D > out/t4.push 2>&1 || code=$?
check "wal-g backup-push exit" 0 $code; echo "      took $((($(date +%s%N)-T)/1000000)) ms"; tail -2 out/t4.push | cut -c1-160
MP=$(($(count create_multipart 200)-MP)); UP=$(($(count upload_part 200)-UP)); CM=$(($(count complete_multipart 200)-CM))
echo "      multipart: $MP started, $UP parts, $CM completed"; check "multipart used, all completed" yes "$([[ $CM -gt 0 && $CM == "$MP" ]] && echo yes || echo no)"
operator GET "?list-type=2&prefix=akuda%2Fv1%2Flineages%2F$LIN%2Fwalg%2F" | sed 's/<Contents>/\n/g' | sed -n 's|.*walg/\([^<]*\)</Key>.*<Size>\([0-9]*\)</Size>.*|\2 \1|p' | tee out/t4.objects | awk '{printf "      %10d  %s\n",$1,$2}'
check "over 200 MB in the bucket" yes "$(awk '{s+=$1} END {print (s>200e6)?"yes":"no, " s}' out/t4.objects)"
echo "--- WAL-G backup-fetch on the other machine, which may only read"
T=$(date +%s%N); code=0; vx machine exec $R -- bash -c 'install -d -o postgres -g postgres -m 700 '$D
vx machine exec $R --user postgres "${E[@]}" -- wal-g backup-fetch $D LATEST > out/t4.fetch 2>&1 || code=$?
check "wal-g backup-fetch exit" 0 $code; echo "      took $((($(date +%s%N)-T)/1000000)) ms"
F=$(sql "select pg_relation_filepath('big')")
part() { vx machine exec $1 -- bash -c "head -c 200000000 $D/$F | sha256sum" | cut -d' ' -f1; }
check "first 200 MB of the table, sha256" "$(part $O)" "$(part $R)"
echo "--- the reader tries to write into the owner's archive"
vx machine exec $R --user postgres "${E[@]}" --env WALG_S3_MAX_RETRIES=1 -- bash -c 'echo x > /tmp/x; timeout 40 wal-g st put /tmp/x forbidden' > out/t4.refused 2>&1 && code=0 || code=$?
check "refused" yes "$([[ $code != 0 ]] && echo yes || echo no)"
sudo grep '"object":"[^"]*forbidden' /var/lib/virtax/services/host/akuda-spike/log | tail -1 | jq -c '{machine,action,role,decision,reason,status}'
check "object in the bucket" 0 "$(keys akuda/v1/lineages/$LIN/walg/forbidden | wc -l)"
[[ $failed == 0 ]] && echo "T3 PASS, T4 PASS" || { echo "FAILED"; tail -5 out/t4.push out/t4.fetch out/t4.refused; exit 1; }
