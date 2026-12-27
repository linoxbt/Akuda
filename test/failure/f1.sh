#!/usr/bin/env bash
# F1: kill the uploader in the middle of a segment. Postgres must try again, and
# the archive must have no gap.
. "$(dirname "$0")/lib.sh"

shop_up
# A small send buffer, so that a segment does not fit into the network at once.
vx machine exec "$M" -- bash -c 'echo "4096 16384 262144" >/proc/sys/net/ipv4/tcp_wmem'
start_writer 20ms

# kill_uploader PROGRAM BYTES: waits until so much has left the machine, and then
# sends kill -9. Prints how many processes that hit.
kill_uploader() {
  vx machine exec "$M" -- timeout 60 bash -c '
    sent() { while read -r name _ _ _ _ _ _ _ _ tx _; do [ "$name" = eth0: ] && echo $tx; done </proc/net/dev; }
    start=$(sent); while [ $(($(sent) - start)) -lt $2 ]; do :; done
    for p in /proc/[0-9]*; do
      { cmd=$(tr "\0" " " <$p/cmdline); } 2>/dev/null || continue
      case "$cmd" in "$1 wal-push"*|*"/$1 wal-push"*|"$1 push"*|*"/$1 push"*) case "$cmd" in sh*|/bin/sh*|bash*) ;; *) kill -9 ${p#/proc/} && n=$((n + 1));; esac;; esac
    done; echo ${n:-0}' _ "$1" "$2"
}
# puts SEGMENT: what the gateway logged about each upload of it.
puts() { gateway_log "$M" | jq -c --arg s "$1" 'select(.action == "put_object" and (.object | contains($s))) | {bytes_in, status, error}'; }

kill_during() { # PROGRAM
  echo "--- kill -9 $1, after 2 MB of the segment have left the machine"
  kill_uploader "$1" 2000000 >"$TMP/killed" & local killer=$!
  sleep 1
  seg=$(segment 14)
  wait $killer || true
  check "processes killed" 1 "$(cat "$TMP/killed")"
  check "$seg archived in the end" yes "$(yes_no within 90 archived "$seg")"
  size=$(operator GET "?list-type=2&prefix=akuda%2Fv1%2Flineages%2F$LIN%2Fwalg%2Fwal_005%2F$seg" | grep -o '<Size>[0-9]*' | cut -d'>' -f2)
  echo "      object: $size bytes. Its uploads, as the gateway saw them:"; puts "$seg" | show
}
broke_off() { puts "$seg" | jq -s --argjson size "$size" 'any(.bytes_in > 0 and .bytes_in < $size and (.error // "") != "")'; }
for i in 1 2; do
  kill_during wal-g
  check "an upload broke off half way" true "$(broke_off)"
done
# wal-g lives on without akuda-wal and may finish the upload.
kill_during akuda-wal
echo "      failed attempts that Postgres counted: $(sql "select failed_count from pg_stat_archiver")"

echo "--- the archive is whole"
stop_writer
last=$(segment 1)
check "last segment archived" yes "$(yes_no within 90 archived "$last")"
lose_shop
check "akuda restore --latest" 0 "$(restore latest --latest)"; show "$TMP/latest.err"
check "recovered up to" "$last" "$(sed -n 's/^using .* up to //p' "$TMP/latest.err")"
whole latest
finish
