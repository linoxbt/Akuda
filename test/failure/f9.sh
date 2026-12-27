#!/usr/bin/env bash
# F9: ask for a time outside the window. It must be refused, with the valid
# window printed.
. "$(dirname "$0")/lib.sh"

shop_up
start_writer 5ms
sleep 2
segment 1 >/dev/null
sleep 2
stop_writer
last=$(segment 1); check "last segment archived" yes "$(yes_no within 30 archived "$last")"
before=$(onserver | sort)
port=$(port_to)
plan() { local c=0; bin/akuda restore "$NAME" --kit "$KIT" --dry-run "$@" >"$TMP/plan" 2>&1 || c=$?; echo $c; }
shift_time() { date -u -d "$1 $2 second" +%FT%TZ; }
refused() { # WHAT NAME TIME
  check "$1" 2 "$(restore "$2" --at "$3")"; show "$TMP/$2.err"
  check "the window is printed" 1 "$(grep -c "which is $FROM to $TO\$" "$TMP/$2.err" || true)"
}

echo "--- times outside the window"
check "far in the future" 2 "$(restore future --at 2099-01-01T00:00:00Z)"; show "$TMP/future.err"
read -r FROM TO <<<"$(sed -n 's/.*which is \([^ ]*\) to \([^ ]*\)$/\1 \2/p' "$TMP/future.err")"
check "the window is printed" yes "$([[ -n "$FROM" && -n "$TO" ]] && echo yes || echo no)"
refused "one second after the window" after "$(shift_time "$TO" +1)"
refused "one second before the window" before "$(shift_time "$FROM" -1)"
refused "before the database existed" never 2020-01-01T00:00:00Z
check "what the refusals made or removed on the server" 0 "$(onserver | sort | comm -3 <(echo "$before") - | wc -l)"
check "the record names" "$LIN" "$(current)"
check "the port leads to" "$port" "$(port_to)"

echo "--- its first and last second"
check "first second, --dry-run" 0 "$(plan --at "$FROM")"; show "$TMP/plan"
check "last second, --dry-run" 0 "$(plan --at "$TO")"; show "$TMP/plan"
finish
