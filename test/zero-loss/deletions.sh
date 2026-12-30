#!/usr/bin/env bash
# F17 and F18: servers are really deleted in Google Cloud, with their disks.
#
# usage: deletions.sh FIRST SECOND rows [auto]  FIRST is deleted while a client commits small rows.
#                                          With auto nobody types a command after that
#        deletions.sh FIRST SECOND load    the same in the middle of a 5 GB load
#        deletions.sh FIRST SECOND both    both are deleted at once. FIRST is made again, and
#                                          the database is restored there from the bucket
#
# It DELETES the servers with these names. Make them again with server.sh.
. "$(dirname "$0")/lib.sh"
A=$1 B=$2 WHAT=$3 AUTO=${4:-} ZONE=europe-west1-b SIZE=5000 n=zl-del-$3 loader= gone_pid=
BENCH=${BENCH:-bin/walbench}
[[ $A == akuda-[23] && $B == akuda-[23] && $A != "$B" ]] || { echo "only akuda-2 and akuda-3 are test servers"; exit 1; }
trap 'stop_writer 2>/dev/null; kill $loader 2>/dev/null; sweep; rm -rf "$T"' EXIT
silent() { ! ping -c 1 -W 1 "$1"; }
there() { echo "$(gcloud compute instances list --filter="name=$1" --format='value(name)' | wc -l) $(gcloud compute disks list --filter="name=$1" --format='value(name)' | wc -l)"; }
delete() { gcloud compute instances delete "$1" --zone $ZONE --delete-disks=all --quiet 2>&1 | sed 's|projects/[^/]*|projects/[removed]|g; s/^/      /'; }
batches() { [[ -e $T/load ]] && wc -l <"$T/load" || echo 0; }
half() { (($(batches) >= SIZE / 20)); }
more() { (($(rows "$log") > before)); }

echo "      $A and $B: Akuda $(on "$A" 'git rev-parse --short HEAD') and $(on "$B" 'git rev-parse --short HEAD')"
[[ $WHAT != load ]] || DISK=20G
setup "$A" "$B" "$n" || exit 1
echo "ok    $n is on $A, its standby on $B, and commits wait for $B"
cp "$T/$n.crt" "$T/ca.crt"; ssh -T -n "$A" "cat ~/$n.kit.json" >"$T/kit"
[[ -z $AUTO ]] || { echo "\$ akuda takeover $n --auto on     (on $B)"; on "$B" "bin/akuda takeover $n --auto on"; check "akuda takeover --auto on" 0 $?; }
log=$T/rows; : >"$log"; start_writer "$log"; sleep 10
if [[ $WHAT == load ]]; then
  echo "      another client loads $SIZE MB of random rows, 10 MB in each commit"
  DATABASE_URL=$OLD $BENCH load $((SIZE * 1000000)) "$T/load" >"$T/load.out" 2>&1 & loader=$!
  within 900 half || { check "half of the load" yes no; tail -3 "$T/load.out"; exit 1; }
fi
at=$(rows "$log"); cut=$(now)
if [[ $WHAT == both ]]; then
  echo "\$ gcloud compute instances delete $A and $B --zone $ZONE --delete-disks=all --quiet, at the same time     ($at small rows so far)"
  delete "$A" & p=$!; delete "$B"; wait $p
  check "servers and disks named $A" "0 0" "$(there "$A")"; check "servers and disks named $B" "0 0" "$(there "$B")"
  before=$(rows "$log"); sleep 5; check "rows confirmed after that" 0 $(($(rows "$log") - before)); stop_writer
  [[ $failed == 0 ]] || exit 1
  echo "--- a new server"
  test/zero-loss/server.sh "$A" || { check "the new server" 0 1; exit 1; }
  ssh -T "$A" "umask 077; cat >~/$n.kit.json" <"$T/kit"
  echo "\$ akuda restore $n --latest --from $ME/32 --kit $n.kit.json --json     (on $A)"
  on "$A" "bin/akuda restore $n --latest --from $ME/32 --kit ~/$n.kit.json --json" >"$T/restore" 2>"$T/restore.log"; code=$?
  check "akuda restore --latest" 0 $code; [[ $code == 0 ]] || { cat "$T/restore.log"; exit 1; }
  LINE="postgres://app:$PW@$(addr "$A"):$(jq -r .port.port "$T/restore")/app?sslmode=verify-full&sslrootcert=$T/ca.crt&connect_timeout=2"
  DATABASE_URL=$LINE $WRITER verify --log "$log" >"$T/verify"; check "verify" 0 $?; sed 's/^/      /' "$T/verify"
  check "holes" 0 "$(value "$T/verify" holes)"
  echo "      the bucket is behind the second server, so confirmed writes are lost here: $(value "$T/verify" "seconds lost") s of them"
  # The restored machine has a name of its own, which begins with the database's.
  clear_server "$A" "$n" $(on "$A" "vx machine list --json" | jq -r --arg n "$n-" '.machines[].name | select(startswith($n))'); clear_bucket "$DB"
else
  echo "\$ gcloud compute instances delete $A --zone $ZONE --delete-disks=all --quiet     ($at small rows$([[ $WHAT != load ]] || echo " and $(($(batches) * 10)) MB") so far)"
  delete "$A" >"$T/gone" & gone_pid=$!
  within 180 silent "$(addr "$A")" || check "$A is gone" yes no
  dead=$(now); command=$dead
  if [[ -z $AUTO ]]; then
    on "$B" "bin/akuda takeover $n --json" >"$T/take" 2>"$T/take.log"; code=$?
    check "akuda takeover" 0 $code; [[ $code == 0 ]] || { cat "$T/take.log"; exit 1; }
  fi
  before=$(rows "$log"); within 30 more || { check "a new write is confirmed" yes no; tail -3 "$log.out"; }
  if [[ -n $AUTO ]]; then sleep 3
    watcher "$B" "$n" | sed 's/^/      /' | tee "$T/said"
    echo "{\"commits_waited\": $(grep -q 'mode was not on at the end' "$T/said" && echo false || echo true), \"seconds\": {\"total\": $(sed -n 's/^ *\([0-9.]*\) s: checked at.*/\1/p' "$T/said")}}" >"$T/take"
  fi
  sleep 2; stop_writer; kill $loader 2>/dev/null
  DATABASE_URL=$LINE $WRITER verify --log "$log" >"$T/verify"; check "verify" 0 $?; sed 's/^/      /' "$T/verify"
  check "confirmed rows lost" 0 "$(value "$T/verify" "rows lost")"; check "holes" 0 "$(value "$T/verify" holes)"
  check "commits waited at the end of the WAL" true "$(jq -r .commits_waited "$T/take")"
  if [[ $WHAT == load ]]; then
    check "the load had not ended" yes "$([[ $(batches) -lt $((SIZE / 10)) ]] && echo yes || echo no)"
    NEWURL="postgres://app:$PW@$(sed 's#.*@[^,/]*,\([^/]*\)/.*#\1#' <<<"$LINE")/app?sslmode=verify-full&sslrootcert=$T/ca.crt"
    read -r highest missing broken < <(DATABASE_URL=$NEWURL $BENCH batches)
    echo "      the load: $(($(batches) * 10)) MB were confirmed, and $((highest * 10)) MB are there"
    check "confirmed MB of the load that are lost" 0 $((highest >= $(batches) ? 0 : ($(batches) - highest) * 10))
    check "batches missing below the newest one, and batches with rows missing" "0 0" "$missing $broken"
  fi
  python3 - "$log" "$cut" "$command" "$(jq -r .seconds.total "$T/take")" "$([[ -z $AUTO ]] && echo "the command" || echo "the server fell silent")" <<'P'
import sys, re, datetime
log, order, command, took = sys.argv[1], *map(float, sys.argv[2:5])
times = [datetime.datetime.fromisoformat(re.search(r'\d{4}-\d\d-\d\dT[\d:.]+', l).group()[:26]).replace(tzinfo=datetime.timezone.utc).timestamp() for l in open(log)]
old, new = [t for t in times if t < command], [t for t in times if t >= command]
print(f"      the old server went on confirming for {old[-1]-order:.1f} s after the order to delete it")
print(f"      akuda takeover took {took:.1f} s, and the first new write was confirmed {new[0]-command:.1f} s after {sys.argv[5]}, {new[0]-old[-1]:.1f} s after the last old one")
P
  wait $gone_pid; cat "$T/gone"; check "servers and disks named $A" "0 0" "$(there "$A")"
  clear_server "$B" "$n"; clear_bucket "$DB"
fi
check "left in the bucket of $n" 0 "$(keys "akuda/v1/databases/$DB" | wc -l)"
[[ $failed == 0 ]] && echo "DELETION PASS" || { echo "DELETION FAIL"; exit 1; }
