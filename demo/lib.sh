# Shared by prepare.sh and run.sh. Both run on akuda-1 and touch only the server
# akuda-3, the database "demo-shop" that they made, and its objects in the bucket.
set -euo pipefail
[[ " $(hostname -I)" == *" 10.132.0.2 "* ]] || { echo "This runs on akuda-1: gcloud compute ssh akuda-1 --zone europe-west1-b" >&2; exit 1; }
export PATH=$HOME/.local/bin:$HOME/.local/go/bin:$PATH
. ~/akuda-env.sh
. "$(dirname "${BASH_SOURCE[0]}")/../test/failure/lib.sh" # its bucket and cleanup functions
trap - EXIT; rm -rf "$TMP"; unset XDG_STATE_HOME
STATE=$HOME/akuda-demo TMP=$HOME/akuda-demo/tmp # private: umask is 077
mkdir -p "$TMP"
SHOP=demo-shop LOST=akuda-3 ZONE=europe-west1-b HERE=10.132.0.2
KIT=$STATE/$SHOP.recovery.json LOG=$STATE/rows.log
gc() { gcloud compute "$@" --quiet; }
mine() { vx $1 list --json | jq -r ".$2[] | select((.name // \"\") | test(\"^demo-shop(-|\$)\")) | .id"; }
# clean_server: removes everything named demo-shop from the server it runs on.
clean_server() {
  local x; remove_machines $(mine machine machines)
  for x in $(mine port ports); do vx port release "$x" >/dev/null || echo "left: $x"; done
  for x in $(mine point points); do within 15 vx point remove "$x" || echo "left: $x"; done
  for x in $(mine disk disks); do within 15 vx disk remove "$x" || echo "left: $x"; done
  for x in $(mine network networks); do within 5 vx network remove "$x" || echo "left: $x"; done
  for x in $(mine "secret store" stores); do within 5 vx secret store remove "$x" || echo "left: $x"; done
}
SSH=(-o BatchMode=yes -o ConnectTimeout=5 -o StrictHostKeyChecking=accept-new -o LogLevel=ERROR -o UserKnownHostsFile="$STATE/known_hosts" -i ~/.ssh/id_ed25519)
# akuda3 COMMAND: in the repo on akuda-3, with its settings.
akuda3() { ssh -n "${SSH[@]}" "$USER@$(cat "$STATE/ip")" ". ~/akuda-env.sh; cd ~/akuda; $1"; }
