#!/usr/bin/env bash
# F19: what must not start an automatic takeover, 10 times each: a restart of Postgres, a
# network between the servers that is away for 4 seconds, and a busy server.
#
# usage: alarms.sh FIRST SECOND [COUNT]
. "$(dirname "$0")/lib.sh"
A=$1 B=$2 COUNT=${3:-10} N=zl-alarm
idle() { for s in "$A" "$B"; do on "$s" "sudo systemctl stop 'akuda-test-busy-*' 2>/dev/null"; done; }
heal() { on "$A" "sudo ip route del blackhole $(addr "$B")/32 2>/dev/null"; on "$B" "sudo ip route del blackhole $(addr "$A")/32 2>/dev/null"; }
trap 'stop_writer 2>/dev/null; idle; heal; sweep; rm -rf "$T"' EXIT
more() { (($(rows "$T/log") > $1)); }
setup "$A" "$B" "$N" || exit 1
echo "\$ akuda takeover $N --auto on, on the second server"
on "$B" "bin/akuda takeover $N --auto on"; check "akuda takeover --auto on" 0 $?
: >"$T/log"; start_writer "$T/log"; sleep 5
taken() { on "$B" "test -e /var/lib/akuda/standby/$N/fence && echo yes || echo no"; }
longest() { python3 - "$T/log" "$1" <<'P'
import sys, re, datetime
at = [datetime.datetime.fromisoformat(re.search(r'\d{4}-\d\d-\d\dT[\d:.]+', l).group()[:26]).timestamp() for l in open(sys.argv[1])][max(int(sys.argv[2]) - 1, 0):]
print(f"{max((b - a for a, b in zip(at, at[1:])), default=0):.1f}")
P
}
# each NAME WHAT: runs the function NAME again and again. After each, writes must go on and
# the second server must not have begun a takeover, also 8 seconds later.
each() {
  local i first n=0 waits=() ; echo "--- $2, $COUNT times"
  for i in $(seq "$COUNT"); do
    first=$(rows "$T/log"); $1 "$i"
    within 60 more $(($(rows "$T/log") + 20)) || check "$2, $i: writes go on" yes no
    sleep 8; waits+=("$(longest "$first")"); [[ "$(taken)" == no ]] || { check "$2, $i: a takeover has begun" no yes; return; }
    n=$((n + 1))
  done
  echo "      the longest wait for a commit in each: ${waits[*]} s"
  check "$2: times without a takeover" "$COUNT" "$n"
}
restart() { on "$A" "vx machine stop $M --wait && vx machine start $M --wait" >/dev/null 2>&1 || check "restart $1" 0 1; }
break_() {
  on "$A" "sudo sh -c 'ip route add blackhole $(addr "$B")/32; sleep 4; ip route del blackhole $(addr "$B")/32'" &
  on "$B" "sudo sh -c 'ip route add blackhole $(addr "$A")/32; sleep 4; ip route del blackhole $(addr "$A")/32'" & wait $! ; sleep 1
}
# 16 programs that only count and 2 that write to the disk, for 20 s. The second half of the
# rounds has them on both servers.
busy() {
  local s servers=$A; (($1 <= COUNT / 2)) || servers="$A $B"
  for s in $servers; do on "$s" "sudo systemd-run -q --collect --unit akuda-test-busy-$1 bash -c 'for i in \$(seq 16); do timeout 20 sh -c \"while :; do :; done\" & done; for i in 1 2; do timeout 20 sh -c \"while :; do dd if=/dev/zero of=/var/tmp/akuda-busy-\$i bs=1M count=256 conv=fsync status=none; done\" & done; wait; rm -f /var/tmp/akuda-busy-*'" & done
  sleep 15; load="$load $(on "$A" 'cut -d" " -f1 /proc/loadavg')"; sleep 7
}
load=
each restart "Postgres and its machine are stopped and started"
each break_ "the network between the servers is away for 4 s"
each busy "the server is busy"; echo "      load of the first server after 15 s, with 4 CPUs:$load"
echo "      what the watcher said:"; watcher "$B" "$N" | sed 's/^/      /'
stop_writer
DATABASE_URL=$LINE $WRITER verify --log "$T/log" >"$T/verify"; check "verify" 0 $?; sed 's/^/      /' "$T/verify"
check "confirmed rows lost" 0 "$(value "$T/verify" "rows lost")"
echo "--- it is still able to: the first server's power goes"
n=$(rows "$T/log"); start_writer "$T/log"; sleep 3; cut=$(now)
timeout 3 ssh -n -o BatchMode=yes "$A" "sudo sh -c 'echo b >/proc/sysrq-trigger'" >/dev/null 2>&1; sleep 2
n=$(rows "$T/log"); check "the second server takes over by itself" yes "$(within 60 more "$n" && echo yes || echo no)"; took=$(since "$cut"); echo "      a new write is confirmed $took s after the cut"; check "that is less than 15 s" yes "$(awk -v t="$took" 'BEGIN {print t < 15 ? "yes" : "no"}')"
stop_writer; DATABASE_URL=$LINE $WRITER verify --log "$T/log" >"$T/verify"; check "verify" 0 $?; check "confirmed rows lost" 0 "$(value "$T/verify" "rows lost")"
within 240 on "$A" "vx machine list" ; sleep 10
clear_server "$A" "$N" & clear_server "$B" "$N" & clear_bucket "$DB" & wait
[[ $failed == 0 ]] && echo "FALSE ALARMS PASS" || { echo "FALSE ALARMS FAIL"; exit 1; }
