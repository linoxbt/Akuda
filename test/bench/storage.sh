#!/usr/bin/env bash
# What the WAL takes in the bucket per hour: storage.sh [MINUTES]
# Six databases at once: idle, 1 row a second and 50 pgbench transactions a second,
# each with archive_timeout at 10 s and at 60 s. Three periods, one after another.
. "$(dirname "$0")/lib.sh"
MINUTES=${1:-10}; jobs=(); declare -A MACHINE LINEAGE SECRET SEEN
kinds="idle-10 idle-60 row-10 row-60 tps50-10 tps50-60"
for k in $kinds; do
  bin/akuda create "$RUN-$k" --disk 5G --from $ONLY_ME --kit "$TMP/$k.kit" --kit-saved --json >"$TMP/$k.json" 2>"$TMP/$k.err" || { show "$TMP/$k.err"; check "akuda create $k" 0 1; exit 1; }
  shop_is "$TMP/$k.json"; MACHINE[$k]=$M LINEAGE[$k]=$LIN SECRET[$k]=$PASSWORD
  [[ -d "$TMP/pg" ]] || get_pgbench "$M"
  on "$M" "alter system set archive_timeout = '${k#*-}s'" >/dev/null; on "$M" "select pg_reload_conf()" >/dev/null
  target "$M" "$PASSWORD"
  case $k in
    row-*) on "$M" "create table one (n bigserial primary key, at timestamptz default clock_timestamp())" >/dev/null ;;
    tps50-*) pgb -i -q -s 10 >/dev/null 2>&1 ;;
  esac
done
for k in $kinds; do drained "${MACHINE[$k]}" || true; check "$k: archive_timeout" "$([[ ${k#*-} == 60 ]] && echo 1min || echo 10s)" "$(on "${MACHINE[$k]}" "show archive_timeout")"; done
echo "insert into one default values;" >"$TMP/one.sql"
for k in row-10 row-60 tps50-10 tps50-60; do
  target "${MACHINE[$k]}" "${SECRET[$k]}"
  if [[ $k == row-* ]]; then pgb_exec -n -c 1 -R 1 -T $((MINUTES * 180 + 60)) -f "$TMP/one.sql" >"$TMP/$k.load" 2>&1 & else pgb_exec -n -c 4 -R 50 -T $((MINUTES * 180 + 60)) >"$TMP/$k.load" 2>&1 & fi
  jobs+=($!)
done
sleep 20
echo "--- three periods of $MINUTES minutes"
begin=$(date +%s)
take() { local k; for k in $kinds; do stored "akuda/v1/lineages/${LINEAGE[$k]}/walg/wal_005/" >"$TMP/$k.$1"; done; }
take 0
for p in 1 2 3; do
  sleep $((begin + p * MINUTES * 60 - $(date +%s))); take $p
  for k in $kinds; do paste -d' ' "$TMP/$k.$((p - 1))" "$TMP/$k.$p" | awk -v k="$k" -v p=$p -v f="$(awk -v m="$MINUTES" 'BEGIN {print 60 / m}')" '{printf "      period %d, %s: %d objects and %.2f MB, so %.1f MB an hour\n", p, k, $3 - $1, ($4 - $2) / 1e6, ($4 - $2) / 1e6 * f; printf "%.1f\n", ($4 - $2) / 1e6 * f >>"'"$TMP"'/" k ".mb"; printf "%d\n", ($3 - $1) * f >>"'"$TMP"'/" k ".n"}'; done
done
wait "${jobs[@]}"
for k in row-10 row-60 tps50-10 tps50-60; do echo "      $k: $(grep '^tps' "$TMP/$k.load"), $(grep 'failed' "$TMP/$k.load")"; done
for k in $kinds; do summary "$k s, WAL stored per hour" MB $(cat "$TMP/$k.mb"); summary "$k s, objects per hour" objects $(cat "$TMP/$k.n"); done
for k in idle-10 tps50-10; do echo "      a base backup of $k: $(b=$(stored "akuda/v1/lineages/${LINEAGE[$k]}/walg/basebackups_005/"); mb "${b#* }") MB"; done
finish
