#!/usr/bin/env bash
# Where the time goes when one WAL segment is pushed: wal-one.sh [RUNS]
# The same `akuda-wal push` that Postgres runs, on real segments, in a machine that does
# nothing else. The times come from the machine, the gateway's log and the packets.
. "$(dirname "$0")/wal-lib.sh"
RUNS=${1:-10} DISK=20G
base 16; sql "create table text (t text)" >/dev/null
W=/var/lib/postgresql/data/bench
# Three kinds of file, made of real segments: random rows, text rows, and four of the
# first in one, as a segment of 64 MB would be. random2 is a second one, for new names.
echo "--- real segments from this database"
in_shop "install -d -o postgres -g postgres $W $W/archive_status"
fill() { # KIND STATEMENT: a segment that is full of it
  sql "select pg_switch_wal()" >/dev/null; sql "select pg_switch_wal()" >/dev/null
  local a; a=$(sql "select pg_walfile_name(pg_current_wal_insert_lsn())"); sql "$2" >/dev/null
  in_shop "cp /var/lib/postgresql/data/pgdata/pg_wal/$a $W/$1"
}
sql "alter system set archive_command = '/bin/false'; " >/dev/null; sql "select pg_reload_conf()" >/dev/null # so that nothing else is pushed and no file goes away
sql checkpoint >/dev/null
fill random "insert into bulk select gen_random_bytes(1000) from generate_series(1, 20000)"
fill text "insert into text select 'order ' || n || ' of customer ' || n % 1000 || ', shipped on ' || (date '2026-01-01' + n % 365) || ', total ' || (n::bigint * 7919) % 100000 from generate_series(1, 300000) n"
in_shop "cd $W; cat random random random random >big; chown postgres: random text big; sync; ls -l random text big | awk '{print \"      \" \$NF \": \" \$5 \" bytes\"}'"
n=0; next() { n=$((n + 1)); SEG=$(printf '0000000100000002%08X' $n); }

# pushed KIND [ENV...]: RUNS pushes of it under new names, and what each took.
pushed() {
  local kind=$1 i pcap=$TMP/$1.txt addr; shift
  addr=$(vx machine get "$M" --json | jq -r '.shape.devices[] | select(.kind == "net").address')
  sudo timeout 600 tcpdump -i any -nn -tt -q -s 96 "(host $addr and port 9000) or (tcp port 443)" >"$pcap" 2>/dev/null &
  sleep 1; : >"$TMP/$kind.push"
  for i in $(seq "$RUNS"); do
    next
    in_machine "$M" --user postgres -- bash -c "ln $W/$kind $W/$SEG; cd $W; export $* X=1; TIMEFORMAT='%R %U %S'; time akuda-wal push $W/$SEG 2>/dev/null; echo code \$? >&2" 2>&1 | xargs echo "$SEG" >>"$TMP/$kind.push"
  done
  sleep 1; sudo pkill -f "tcpdump -i any -nn -tt -q -s 96" || true
  gateway_log "$LIN" | jq -c 'select(.object | test("/wal_005/"))' >"$TMP/$kind.log"
  check "pushes that failed" 0 "$(grep -vc 'code 0$' "$TMP/$kind.push" || true)"
  python3 test/bench/wal-one.py "$kind${1:+ with $*}" "$addr" "$TMP/$kind.push" "$TMP/$kind.log" "$pcap"
}
echo "--- akuda-wal push, $RUNS times each"
pushed random; pushed text; pushed big
echo "--- the same without WAL-G's question whether the object exists. The gateway refuses to replace one in any case"
in_shop "mv /usr/local/bin/wal-g /usr/local/bin/wal-g.real; printf '#!/bin/sh\nWALG_PREVENT_WAL_OVERWRITE=false exec wal-g.real \"\$@\"\n' >/usr/local/bin/wal-g; chmod 755 /usr/local/bin/wal-g"
pushed random
in_shop "mv /usr/local/bin/wal-g.real /usr/local/bin/wal-g"

echo "--- parts of it alone, $RUNS times each, median in ms"
# ms NAME COMMAND: in the machine, as postgres.
ms() {
  local out; out=$(in_machine "$M" --user postgres -- bash -c "TIMEFORMAT='%R %U %S'; for i in \$(seq $RUNS); do { time { $2; } >/dev/null 2>&1; } 2>&1; done")
  summary "$1" ms $(awk '{print $1 * 1000}' <<<"$out"); echo "        CPU: $(awk '{print ($2 + $3) * 1000}' <<<"$out" | sort -n | awk '{v[NR] = $1} END {print v[int((NR + 1) / 2)]}') ms"
}
ms "a shell that does nothing" "sh -c :"
ms "wal-g --version, so only its start" "wal-g --version"
FILE="rm -rf /tmp/files; mkdir /tmp/files; WALG_FILE_PREFIX=/tmp/files WALG_COMPRESSION_METHOD=zstd TOTAL_BG_UPLOADED_LIMIT=1"
for k in random text big; do
  ms "wal-g to a local file, $k, compressed" "$FILE env -u WALG_LIBSODIUM_KEY wal-g wal-push $W/$k"
  ms "wal-g to a local file, $k, compressed and encrypted" "$FILE WALG_LIBSODIUM_KEY_TRANSFORM=hex wal-g wal-push $W/$k"
done
echo "--- the bucket alone, from this server, with curl"
direct() { # NAME MB CURL-ARGS
  head -c $(($2 * 1000000)) /dev/urandom >"$TMP/body"; local i t=()
  for i in $(seq "$RUNS"); do t+=("$(operator PUT "/akuda/v1/lineages/$LIN/walg/bench/$2-$i" -o /dev/null -w '%{time_total} %{time_pretransfer}\n' -T "$TMP/body" | awk '{printf "%.0f\n", ($1 - $2) * 1000}')"); done
  summary "$1" ms "${t[@]}"
}
direct "PUT of 1 MB straight to the bucket, without the connecting" 1
direct "PUT of 15 MB straight to the bucket, without the connecting" 15
direct "PUT of 60 MB straight to the bucket, without the connecting" 60
finish
