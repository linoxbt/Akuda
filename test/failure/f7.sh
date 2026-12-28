#!/usr/bin/env bash
# F7: stop the gateway during restore --latest. Recovery must abort and never
# promote early.
. "$(dirname "$0")/lib.sh"

shop_up
start_writer 5ms
# Enough WAL that the restore is still busy when the gateway goes.
sql "create procedure fill() language plpgsql as \$\$ begin for i in 1..40 loop
  insert into bulk select gen_random_bytes(1024) from generate_series(1, 1000); commit; perform pg_switch_wal(); commit; end loop; end \$\$" >/dev/null
sql "call fill()" >/dev/null
stop_writer
last=$(segment 1)
check "last segment archived" yes "$(yes_no within 120 archived "$last")"
total=$(keys "akuda/v1/lineages/$LIN/walg/wal_005/" | grep -c '/[0-9A-F]*\.zst$')
port=$(port_to)

# fetched NAME: how many segments a machine has got so far.
fetched() { gateway_log "\"$(machine "$1")\"" | grep '"action":"get_object"' | grep '"status":200' | grep -o 'wal_005/[0-9A-F]*' | sort -u | wc -l; }
# cut_during NAME ARGS...: starts a restore, and stops the gateway once the machine
# fetches WAL.
cut_during() {
  restore "$1" --latest "${@:2}" >"$TMP/$1.code" & job=$!
  until [[ -n "$(machine "$1")" && $(fetched "$1") -ge 2 ]]; do kill -0 $job; sleep 0.05; done
  gateway_stop; away=$(date +%s%N)
  echo "      stopped after $(fetched "$1") of the $total segments were fetched"
}

echo "--- the gateway stops during recovery. The original still ran, so --replace has stopped it"
cut_during gone --replace
within 120 bash -c "! kill -0 $job" || true
wait $job || true
echo "      the restore ended $((($(date +%s%N) - away) / 1000000000)) s after that"
check "akuda restore --latest" 1 "$(cat "$TMP/gone.code")"; cut -c1-260 "$TMP/gone.err" | show
gateway_start
check "promoted" no "$(promoted gone)"
check "Postgres runs" no "$(yes_no running "$(machine gone)")"
check "the record names" "$LIN" "$(current)"
check "the port still leads to" "$port" "$(port_to)"
check "akuda says that it read the record again" 1 "$(grep -c 'was read again and is unchanged' "$TMP/gone.err" || true)"
answers() { [[ "$(sql "select count(*) >= 0 from akuda_writer")" == t ]]; }
check "the original was started again and answers" yes "$(yes_no within 90 answers)"

echo "--- the gateway is away for a short time only"
lose_shop
cut_during blip
sleep 4
gateway_start
echo "      it was away for $((($(date +%s%N) - away) / 1000000)) ms"
wait $job || true
check "akuda restore --latest" 0 "$(cat "$TMP/blip.code")"; show "$TMP/blip.err"
retries=$(grep -c 'akuda-wal: ' "$TMP/blip.log" || true)
check "the machine noticed" yes "$([[ $retries -gt 0 ]] && echo yes || echo no)"; grep 'akuda-wal: ' "$TMP/blip.log" | head -5 | cut -c1-200 | show
whole blip
check "the port now leads to" "$(machine blip)" "$(port_to)"
finish
