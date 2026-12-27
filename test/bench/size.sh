#!/usr/bin/env bash
# How long a backup and a restore of SIZE GB take: size.sh SIZE [RUNS]
# The data is random bytes, which do not compress: the worst case for the network.
. "$(dirname "$0")/lib.sh"
SIZE=$1 RUNS=${2:-3} DISK=20G
content() { on "$1" "select count(*) || ' rows, sum ' || sum(hashtextextended(md5(b), n)) from data"; }

shop_up
sql "create table data (n bigint primary key, b bytea not null);
  create procedure load(bytes bigint) language plpgsql as \$\$ declare i bigint := 0; begin
    while pg_database_size('postgres') < bytes loop
      insert into data select n, gen_random_bytes(1000) from generate_series(i + 1, i + 20000) n; i := i + 20000; commit; end loop; end \$\$" >/dev/null
echo "--- $SIZE GB of random rows"
t=$(now); sql "call load($SIZE * 1000000000::bigint)" >/dev/null
echo "      loaded in $(since "$t") s, $(waiting "$M") WAL segments wait for the archive"
check "all WAL is archived" yes "$(yes_no drained "$M")"
echo "      $(since "$t") s after the load began"
sql "vacuum (analyze) data" >/dev/null; drained "$M"
echo "      size of the database: $(mb "$(sql "select pg_database_size('postgres')")") MB. WAL in the bucket: $(mb "$(stored "akuda/v1/lineages/$LIN/walg/wal_005/" | cut -d' ' -f2)") MB"
before=$(content "$M"); echo "      $before"

if [[ $SIZE == 1 ]]; then
  echo "--- a drill from the first, empty backup: all $SIZE GB is replayed from WAL"
  replay=()
  for i in $(seq $RUNS); do
    code=0; bin/akuda drill "$NAME" --kit "$KIT" --json >"$TMP/drill.out" 2>"$TMP/drill.err" || code=$?
    [[ $code == 0 ]] || { show "$TMP/drill.err"; check "akuda drill" 0 $code; exit 1; }
    echo "      run $i: $(jq -c .seconds "$TMP/drill.out")"; replay+=("$(jq .seconds.recovery "$TMP/drill.out")")
  done
  summary "$SIZE GB, recovery when everything is WAL" s "${replay[@]}"
fi

echo "--- akuda backup"
secs=()
for i in $(seq $RUNS); do
  read -r _ had < <(stored "akuda/v1/lineages/$LIN/walg/basebackups_005/")
  t=$(now); code=0; bin/akuda backup "$NAME" --json >"$TMP/backup.out" 2>"$TMP/backup.err" || code=$?; s=$(since "$t")
  [[ $code == 0 ]] || { show "$TMP/backup.err"; check "akuda backup" 0 $code; exit 1; }
  read -r _ has < <(stored "akuda/v1/lineages/$LIN/walg/basebackups_005/")
  echo "      run $i: $s s, $(mb $((has - had))) MB stored"; secs+=("$s")
done
summary "$SIZE GB, akuda backup" s "${secs[@]}"

echo "--- the machine and its disks are removed, and akuda restore --latest. Each run restores what the one before made"
total=() recovery=() verify=() backup=()
for i in $(seq $RUNS); do
  remove_machines "$M"
  code=$(restore "r$i" --latest --json)
  [[ $code == 0 ]] || { show "$TMP/r$i.err"; check "akuda restore" 0 "$code"; exit 1; }
  M=$(jq -r .machine "$TMP/r$i.out"); OWNERS+=("$M")
  echo "      run $i: $(jq -c .seconds "$TMP/r$i.out")"
  total+=("$(jq .seconds.total "$TMP/r$i.out")") recovery+=("$(jq .seconds.recovery "$TMP/r$i.out")") verify+=("$(jq .seconds.verify "$TMP/r$i.out")") backup+=("$(jq .seconds.backup "$TMP/r$i.out")")
  check "every row is back, unchanged" "$before" "$(content "$M")"
  check "its port leads to the new machine" "$M" "$(port_to)"
done
summary "$SIZE GB, akuda restore, all of it" s "${total[@]}"
summary "$SIZE GB, of that: download and recovery" s "${recovery[@]}"
summary "$SIZE GB, of that: the check of every table and index" s "${verify[@]}"
summary "$SIZE GB, of that: the first new backup" s "${backup[@]}"
finish
