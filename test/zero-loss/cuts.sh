#!/usr/bin/env bash
# F11: the primary's server loses its power while a client writes, and the second server
# takes the database over. Then the old server comes back, and must not confirm anything.
# The servers change places after each round.
#
# usage: [SLEPT=7] cuts.sh FIRST SECOND ROUNDS [auto]
#
# With SLEPT the power goes once the standby sleeps and that many WAL segments wait for it.
# It wakes at 8, so 7 is the worst moment. SLEPT=falling cuts it while the standby goes to
# sleep, which nothing can interrupt.
#
# With auto the second server takes over by itself, and nobody types a command.
#
# The power cut is a reset by the kernel, without a sync and without telling anybody. The
# client writes a row, waits for the answer, logs the row and goes on. A row in the log is a
# confirmed write.
. "$(dirname "$0")/lib.sh"
A=$1 B=$2 ROUNDS=$3 AUTO=${4:-}
trap 'stop_writer 2>/dev/null; sweep; rm -rf "$T"' EXIT
boot() { on "$1" "cat /proc/sys/kernel/random/boot_id"; }
silent() { ! ping -c 1 -W 1 "$1"; }
ready() { on "$1" 'test "$(vx node list --json | jq -r ".members[]|select(.name==\"worker-0\")|.membership+.health")" = servingalive && curl -s -m 2 -o /dev/null $AKUDA_GATEWAY/'; }
running() { on "$1" "test \"\$(vx machine get $2 --json | jq -r .phase)\" = running"; }
falling() { on "$B" "m=\$(vx machine list --json | jq -r '.machines[]|select(.name==\"$n-standby\").id'); for i in \$(seq 300); do p=\$(vx machine get \$m --json | jq -r '.phase + \" \" + .wanted'); [ \"\$p\" = \"running hibernated\" ] && exit 0; [ \"\${p% *}\" = hibernated ] && exit 1; sleep .1; done; exit 1"; }
slept() { on "$B" "bin/akuda status $n --json" | jq -e ".standby.phase == \"hibernated\" and .standby.segments_to_replay >= $SLEPT"; }
more() { (($(rows "$1") > $2)); }
# try_old SERVER MACHINE: the outcome of writes on the old server, for 6 seconds each.
# A commit that ends with Postgres's warning is not confirmed.
try_old() {
  local out
  out=$(PGCONNECT_TIMEOUT=2 timeout 6 ${PSQL:-psql} "$OLD" -XAtqc "insert into akuda_writer values (900000001, now())" 2>&1); echo "client: exit $? ${out//$'\n'/ }"
  out=$(on "$1" "timeout 6 vx machine exec $2 --user postgres -- psql -U postgres -d app -XAtq -c 'set default_transaction_read_only = off' -c 'insert into akuda_writer values (900000002, now())'" 2>&1); echo "superuser: exit $? ${out//$'\n'/ }"
}
[[ -z $AUTO ]] || echo "      nobody types a command here, so its column counts from the cut"
echo "      round  primary   confirmed  rows lost  holes  from the cut to a new write  from the command to it  takeover itself  old server confirms"
for r in $(seq "$ROUNDS"); do
  n=zl-cut-$r log=$T/$r.log
  setup "$A" "$B" "$n" || break
  [[ -z $AUTO ]] || { on "$B" "bin/akuda takeover $n --auto on" >"$T/$r.auto" 2>&1 || { cat "$T/$r.auto"; check "akuda takeover --auto on" 0 1; break; }; }
  was=$(boot "$A"); : >"$log"; start_writer "$log"
  if [[ ${SLEPT:-} == falling ]]; then falling || { check "round $r: the power goes while the standby goes to sleep" yes no; break; }; else sleep 8; fi
  if [[ -n ${SLEPT:-} && $SLEPT != falling ]]; then within 240 slept || { check "round $r: the standby sleeps, and $SLEPT segments wait" yes no; on "$B" "bin/akuda status $n"; break; }; fi
  cut=$(now)
  timeout 3 ssh -n -o BatchMode=yes "$A" "sudo sh -c 'echo b >/proc/sysrq-trigger'" >/dev/null 2>&1
  if [[ -z $AUTO ]]; then
    within 20 silent "$(addr "$A")" || check "round $r: the server is gone" yes no
    command=$(now)
    on "$B" "bin/akuda takeover $n --json" >"$T/$r.take" 2>"$T/$r.take.log"; code=$?
    quiet "round $r: akuda takeover" 0 $code; [[ $code == 0 ]] || cat "$T/$r.take.log"
    waited=$(jq -r .commits_waited "$T/$r.take") took=$(jq -r .seconds.total "$T/$r.take" | awk '{printf "%.1f", $1}')
    before=$(rows "$log"); within 15 more "$log" "$before"
  else
    # Rows from before the cut can still be on their way into the log for a moment.
    command=$cut; sleep 2; before=$(rows "$log"); within 60 more "$log" "$before"
    watcher "$B" "$n" >"$T/$r.take.log"
    took=$(sed -n 's/^\([0-9.]*\) s: checked at.*/\1/p' "$T/$r.take.log"); decided=$(sed -n 's/.*has not answered for \([0-9.]*\) s, to.*/\1/p' "$T/$r.take.log" | tail -1)
    waited=$([[ -n $took ]] && ! grep -q 'mode was not on at the end' "$T/$r.take.log" && echo true || echo false)
    [[ $waited == true && $r != 1 ]] || sed 's/^/      /' "$T/$r.take.log"
  fi
  sleep 1; stop_writer
  DATABASE_URL=$LINE $WRITER verify --log "$log" >"$T/$r.verify"; quiet "round $r: verify" 0 $?
  lost=$(value "$T/$r.verify" "rows lost") holes=$(value "$T/$r.verify" holes)
  quiet "round $r: confirmed rows lost" 0 "$lost"; quiet "round $r: holes" 0 "$holes"
  [[ "$lost$holes" == 00 ]] || cat "$T/$r.verify"
  quiet "round $r: commits waited at the end of the WAL" true "$waited"
  # The first row whose time, by the new primary's clock, is after the command.
  times=$(python3 - "$log" "$cut" "$command" "$([[ -z $AUTO ]] && echo 0 || echo 3)" <<'P'
import sys, re, datetime
log, cut, command, gap = sys.argv[1], float(sys.argv[2]), float(sys.argv[3]), float(sys.argv[4])
for line in open(log):
    t = re.search(r'\d{4}-\d\d-\d\dT[\d:.]+', line).group()
    t = datetime.datetime.fromisoformat(t[:26]).replace(tzinfo=datetime.timezone.utc).timestamp()
    # Without a command: the first row that only the new primary can have confirmed.
    if t >= command + gap: print(f"{t-cut:.1f} {t-command:.1f}"); break
else: print("never never")
P
)
  [[ "$times" != never* ]] || { check "round $r: a new write is confirmed" yes no; tail -3 "$log.out"; }

  within 240 ready "$A" || check "round $r: the old server is back" yes no
  quiet "round $r: it has booted again" yes "$([[ "$(boot "$A")" != "$was" ]] && echo yes || echo no)"
  within 20 running "$A" "$M" || on "$A" "vx machine start $M --wait" >/dev/null 2>&1
  within 60 on "$A" "vx machine exec $M --user postgres -- pg_isready -q" || check "round $r: the old Postgres runs" yes no
  try_old "$A" "$M" >"$T/$r.old"; confirmed=$(grep -c 'exit 0 *$' "$T/$r.old")
  quiet "round $r: writes that the old server confirms" 0 "$confirmed"; [[ $r != 1 && $confirmed == 0 ]] || sed 's/^/      /' "$T/$r.old"
  printf '      %5d  %-8s %10d %10s %6s %28s %23s %16s %20s\n' "$r" "$A" "$(rows "$log")" "$lost" "$holes" "${times% *}" "${times#* }" "$took" "$confirmed"
  echo "$times $took $(rows "$log") $lost $holes" >>"$T/all"
  clear_server "$A" "$n" & clear_server "$B" "$n" & clear_bucket "$DB" & wait
  [[ $failed == 0 ]] || break
  x=$A A=$B B=$x
done
echo "--- all rounds"
python3 - "$T/all" "$AUTO" <<'P'
import sys, statistics as s
auto = sys.argv[2] != ""
r = [l.split() for l in open(sys.argv[1])]
col = lambda i: [float((x[i] or "inf").replace("never", "inf")) for x in r]
print(f"power cuts                                  {len(r)}")
print(f"confirmed writes                            {int(sum(col(3)))}")
print(f"confirmed writes lost                       {int(sum(col(4)))}")
print(f"holes                                       {int(sum(col(5)))}")
for i, name in enumerate(["from the cut to the first new write", "from the command to the first new write", "akuda takeover itself"]):
    if auto and "command" in name: continue
    print(f"{name:43} median {s.median(col(i)):.1f} s, worst {max(col(i)):.1f} s")
P
quiet "the first new write came within 15 s of the $([[ -n $AUTO ]] && echo cut || echo command), in every round" yes "$(awk -v c=$([[ -n $AUTO ]] && echo 1 || echo 2) '$c == "never" || $c >= 15 {bad = 1} END {print bad ? "no" : "yes"}' "$T/all")"
quiet "rounds" "$ROUNDS" "$(wc -l <"$T/all")"
[[ $failed == 0 ]] && echo "POWER CUTS PASS" || { echo "POWER CUTS FAIL"; exit 1; }
