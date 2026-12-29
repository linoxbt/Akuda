#!/usr/bin/env bash
# Gets both servers ready for run.sh. Runs on akuda-1:   demo/prepare.sh [--clean]
#
# It removes what the last demo left, makes or starts akuda-3, installs a new one
# with the README's own commands, and creates the database demo-shop there. About a
# minute if akuda-3 exists, 6 minutes if not. --clean stops after the removing.
# README_BRANCH=next installs that branch in place of main.
. "$(dirname "$0")/lib.sh"
say() { printf '\e[1;36m==>\e[0m %s\n' "$*"; }
stop() { printf '\e[1;31m==>\e[0m %s\n' "$*"; exit 1; }
where() { gc instances describe $LOST --zone $ZONE --format='value(networkInterfaces[0].networkIP)' >"$STATE/ip"; }

say "removing what the last demo left"
rm -f "$STATE/ready"; pkill -f "writer write --log $LOG" || true
DBS=() LINS=() OWNERS=(); [[ ! -e "$STATE/ids" ]] || . "$STATE/ids"
OWNERS+=($(mine machine machines)); clean_server
status=$(gc instances list --filter="name=$LOST" --format='value(status)')
if [[ -n "$status" && ( "$status" == RUNNING || "${1:-}" != --clean ) ]]; then
  [[ "$status" == RUNNING ]] || { say "starting $LOST"; gc instances start $LOST --zone $ZONE >/dev/null 2>&1; }
  where
  within 120 akuda3 'vx machine list' || stop "virtax does not answer on $LOST. If its installation was cut short, delete $LOST and run this again"
  OWNERS+=($(akuda3 "$(declare -f mine within remove_machines clean_server); mine machine machines; clean_server >&2; rm -f $SHOP.recovery.json"))
fi
if [[ ${#DBS[@]} -gt 0 ]]; then
  export -f operator; belongings "${OWNERS[@]}" >"$TMP/objects"
  xargs -r -P 8 -I{} bash -c 'operator DELETE "/{}" >/dev/null || echo "left: {}"' <"$TMP/objects"
  echo "    $(wc -l <"$TMP/objects") objects removed from the bucket"
fi
rm -f "$STATE/ids" "$KIT" "$LOG" "$STATE/url"
[[ "${1:-}" != --clean ]] || { say "clean"; exit 0; }

if [[ -z "$status" ]]; then
  say "$LOST does not exist. Making it, then the README's steps 1 to 4 on it"
  echo "$USER:$(cat ~/.ssh/id_ed25519.pub)" >"$TMP/keys"; rm -f "$STATE/known_hosts" "$STATE/install.log"
  gc instances create $LOST --zone $ZONE --machine-type n2-standard-4 --image ubuntu-2604-resolute-amd64-v20261222 --image-project ubuntu-os-cloud \
    --boot-disk-size 100GB --boot-disk-type pd-balanced --network default --enable-nested-virtualization --no-service-account --no-scopes \
    --metadata-from-file=ssh-keys="$TMP/keys" >"$TMP/create.log" 2>&1 || { cat "$TMP/create.log"; exit 1; }
  where
  within 180 ssh -n "${SSH[@]}" "$USER@$(cat "$STATE/ip")" true || stop "no ssh to $LOST"
  python3 test/failure/readme.py "$STATE/install.log" step:1 step:2 step:3 step:4 -- "${SSH[@]}" "$USER@$(cat "$STATE/ip")" >/dev/null || { tail -20 "$STATE/install.log"; exit 1; }
fi

say "creating the database $SHOP on $LOST, with 1000 customers"
[[ -x bin/akuda && -x bin/writer ]] || make build >/dev/null
scp -q "${SSH[@]}" demo/put.sh "$USER@$(cat "$STATE/ip"):akuda/bin/put"
akuda3 "bin/akuda create $SHOP --disk 5G --from $HERE/32 --kit $SHOP.recovery.json --kit-saved --json" >"$TMP/create.json"
akuda3 "cat $SHOP.recovery.json" >"$KIT"
jq -r '"DBS=(\(.database)) LINS=(\(.lineage)) OWNERS=(\(.machine)) M=\(.machine) LIN=\(.lineage)"' "$TMP/create.json" >"$STATE/ids"; . "$STATE/ids"
echo "postgres://app:$(jq -r .password "$TMP/create.json")@$(cat "$STATE/ip"):$(akuda3 'vx port list --json' | jq -r --arg m "$M" '.ports[] | select(.to.machine == $m) | .port')/app?sslmode=require" >"$STATE/url"
rm "$TMP/create.json"
akuda3 "vx machine exec $M -- psql -h /var/run/postgresql -U postgres -d app -qc \"create table customers as select n as id, 'customer ' || n as name from generate_series(1, 1000) n\""
gc instances describe $LOST --zone $ZONE --format='value(id)' >"$STATE/instance"
within 30 akuda3 "bin/akuda status $SHOP | grep -q ': PROTECTED'" || stop "$SHOP is not protected"
say "checking that $SHOP can be restored here"
bin/akuda restore $SHOP --latest --kit "$KIT" --dry-run 2>&1 | sed 's/^/    /'
touch "$STATE/ready"
say "Ready. Make the text large (80 columns wide), start recording, then run: demo/run.sh"
echo "    It deletes the server $LOST and its disk, for real."
