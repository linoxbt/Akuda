#!/usr/bin/env bash
# F7: stop the gateway during restore --latest. Recovery must abort and never
# promote early. A rehearsal, not a final result: see lib.sh.
. "$(dirname "$0")/lib.sh"

shop_up
start_writer 5ms
# Enough WAL that the restore is still busy when the gateway goes.
for i in $(seq 40); do last=$(segment 1); done
stop_writer
last=$(segment 1)
within 90 archived $last
docker kill $P-owner >/dev/null

# fetched NAME: the segments that a machine has asked for so far.
fetched() { gateway_log | grep "\"${M}_$1\"" | grep '"action":"get_object"' | grep -o 'wal_005/[0-9A-F]*' | sort -u | wc -l; }
# cut_during NAME COMMAND...: starts a restore, and runs the command once the
# machine fetches WAL.
cut_during() {
  local name=$1; shift
  restore $name --latest >"$TMP/$name.code" & job=$!
  until [[ $(fetched $name) -ge 2 ]]; do sleep 0.05; done
  "$@" >/dev/null
  echo "      cut after $(fetched $name) of the $total segments were asked for"
}
aborted() {
  wait $job
  check "restore --latest" 1 "$(cat "$TMP/$1.code")"
  grep 'FATAL\|Recovery must stop' "$TMP/$1.err" | cut -c1-200 | sed 's/^/      /' || true
  check "promoted" 0 "$(docker logs $P-$1 2>&1 | grep -c 'selected new timeline\|archive recovery complete' || true)"
  check "Postgres runs" false "$(docker inspect -f '{{.State.Running}}' $P-$1)"
  check "database record names" $LIN_A "$(current)"
}
total=$(keys akuda/v1/lineages/$LIN_A/walg/wal_005/ | grep -c '/[0-9A-F]*\.zst$')

echo "--- the gateway stops"
cut_during gone docker stop -t 0 $P-gw
aborted gone
docker start $P-gw >/dev/null

if [[ "${AKUDA_TEST_R2:-}" != 1 ]]; then
  echo "--- the bucket stops, the gateway runs"
  cut_during nobucket docker stop -t 0 $P-s3
  start=$SECONDS
  while kill -0 $job 2>/dev/null; do
    # The CLI reads the record from the same bucket afterwards, not during this.
    [[ $((SECONDS - start)) -lt 100 ]] || break
    sleep 0.5
  done
  docker start $P-s3 >/dev/null
  aborted nobucket
fi

echo "--- the gateway is away for 5 s only"
cut_during blip docker stop -t 0 $P-gw
sleep 5
docker start $P-gw >/dev/null
wait $job
check "restore --latest" 0 "$(cat "$TMP/blip.code")"
check "verify" 0 "$(verify blip)"
check "rows lost" 0 "$(value 'rows lost')"
check "holes" 0 "$(value holes)"
finish
