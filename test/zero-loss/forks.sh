#!/usr/bin/env bash
# F12: forks of a zero-loss database. A fork is a copy with memory: it wakes with the
# receiver's connection, the slot, and the setting that makes commits wait.
#
# usage: forks.sh FIRST SECOND on|off COUNT     on or off: the guest service
#
# Each fork writes a row with a text of its own. If the receiver took WAL from a fork, or
# the original, the text would be in the second server's files. Each row has its text twice, as one that
# lies across two pages of the WAL is not found. At the end the database on the
# second server must hold every text of the original and none of a fork.
. "$(dirname "$0")/lib.sh"
A=$1 B=$2 GUEST=$3 COUNT=$4 N=zl-fork-$3
trap 'stop_writer 2>/dev/null; sweep; rm -rf "$T"' EXIT
PSQL=${PSQL:-psql}
sql() { on "$A" "vx machine exec $1 --user postgres -- psql -U postgres -d app -XAtqc \"$2\""; }
# in_wal TEXT: how many files at the receiver have it. The receiver renames a file that is
# full, and grep then ends with 2 because it cannot read one, so it looks again.
in_wal() { on "$B" "for t in 1 2 3 4 5; do out=\$(sudo env LC_ALL=C grep -l -a -F -e '$1' /var/lib/akuda/standby/$N/wal/*); [ \$? -le 1 ] && { echo -n \"\$out\" | grep -c .; exit 0; }; sleep .2; done 2>/dev/null; echo unreadable"; }
# longest FROM: the longest time between two confirmed rows after row FROM, in seconds.
longest() { tail -n "+$1" "$T/log" | awk '{split($2, t, /[:TZ]/); s = t[2] * 3600 + t[3] * 60 + t[4]; if (p != "" && s - p > m) m = s - p; p = s} END {printf "%.1f", m}'; }
# as_client TEXT: a commit in the fork by its own client. It has 5 seconds.
as_client() {
  local url out
  url=$(jq -r .url "$T/fork.json" | sed "s#sslrootcert=[^&]*#sslrootcert=$T/fork.crt#")
  out=$(PGCONNECT_TIMEOUT=3 timeout 5 "$PSQL" "$url" -XAtqc "insert into marks values ('$1 $1')" 2>&1); echo "$?${out:+ $out}"
}
setup "$A" "$B" "$N" || exit 1
sql "$M" "create table marks (m text); alter table marks owner to app" >/dev/null
if [[ $GUEST == off ]]; then
  on "$A" "vx machine services $M >/dev/null"; sleep 3
fi
: >"$T/log"; start_writer "$T/log"; sleep 2
echo "      fork  commits wait  its client's commit  waiting in it  its text at the receiver  the original's text there  confirmed meanwhile  longest wait"
for i in $(seq "$COUNT"); do
  from=$(rows "$T/log") f=$N-f$i mark="fork-$i-$RANDOM$RANDOM" own="original-$i-$RANDOM$RANDOM"
  on "$A" "bin/akuda fork $N --name $f --from $ME/32 --cert ~/$f.crt --json" >"$T/fork.json" 2>"$T/fork.log" || { cat "$T/fork.log"; check "fork $i" 0 1; break; }
  on "$A" "cat ~/$f.crt" >"$T/fork.crt"; F=$(jq -r .machine "$T/fork.json")
  waits=$(jq -r .commits_wait "$T/fork.json")
  got=$(as_client "$mark")
  inside=$(sql "$F" "select count(*) from pg_stat_activity where wait_event = 'SyncRep'")
  # So that the row is in the fork's WAL in any case, and is sent if it can be.
  sql "$F" "set synchronous_commit = local; insert into marks values ('$mark $mark')" >/dev/null
  code=$(PGCONNECT_TIMEOUT=3 timeout 8 "$PSQL" "$LINE" -XAtqc "insert into marks values ('$own $own')" >/dev/null 2>&1; echo $?)
  [[ $code != 0 ]] || echo "$own $own" >>"$T/own"
  quiet "fork $i: a commit of the original" 0 "$code"
  sleep 1; stolen=$(in_wal "$mark") there=$(in_wal "$own")
  if [[ $GUEST == on ]]; then
    quiet "fork $i: commits wait" false "$waits"; quiet "fork $i: its client's commit" 0 "$got"
    quiet "fork $i: slots left in it" 0 "$(sql "$F" "select count(*) from pg_replication_slots")"
  else
    quiet "fork $i: commits wait" true "$waits"; quiet "fork $i: its client's commit gets no answer" 124 "$got"
    quiet "fork $i: a commit waits in it" yes "$([[ $inside -ge 1 ]] && echo yes || echo "no, $inside")"
  fi
  quiet "fork $i: files at the receiver with its text" 0 "$stolen"
  quiet "fork $i: the original's text is at the receiver" yes "$([[ $there =~ ^[1-9] ]] && echo yes || echo "no, $there")"
  [[ $there =~ ^[1-9] ]] || on "$B" "sudo rm -rf /var/tmp/akuda-wal-$i; sudo cp -a /var/lib/akuda/standby/$N/wal /var/tmp/akuda-wal-$i; sudo ls -l --time-style=full-iso /var/tmp/akuda-wal-$i"
  if [[ $GUEST == off && $i == 1 ]]; then
    # wal_sender_timeout is 10 s. The inherited connection ends then, and that must not release anything.
    sleep 25; check "after 25 s more, the first fork's commit still waits" yes "$([[ $(sql "$F" "select count(*) from pg_stat_activity where wait_event = 'SyncRep'") -ge 1 ]] && echo yes || echo no)"
  fi
  more=$(($(rows "$T/log") - from))
  quiet "fork $i: the original confirmed writes meanwhile" yes "$([[ $more -gt 50 ]] && echo yes || echo "no, $more")"
  printf '      %4d  %12s  %19s  %13s  %24s  %25s  %19s  %10s s\n' "$i" "$waits" "$([[ $got == 0 ]] && echo confirmed || echo 'no answer')" "$inside" "$stolen" "$([[ $there =~ ^[1-9] ]] && echo yes || echo "no, $there")" "$more" "$(longest $((from + 1)))"
  clear_server "$A" "$f"; operator DELETE "/akuda/v1/machines/$F.json" >/dev/null
  [[ $failed == 0 ]] || break
done
echo "--- at the end the second server takes over, and must have all that the original confirmed"
on "$B" "bin/akuda takeover $N --json" >"$T/take" 2>"$T/take.log"; check "akuda takeover" 0 $?
sleep 6; stop_writer
"$PSQL" "$LINE" -XAtqc "select m from marks" | sort >"$T/marks"
check "the original's $(wc -l <"$T/own") confirmed texts, in the database on the second server" "$(wc -l <"$T/own")" "$(sort "$T/own" | comm -12 - "$T/marks" | wc -l)"
check "texts of a fork in it" 0 "$(grep -c ^fork- "$T/marks")"
DATABASE_URL=$LINE $WRITER verify --log "$T/log" >"$T/verify"; check "verify" 0 $?; sed 's/^/      /' "$T/verify"
check "confirmed rows lost" 0 "$(value "$T/verify" "rows lost")"; check "holes" 0 "$(value "$T/verify" holes)"
clear_server "$A" "$N" & clear_server "$B" "$N" & clear_bucket "$DB" & wait
[[ $failed == 0 ]] && echo "FORKS PASS" || { echo "FORKS FAIL"; exit 1; }
