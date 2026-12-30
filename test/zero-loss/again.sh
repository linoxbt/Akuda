#!/usr/bin/env bash
# F20: after a takeover the mode is off. The old server becomes the new second one, the mode
# is on again, and then the database moves back with another takeover.
#
# usage: again.sh FIRST SECOND
. "$(dirname "$0")/lib.sh"
A=$1 B=$2 N=zl-again
trap 'stop_writer 2>/dev/null; sweep; rm -rf "$T"' EXIT
more() { (($(rows "$T/log") > $1)); }
state() { on "$1" "bin/akuda status $N" | sed -n "s/^$N: //p"; }
goes_on() { local n; n=$(rows "$T/log"); check "writes are confirmed, $1" yes "$(within 60 more $((n + 20)) && echo yes || echo no)"; }
setup "$A" "$B" "$N" || exit 1
: >"$T/log"; start_writer "$T/log"; sleep 4
echo "\$ akuda takeover $N     (on $B, while $A still runs)"
on "$B" "bin/akuda takeover $N --json" >"$T/take" 2>"$T/take.log"; check "akuda takeover" 0 $?; goes_on "by $B"
check "status on $B" PROTECTED "$(state "$B")"
echo "--- $A becomes the second server"
echo "\$ akuda zero-loss on $N --receiver $(addr "$A") --link $N.link.json     (on $B)"
on "$B" "rm -f ~/$N.link.json" # the one that it got as the second server
on "$B" "umask 077; bin/akuda zero-loss on $N --receiver $(addr "$A") --link ~/$N.link.json --wait 6m" >"$T/on" 2>&1 & on_pid=$!
within 60 on "$B" "test -s ~/$N.link.json"
ssh -T -n "$B" "cat ~/$N.link.json" | ssh -T "$A" "umask 077; cat >~/$N.link.json"
echo "\$ akuda standby $N --link $N.link.json --kit $N.kit.json --from $ME/32 --replace     (on $A)"
on "$A" "bin/akuda standby $N --link ~/$N.link.json --kit ~/$N.kit.json --from $ME/32 --replace" >"$T/standby" 2>&1; code=$?
check "akuda standby --replace" 0 $code; [[ $code == 0 ]] || cat "$T/standby"
wait $on_pid; code=$?; check "akuda zero-loss on" 0 $code; [[ $code == 0 ]] || cat "$T/on"
[[ $failed == 0 ]] || exit 1
goes_on "with $A as the second server"; sleep 4
check "status on $B" PROTECTED "$(state "$B")"; check "status on $A" "STANDBY READY" "$(state "$A")"
stop_writer
LINE=$(sed -n 's/^connection:  //p' "$T/standby" | sed "s#app@#app:$PW@#; s#sslrootcert=[^&]*#sslrootcert=$T/$N.crt#")
start_writer "$T/log"; sleep 4
echo "--- $B loses its power"
echo "\$ akuda takeover $N     (on $A)"
timeout 3 ssh -T -n -o BatchMode=yes "$B" "sudo sh -c 'echo b >/proc/sysrq-trigger'" >/dev/null 2>&1; sleep 2
on "$A" "bin/akuda takeover $N --json" >"$T/take" 2>"$T/take.log"; code=$?; check "akuda takeover" 0 $code; [[ $code == 0 ]] || cat "$T/take.log"
goes_on "by $A"; stop_writer
DATABASE_URL=$LINE $WRITER verify --log "$T/log" >"$T/verify"; check "verify, over both takeovers" 0 $?; sed 's/^/      /' "$T/verify"
check "confirmed rows lost" 0 "$(value "$T/verify" "rows lost")"; check "holes" 0 "$(value "$T/verify" holes)"
sleep 10; within 240 on "$B" "vx machine list >/dev/null"
clear_server "$A" "$N" & clear_server "$B" "$N" & clear_bucket "$DB" & wait
[[ $failed == 0 ]] && echo "AGAIN PASS" || { echo "AGAIN FAIL"; exit 1; }
