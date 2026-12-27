#!/usr/bin/env bash
# F9: ask for a time outside the window. It must be refused, with the valid
# window printed. A rehearsal, not a final result: see lib.sh.
. "$(dirname "$0")/lib.sh"

shop_up
start_writer 5ms
sleep 2
segment 1 >/dev/null
sleep 2
stop_writer
within 30 archived "$(segment 1)"
before=$(machines)
plan() { local code=0; akuda restore shop --kit "$TMP/kit.json" --dry-run "$@" >"$TMP/plan" 2>&1 || code=$?; echo $code; }
shift_time() { date -u -d "$1 $2 second" +%FT%TZ; }

check "far in the future" 2 "$(restore future --at 2099-01-01T00:00:00Z)"
sed 's/^/      /' "$TMP/future.err"
read -r FROM TO <<<"$(sed -n 's/.*which is \([^ ]*\) to \([^ ]*\)$/\1 \2/p' "$TMP/future.err")"
check "window printed" yes "$([[ -n "$FROM" && -n "$TO" ]] && echo yes || echo no)"
check "one second after the window" 2 "$(restore after --at "$(shift_time $TO +1)")"
check "one second before the window" 2 "$(restore before --at "$(shift_time $FROM -1)")"
check "before the database existed" 2 "$(restore never --at 2020-01-01T00:00:00Z)"
sed 's/^/      /' "$TMP/never.err"
check "machines made" 0 "$(($(machines) - before))"
check "database record names" $LIN_A "$(current)"
check "first second of the window is accepted" 0 "$(plan --at $FROM)"
check "last second of the window is accepted" 0 "$(plan --at $TO)"
finish
