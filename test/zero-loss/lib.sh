# Shared by the tests of the zero-loss mode. They run on a third computer, which is only a
# client, and use two servers by their names for ssh. Each server has this repo in ~/akuda
# with the same build. This computer has ~/akuda-env.sh too, for the bucket.
set -uo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/../.."
. ~/akuda-env.sh
WRITER=${WRITER:-bin/writer}
T=$(mktemp -d); chmod 700 "$T"; failed=0
ME=$(ip -4 -o addr show scope global | awk '$2 ~ /^en/ {print $4; exit}' | cut -d/ -f1)

check() { if [[ "$2" == "$3" ]]; then echo "ok    $1: $3"; else echo "FAIL  $1: got $3, want $2"; failed=1; fi; }
# quiet: a check that only speaks up when it fails, for tests with many rounds.
quiet() { [[ "$2" == "$3" ]] || check "$@"; }
on() { ssh -T -n -o BatchMode=yes -o ConnectTimeout=3 -o ServerAliveInterval=3 -o ServerAliveCountMax=3 "$1" ". ~/akuda-env.sh; cd ~/akuda; $2"; }
addr() { ssh -T -G "$1" | sed -n 's/^hostname //p'; }
now() { date +%s.%N; }
since() { awk -v a="$1" -v b="$(now)" 'BEGIN {printf "%.1f", b - a}'; }
within() { local end=$((SECONDS + $1)); shift; until "$@" >/dev/null 2>&1; do ((SECONDS < end)) || return 1; sleep 0.5; done; }
operator() { curl -sS --fail --retry 3 -X "$1" --aws-sigv4 aws:amz:auto:s3 -K <(printf 'user = "%s:%s"\n' "$R2_KEY_ID" "$R2_SECRET") "$R2_ENDPOINT/$R2_BUCKET$2"; }
export -f operator; export R2_KEY_ID R2_SECRET R2_ENDPOINT R2_BUCKET
keys() { operator GET "?list-type=2&prefix=$(sed 's|/|%2F|g' <<<"$1")" | grep -o '<Key>[^<]*' | sed 's/<Key>//'; }

# setup A B NAME: a database on A with its standby on B, and the mode on. It sets M, PW,
# PORT, OLD, DB, LIN and LINE, which names both servers.
setup() {
  STARTED=$(date +%s) # what an older database of this name did is not of interest
  local a=$1 b=$2 n=$3 on_pid code=0
  on "$a" "bin/akuda create $n --disk ${DISK:-10G} --from $ME/32 --kit ~/$n.kit.json --kit-saved --json" >"$T/$n.create" 2>"$T/$n.log" || { cat "$T/$n.log"; check "akuda create $n" 0 1; return 1; }
  M=$(jq -r .machine "$T/$n.create") PW=$(jq -r .password "$T/$n.create") PORT=$(jq -r .port.port "$T/$n.create")
  DB=$(jq -r '.db // .database' "$T/$n.create") LIN=$(jq -r .lineage "$T/$n.create")
  on "$a" "cat ~/$n.crt" >"$T/$n.crt"
  on "$a" "umask 077; bin/akuda zero-loss on $n --receiver $(addr "$b") --link ~/$n.link.json --wait 6m" >"$T/$n.on" 2>&1 & on_pid=$!
  within 60 on "$a" "test -s ~/$n.link.json"
  for f in kit link; do ssh -T -n "$a" "cat ~/$n.$f.json" | ssh -T "$b" "umask 077; cat >~/$n.$f.json"; done
  on "$b" "bin/akuda standby $n --link ~/$n.link.json --kit ~/$n.kit.json --from $ME/32 ${STANDBY_OPTIONS:-}" >"$T/$n.standby" 2>&1 || { cat "$T/$n.standby"; check "akuda standby $n" 0 1; return 1; }
  wait $on_pid || code=$?
  [[ $code == 0 ]] || { cat "$T/$n.on"; check "akuda zero-loss on $n" 0 $code; return 1; }
  LINE=$(sed -n 's/^connection:  //p' "$T/$n.standby" | sed "s#app@#app:$PW@#; s#sslrootcert=[^&]*#sslrootcert=$T/$n.crt#")
  OLD="postgres://app:$PW@$(addr "$a"):$PORT/app?sslmode=verify-full&sslrootcert=$T/$n.crt&connect_timeout=2"
}
rows() { wc -l <"$1"; }
start_writer() { DATABASE_URL=$LINE $WRITER write --log "$1" --every "${EVERY:-10ms}" --timeout 2s >"$1.out" 2>&1 & WPID=$!; }
stop_writer() { kill -INT $WPID 2>/dev/null; wait $WPID; }
value() { sed -n "s/^$2  *\([^ ,]*\).*/\1/p" "$1"; }

# watcher SERVER NAME: what the automatic takeover said.
watcher() { on "$1" "sudo -n journalctl -u akuda-auto-$2 --since @$STARTED -o cat --no-pager" | grep -v 'pam_unix\|COMMAND=\|systemd\|^Start\|Deactivated'; }

# clear_server SERVER NAME...: removes what these databases have there.
clear_server() {
  local s=$1; shift
  on "$s" "for n in $*; do bin/akuda standby \$n --remove >/dev/null 2>&1; rm -f ~/\$n.kit.json ~/\$n.link.json ~/\$n.crt; done
    for n in $*; do for x in \$n \$n-standby \$n-receiver; do
      for m in \$(vx machine list --json | jq -r --arg n \$x '.machines[]|select(.name==\$n).id'); do
        vx machine stop \$m --force --wait >/dev/null 2>&1; for i in \$(seq 30); do vx machine remove \$m --disks all >/dev/null 2>&1 && break; sleep .5; done; done
      for p in \$(vx port list --json | jq -r --arg n \$x '.ports[]|select((.name//\"\")==\$n).id'); do vx port release \$p >/dev/null; done
      for w in \$(vx network list --json | jq -r --arg n \$x '.networks[]|select((.name//\"\")==\$n).id'); do vx network remove \$w >/dev/null; done
      for k in \$(vx secret store list --json | jq -r --arg n \$x '.stores[]|select((.name//\"\")==\$n).id'); do vx secret store remove \$k >/dev/null; done
    done; done"
}
# clear_bucket DB: removes one database's records and lineages from the bucket.
clear_bucket() {
  local db=$1 l m
  [[ "$db" == db_* ]] || return 1
  for l in $(operator GET "/akuda/v1/databases/$db.json" | jq -r '.history[].lineage'); do
    m=$(operator GET "/akuda/v1/lineages/$l/meta.json" | jq -r .owner_machine); echo "$l" >>"$T/lineages"
    { keys "akuda/v1/lineages/$l/"; echo "akuda/v1/machines/$m.json"; } | xargs -r -P 8 -I{} bash -c 'operator DELETE "/{}" >/dev/null'
  done
  keys "akuda/v1/databases/$db" | xargs -r -I{} bash -c 'operator DELETE "/{}" >/dev/null'
}
# sweep: an upload can end just after its lineage was cleared, so this looks once more.
sweep() {
  local l; [[ -e "$T/lineages" ]] || return 0
  while read -r l; do keys "akuda/v1/lineages/$l/"; done <"$T/lineages" | xargs -r -P 8 -I{} bash -c 'operator DELETE "/{}" >/dev/null'
}
