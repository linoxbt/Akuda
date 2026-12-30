#!/usr/bin/env bash
# What is lost when a server is deleted in the middle of a 5 GB load, while another
# client commits small rows. It is a measurement: it passes with any loss, but not
# with a hole.
#
#   test/failure/bulk-load.sh prepare   makes akuda-3 and installs it as the README says
#   test/failure/bulk-load.sh           the test: it DELETES akuda-3 and its disk
#
# Runs on akuda-1, where the database is restored. Both clients run there too.
. "$(dirname "$0")/../../demo/lib.sh"
STATE=$HOME/akuda-bulk; mkdir -p "$STATE"
if [[ "${1:-}" == prepare ]]; then
  [[ $(gc instances list --filter="name=$LOST" --format='value(name)' | wc -l) == 0 ]] || { echo "$LOST exists"; exit 1; }
  echo "$USER:$(cat ~/.ssh/id_ed25519.pub)" >"$STATE/keys"; rm -f "$STATE/known_hosts" "$STATE/install.log"
  gc instances create $LOST --zone $ZONE --machine-type n2-standard-4 --image ubuntu-2604-resolute-amd64-v20261222 --image-project ubuntu-os-cloud \
    --boot-disk-size 100GB --boot-disk-type pd-balanced --network default --enable-nested-virtualization --no-service-account --no-scopes \
    --metadata-from-file=ssh-keys="$STATE/keys"
  gc instances describe $LOST --zone $ZONE --format='value(networkInterfaces[0].networkIP)' >"$STATE/ip"
  SSH=(-o BatchMode=yes -o ConnectTimeout=5 -o StrictHostKeyChecking=accept-new -o LogLevel=ERROR -o UserKnownHostsFile="$STATE/known_hosts" -i ~/.ssh/id_ed25519)
  within 180 ssh -n "${SSH[@]}" "$USER@$(cat "$STATE/ip")" true || { echo "no ssh to $LOST"; exit 1; }
  python3 test/failure/readme.py "$STATE/install.log" step:1 step:2 step:3 step:4 -- "${SSH[@]}" "$USER@$(cat "$STATE/ip")" >/dev/null || { tail -20 "$STATE/install.log"; exit 1; }
  echo "$LOST is ready"; exit 0
fi
IP=$(cat "$STATE/ip") KNOWN=$STATE/known_hosts
. "$(dirname "$0")/lib.sh" # again: this run has its own names, folder and cleanup
loader=; trap 'c=$?; kill $loader 2>/dev/null || true; (exit $c); cleanup' EXIT
SSH=(-o BatchMode=yes -o ConnectTimeout=5 -o LogLevel=ERROR -o ServerAliveInterval=2 -o ServerAliveCountMax=2 -o UserKnownHostsFile="$KNOWN" -i ~/.ssh/id_ed25519)
there() { ssh -n "${SSH[@]}" "$USER@$IP" ". ~/akuda-env.sh; cd ~/akuda; $1"; }
SIZE=5000 # MB
batches() { [[ -e "$TMP/load.log" ]] && wc -l <"$TMP/load.log" || echo 0; } # of 10 MB, confirmed
half() { [[ $(batches) -ge $((SIZE / 20)) ]]; }

echo "--- the server to lose: $LOST, $(there '. /etc/os-release; echo "$PRETTY_NAME, $(nproc) CPUs, $(vx version | cut -d, -f1), Akuda $(git rev-parse --short HEAD)"')"
echo "\$ akuda create $NAME --disk 20G --from $HERE/32 --kit kit.json --kit-saved --json     (on $LOST)"
there "umask 077; bin/akuda create $NAME --disk 20G --from $HERE/32 --kit $NAME.json --kit-saved --json" >"$TMP/create.out"
there "cat $NAME.json" >"$KIT"; shop_is "$TMP/create.out"; OLDM=$M
URL="postgres://app:$PASSWORD@$IP:$(jq -r .port.port "$TMP/create.out")/app?sslmode=require"
echo "--- a client commits small rows from here, and another begins to load $SIZE MB of random rows, 10 MB in each commit"
touch "$LOG"; DATABASE_URL=$URL bin/writer write --log "$LOG" --every 5ms >"$TMP/writer.out" 2>&1 & writer=$!
reach 1000; sleep 12
echo "      before the load: $(rows) small rows"; there "bin/akuda status $NAME" 2>&1 | show || true
began=$(date +%s.%N)
DATABASE_URL=$URL bin/walbench load $((SIZE * 1000000)) "$TMP/load.log" >"$TMP/load.out" 2>&1 & loader=$!
within 900 half || { echo "the load is stuck"; exit 1; }
echo "      half is loaded after $(awk -v a="$began" -v b="$(date +%s.%N)" 'BEGIN {printf "%.0f", b - a}') s. akuda status:"
there "bin/akuda status $NAME" 2>&1 | show || true
echo "--- the server is deleted"
at=$(rows); echo "\$ gcloud compute instances delete $LOST --zone $ZONE --delete-disks=all --quiet     ($(utc), $at small rows and $(($(batches) * 10)) MB so far)"
gc instances delete $LOST --zone $ZONE --delete-disks=all 2>&1 | show
check "servers and disks named $LOST" "0 0" "$(gc instances list --filter="name=$LOST" --format='value(name)' | wc -l) $(gc disks list --filter="name=$LOST" --format='value(name)' | wc -l)"
at="$(rows) $(batches)"; sleep 5; check "commits confirmed after that" "$at" "$(rows) $(batches)"
check "the load had not ended" yes "$([[ $(batches) -lt $((SIZE / 10)) ]] && echo yes || echo no)"
stop_writer; kill $loader 2>/dev/null || true; loader=
last=$(tail -1 "$LOG" | cut -d' ' -f2); echo "      $(rows) small rows and $(($(batches) * 10)) MB were confirmed, the last small row at $last"
echo "--- its database is restored on this server"
code=$(restore latest --latest); check "akuda restore --latest" 0 "$code"; show "$TMP/latest.err" "$TMP/latest.out"
[[ $code == 0 ]] || finish
check "verify" 0 "$(verify latest)"; show "$TMP/result"
check "holes" 0 "$(value holes)"
echo "\$ walbench batches"
read -r highest missing broken < <(DATABASE_URL=$(url "$(machine latest)") bin/walbench batches)
echo "      the load: $((highest * 10)) of $(($(batches) * 10)) confirmed MB are back, so $((($(batches) - highest) * 10)) MB are lost"
check "batches missing below the newest one, and batches with rows missing" "0 0" "$missing $broken"
echo "      in short: rows lost $(value 'rows lost'), seconds lost $(value 'seconds lost'), holes $(value holes), of the load $((($(batches) - highest) * 10)) MB lost"
finish
