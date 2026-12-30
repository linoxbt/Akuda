#!/usr/bin/env bash
# F13 to F15: what stops the second server's answer must stop the writes, and must never
# confirm one falsely.
#
# usage: outages.sh FIRST SECOND network|wrong|receiver|disk
#
#   network   the servers cannot reach each other while both run, and a client reaches both.
#             The second one takes over. No write may be confirmed by both.
#   wrong     the same, but the second one takes over by itself: it cannot know that the first
#             one still runs. A wrong guess may cost a switch, but never a confirmed write.
#   receiver  the receiver dies and stays away, comes back, and the mode is switched off
#   disk      the disk for received WAL is full, and has room again
. "$(dirname "$0")/lib.sh"
A=$1 B=$2 WHAT=$3 N=zl-$3 PSQL=${PSQL:-psql}
WAL=/var/lib/akuda/standby/$N/wal
heal() { for p in "$A $B" "$B $A"; do on "${p% *}" "sudo ip route del blackhole $(addr "${p#* }")/32 2>/dev/null"; done; }
undo() { stop_writer 2>/dev/null; [[ $WHAT != network && $WHAT != wrong ]] || heal; sweep; rm -rf "$T"; }
trap undo EXIT
frozen() { local a b; sleep 3; a=$(rows "$T/log"); sleep 6; b=$(rows "$T/log"); check "rows confirmed in 6 s, $1" 0 $((b - a)); }
goes_on() { local a; a=$(rows "$T/log"); more() { (($(rows "$T/log") > a + 5)); }; t=$(now); check "writes are confirmed again, $1" yes "$(within 30 more && echo yes || echo no)"; echo "      after $(since "$t") s"; }
state() { on "$1" "bin/akuda status $N" >"$T/status" 2>&1; sed -n "s/^$N: //p" "$T/status"; }
says() { check "status $1" "$3" "$(state "$2")"; sed -n 2p "$T/status" | cut -c1-230; }
verify() { DATABASE_URL=$LINE $WRITER verify --log "$T/log" >"$T/verify"; check "verify" 0 $?; sed 's/^/      /' "$T/verify"
  check "confirmed rows lost" 0 "$(value "$T/verify" "rows lost")"; check "holes" 0 "$(value "$T/verify" holes)"; }

if [[ $WHAT == disk ]]; then # a small file system of its own, so that nothing else runs full
  on "$B" "sudo mkdir -p $WAL && sudo truncate -s 500M /var/lib/$N.img && sudo mkfs.ext4 -q -m 0 /var/lib/$N.img && sudo mount -o loop /var/lib/$N.img $WAL"
fi
setup "$A" "$B" "$N" || exit 1
: >"$T/log"; start_writer "$T/log"; sleep 4
says "on the first server" "$A" PROTECTED

case $WHAT in
network|wrong)
  check "a client's write to the first server" 0 "$("$PSQL" "$OLD" -XAtqc "create table split (n int); insert into split values (0)" >/dev/null 2>&1; echo $?)"
  [[ $WHAT != wrong ]] || { echo "\$ akuda takeover $N --auto on, on the second server"; on "$B" "bin/akuda takeover $N --auto on"; check "akuda takeover --auto on" 0 $?; }
  echo "--- neither server can reach the other. Both run, and the client reaches both"
  on "$A" "sudo ip route add blackhole $(addr "$B")/32" & on "$B" "sudo ip route add blackhole $(addr "$A")/32" & wait $! ; sleep 1
  check "the second server reaches the first" no "$(on "$B" "ping -c1 -W1 $(addr "$A") >/dev/null 2>&1 && echo yes || echo no")"
  check "the client reaches the first" yes "$(ping -c1 -W1 "$(addr "$A")" >/dev/null && echo yes || echo no)"
  [[ $WHAT == wrong ]] || { frozen "before any takeover"; says "on the first server" "$A" "WRITES STOPPED"; }
  old() { PGCONNECT_TIMEOUT=2 timeout "$1" "$PSQL" "$OLD" -XAtqc "insert into split values ($2)" >"$T/old" 2>&1; echo $?; }
  # A second client writes to the first server all the time, from before the takeover on.
  (i=0; while [[ ! -e $T/enough ]]; do i=$((i + 1)); echo "$(old 4 $i) $(head -c 90 "$T/old" | tr '\n' ' ')"; sleep 0.5; done >"$T/split") & split=$!
  if [[ $WHAT == wrong ]]; then
    goes_on "by the second server, and nobody typed a command"
    on "$B" "sudo -n journalctl -u akuda-auto-$N -o cat --no-pager" | grep -v systemd | sed 's/^/      /'
  else
    echo "\$ akuda takeover $N, on the second server"
    on "$B" "bin/akuda takeover $N --json" >"$T/take" 2>"$T/take.log"; check "akuda takeover" 0 $?
    goes_on "by the second server"
  fi
  echo "--- the network is back"
  heal; sleep 12
  touch "$T/enough"; wait $split
  echo "      tries to write to the first server, from before the takeover until 12 s after the network was back: $(wc -l <"$T/split")"
  check "confirmed by the first server" 0 "$(grep -c '^0 ' "$T/split")"
  echo "      what became of them (124 is no answer in 4 s):"; sort "$T/split" | uniq -c | sed 's/^/      /'
  says "on the second server" "$B" PROTECTED
  stop_writer; verify ;;
receiver)
  echo "--- the receiver is killed once. systemd starts it again"
  on "$B" "sudo systemctl kill -s KILL akuda-receiver-$N"; goes_on "after a kill"
  echo "--- it dies and stays away"
  on "$B" "sudo systemctl stop akuda-receiver-$N"
  frozen "without a receiver"
  says "on the first server" "$A" "WRITES STOPPED"; says "on the second server" "$B" "STANDBY NOT READY"
  echo "--- it comes back"
  on "$B" "sudo systemctl start akuda-receiver-$N"; goes_on "with the receiver"
  sleep 4; says "on the first server" "$A" PROTECTED; says "on the second server" "$B" "STANDBY READY"
  stop_writer; verify; start_writer "$T/log"; sleep 2
  check "the record in the bucket says that commits wait" "$LIN" "$(operator GET "/akuda/v1/databases/$DB.json" | jq -r .zero_loss)"
  echo "--- it dies again, and the mode is switched off"
  on "$B" "sudo systemctl stop akuda-receiver-$N"; frozen "without a receiver"
  on "$A" "bin/akuda zero-loss off $N"; check "akuda zero-loss off" 0 $?
  goes_on "without the mode"
  check "a takeover is refused after that" 1 "$(on "$B" "bin/akuda takeover $N" >"$T/take" 2>&1; echo $?)"; head -1 "$T/take" | cut -c1-250; check "because commits do not wait" yes "$(grep -q 'commits do not wait for this server' "$T/take" && echo yes || echo no)"
  check "and has not shut the first server out" no "$(on "$B" "test -e /var/lib/akuda/standby/$N/fence && echo yes || echo no")"
  stop_writer; verify ;;
disk)
  echo "--- the disk for received WAL fills up"
  on "$B" "df -h --output=size,avail $WAL | tail -1; free=\$(df -B1 --output=avail $WAL | tail -1); sudo fallocate -l \$((free - 20000000)) $WAL/filler"
  stopped() { [[ "$(state "$A")" == "WRITES STOPPED" ]]; }
  t=$(now); check "writes stop" yes "$(within 60 stopped && echo yes || echo no)"; echo "      after $(since "$t") s"
  frozen "with a full disk"
  says "on the first server" "$A" "WRITES STOPPED"; says "on the second server" "$B" "STANDBY NOT READY"
  check "status names the disk" yes "$(grep -q 'disk with the received WAL is full' "$T/status" && echo yes || echo no)"
  echo "--- there is room again"
  on "$B" "sudo rm $WAL/filler"; goes_on "with room on the disk"
  sleep 4; says "on the first server" "$A" PROTECTED
  echo "--- a takeover after all that"
  on "$B" "bin/akuda takeover $N --json" >"$T/take" 2>"$T/take.log"; check "akuda takeover" 0 $?
  goes_on "by the second server"; stop_writer; verify ;;
esac
clear_server "$A" "$N" & { [[ $WHAT != disk ]] || on "$B" "sudo systemctl stop akuda-receiver-$N akuda-keeper-$N 2>/dev/null; sudo umount $WAL; sudo rm -f /var/lib/$N.img"; clear_server "$B" "$N"; } & clear_bucket "$DB" & wait
[[ $failed == 0 ]] && echo "OUTAGE PASS" || { echo "OUTAGE FAIL"; exit 1; }
