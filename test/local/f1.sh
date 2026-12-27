#!/usr/bin/env bash
# F1: kill the uploader in the middle of a segment. Postgres must try again, and
# the archive must have no gap. A rehearsal, not a final result: see lib.sh.
. "$(dirname "$0")/lib.sh"

# A small send buffer, so that a segment does not fit into the network at once.
shop_up --sysctl net.ipv4.tcp_wmem="4096 16384 262144"
start_writer 20ms

# An upload takes a few milliseconds here. Little CPU for one container makes it
# slow enough to hit.
cpus() { docker update --cpus "$1" $P-$2 >/dev/null; }
# kill_uploader PROGRAM BYTES: waits until so much has left the machine, and then
# sends kill -9. Prints how many processes that hit.
kill_uploader() {
  vm owner timeout 60 bash -c '
    sent() { while read -r name _ _ _ _ _ _ _ _ tx _; do [ "$name" = eth0: ] && echo $tx; done </proc/net/dev; }
    start=$(sent); while [ $(($(sent) - start)) -lt $2 ]; do sleep 0.002; done
    for p in /proc/[0-9]*; do
      { cmd=$(tr "\0" " " <$p/cmdline); } 2>/dev/null || continue
      case "$cmd" in "$1 wal-push"*|*"/$1 wal-push"*|"$1 push"*|*"/$1 push"*) case "$cmd" in sh*|/bin/sh*|bash*) ;; *) kill -9 ${p#/proc/} && n=$((n + 1));; esac;; esac
    done; echo ${n:-0}' _ "$1" "$2"
}
# broken SEGMENT: how many bytes arrived in each upload of it that broke off.
broken() {
  gateway_log | grep "$1" | grep '"action":"put_object"' | grep '"error"' | grep -o '"bytes_in":[0-9]*' | cut -d: -f2 | tr '\n' ' ' || true
}

# kill_during PROGRAM SLOW-CONTAINER CPUS BYTES: sets seg, size and bytes.
kill_during() {
  cpus $3 $2
  kill_uploader $1 $4 >"$TMP/killed" & local killer=$!
  sleep 0.5
  seg=$(segment 14)
  wait $killer || true
  check "processes killed" 1 "$(cat "$TMP/killed")"
  sleep 0.5
  cpus 4 $2
  check "$seg archived in the end" yes "$(within 90 archived $seg && echo yes || echo no)"
  size=$(operator GET "?list-type=2&prefix=akuda%2Fv1%2Flineages%2F$LIN_A%2Fwalg%2Fwal_005%2F$seg" | grep -o '<Size>[0-9]*' | cut -d'>' -f2)
  bytes=$(broken $seg)
  echo "      object: $size bytes, arrived before an upload broke off: ${bytes:-none}"
}

for i in 1 2; do
  echo "--- kill -9 wal-g, half of the segment has arrived"
  kill_during wal-g gw 0.01 2000000
  check "broke off half way" yes "$(awk -v size=$size '{for (i = 1; i <= NF; i++) if ($i > 0 && $i < size) half = 1} END {print half ? "yes" : "no"}' <<<"$bytes")"
done

# wal-g lives on without akuda-wal and may finish the upload.
echo "--- kill -9 akuda-wal"
kill_during akuda-wal gw 0.01 2000000

if [[ "${AKUDA_TEST_R2:-}" != 1 ]]; then
  echo "--- kill -9 wal-g, all has arrived, but the bucket has not answered"
  # The moment is short, so this takes a new segment until it was hit. The object
  # has 14.58 MB.
  hit=no
  for i in 1 2 3 4 5; do
    kill_during wal-g s3 0.03 14590000
    found=$(docker logs $P-owner 2>&1 | grep -c "$seg' already archived with equal content" || true)
    [[ "$(echo $bytes)" == "$size" && $found -ge 1 ]] && { hit=yes; break; }
  done
  check "the next try found the whole segment there" yes $hit
fi
echo "      failed attempts that Postgres counted: $(sql "select failed_count from pg_stat_archiver")"

echo "--- the archive is whole"
stop_writer
last=$(segment 1)
check "last segment archived" yes "$(within 90 archived $last && echo yes || echo no)"
docker kill $P-owner >/dev/null
check "restore --latest" 0 "$(restore latest --latest)"
grep '^using' "$TMP/latest.err" | sed 's/^/      /' || true
check "recovered up to" "$last" "$(grep '^using' "$TMP/latest.err" | sed 's/.* //')"
check "verify" 0 "$(verify latest)"
check "rows lost" 0 "$(value 'rows lost')"
check "holes" 0 "$(value holes)"
finish
