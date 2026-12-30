#!/usr/bin/env bash
# F16: akuda takeover is killed at each of its steps, and run again. The first server is
# alive all the time, which is the harder case: it would confirm if it could.
#
# usage: kills.sh FIRST SECOND STEP...
#
# With AUTO=1 the automatic takeover is on, and nobody runs the command again: it has to go on
# with what was begun. That is for the steps from "fenced" on.
#
# STEP@boot also resets the second server at that moment, without a sync.
. "$(dirname "$0")/lib.sh"
A=$1 B=$2 AUTO=${AUTO:-}; shift 2
trap 'stop_writer 2>/dev/null; sweep; rm -rf "$T"' EXIT
ready() { on "$1" 'test "$(vx node list --json | jq -r ".members[]|select(.name==\"worker-0\")|.membership+.health")" = servingalive && curl -s -m 2 -o /dev/null $AKUDA_GATEWAY/'; }
echo "      killed at      exit  second try  the first server confirms in between  confirmed  rows lost  holes"
for where in "$@"; do
  step=${where%@boot} n=zl-kill-$step log=$T/$step.log; [[ $where == "$step" ]] || n=$n-boot
  setup "$A" "$B" "$n" || break
  [[ -z $AUTO ]] || on "$B" "bin/akuda takeover $n --auto on" >"$T/auto" 2>&1 || { cat "$T/auto"; check "akuda takeover --auto on" 0 1; break; }
  : >"$log"; start_writer "$log"; sleep 4
  on "$B" "AKUDA_TEST_DIE_AT=$step bin/akuda takeover $n --json; exit \$?" >"$T/first" 2>&1; code=$?
  quiet "$where: the takeover was killed" 137 $code; [[ $code == 137 ]] || tail -3 "$T/first"
  held=$(rows "$log")
  if [[ $where != "$step" ]]; then
    timeout 3 ssh -T -n -o BatchMode=yes "$B" "sudo sh -c 'echo b >/proc/sysrq-trigger'" >/dev/null 2>&1
    sleep 10; within 240 ready "$B" || check "$where: the second server is back" yes no
  fi
  between=allowed
  if [[ $step != check && $step != fence ]]; then # the fence is on the disk
    sleep 1; got=$(PGCONNECT_TIMEOUT=2 timeout 6 ${PSQL:-psql} "$OLD" -XAtqc "insert into akuda_writer values (900000001, now())" >/dev/null 2>&1; echo $?)
    between=$([[ $got == 0 ]] && echo yes || echo no); quiet "$where: the first server confirms after the fence" no "$between"
  fi
  tried=itself
  if [[ -z $AUTO ]]; then
    on "$B" "bin/akuda takeover $n --json" >"$T/again" 2>"$T/again.log"; code=$? tried="exit $code"
    quiet "$where: the second try" 0 $code; [[ $code == 0 ]] || tail -4 "$T/again.log"
  fi
  before=$([[ -z $AUTO ]] && rows "$log" || echo "$held"); more() { (($(rows "$log") > before)); }
  within 60 more || check "$where: new writes are confirmed" yes no
  sleep 1; stop_writer
  DATABASE_URL=$LINE $WRITER verify --log "$log" >"$T/verify"; quiet "$where: verify" 0 $?
  lost=$(value "$T/verify" "rows lost") holes=$(value "$T/verify" holes)
  quiet "$where: confirmed rows lost" 0 "$lost"; quiet "$where: holes" 0 "$holes"
  printf '      %-13s %5s %11s %37s %10d %10s %6s\n' "$where" killed "$tried" "$between" "$(rows "$log")" "$lost" "$holes"
  clear_server "$A" "$n" & clear_server "$B" "$n" & clear_bucket "$DB" & wait
  [[ $failed == 0 ]] || break
done
[[ $failed == 0 ]] && echo "KILLS PASS" || { echo "KILLS FAIL"; exit 1; }
