#!/usr/bin/env bash
# F8: the server is deleted, disk and all, while a client writes to its database.
# A new server is made from the stock image and set up with the one line of README.md, and
# the database is restored there from the bucket and the kit, first as README.md says and
# then to a chosen time as docs/INSTALL.md says.
#
#   F8_STATE=DIR test/failure/f8.sh lose OLD       does README step 5 on OLD, then deletes OLD
#   F8_STATE=DIR test/failure/f8.sh recover NEW    makes NEW, sets it up and restores there
#
# Two parts, because `recover` can then be tried again on another new server. DIR is
# private: it keeps the kit, the writer's log and the password, as an operator would
# away from the server. OLD is a Google Cloud server and a name for ssh. It has the
# repo in ~/akuda and ~/akuda-env.sh. Needs gcloud, R2_* and VIRTAX_* like lib.sh,
# and runs on a third computer. README_BRANCH=next tests that branch before it is
# merged: it is cloned in place of main. It only ever deletes OLD.
: "${F8_STATE:?}"
. "$(dirname "$0")/lib.sh"
CODE=0; trap 'CODE=$?; kill $writer $tunnel 2>/dev/null || true; rm -rf "$TMP"; exit $CODE' EXIT
tunnel=
export README_BRANCH=${README_BRANCH:-main}; BRANCH=$README_BRANCH
mkdir -p "$F8_STATE"; chmod 700 "$F8_STATE"
LOG=$F8_STATE/rows.log KIT=$F8_STATE/shop.recovery.json PROGRESS=$F8_STATE/progress.log
ZONE=europe-west1-b IMAGE=ubuntu-2604-resolute-amd64-v20261222
gc() { gcloud compute "$@" --quiet; }
there() { gc "$1" list --filter="name=$2" --format='value(name)' | wc -l; } # instances|disks NAME: how many
record() { operator GET "/akuda/v1/databases/$1.json"; } # DATABASE-ID
owner() { operator GET "/akuda/v1/lineages/$1/meta.json" | jq -r .owner_machine; }
. "$F8_STATE/ids" 2>/dev/null || true # OLD, DB, OLDLIN, OLDM and MACHINES once `lose` has run

# connect MACHINE SSH-ARGS...: a tunnel to its Postgres, as DATABASE_URL.
connect() {
  local m=$1 host local; shift
  [[ -z "$tunnel" ]] || { kill $tunnel 2>/dev/null; wait $tunnel 2>/dev/null; } || true
  host=$(ssh -n "$@" ". ~/akuda-env.sh && vx machine get $m --json" | jq -r '.shape.devices[] | select(.kind == "net").address')
  local=$((20000 + RANDOM % 10000))
  ssh -N -o ExitOnForwardFailure=yes -o ServerAliveInterval=2 -o ServerAliveCountMax=2 -L "127.0.0.1:$local:$host:5432" "$@" & tunnel=$!
  within 15 bash -c "exec 3<>/dev/tcp/127.0.0.1/$local"
  export DATABASE_URL="postgres://app:$(cat "$F8_STATE/password")@127.0.0.1:$local/app?sslmode=require"
}

lose() {
  local old=$1 ip at lost
  [[ ! -e "$LOG" ]] || { echo "$F8_STATE is in use"; exit 1; }
  check "objects in the bucket before the test" 0 "$(keys akuda/ | wc -l)"
  ip=$(ssh -n "$old" "ip route get 1.1.1.1 | grep -oP 'src \K\S+'")
  echo "      $old: $(ssh -n "$old" '. /etc/os-release; echo "$PRETTY_NAME, kernel $(uname -r), up since $(uptime -s) UTC"'), $ip"
  echo "--- README step 5 on the server that will be lost"
  README_BEFORE_KIT="umask 077; scp -q $old:akuda/shop.recovery.json $KIT && echo copied" \
    python3 test/failure/readme.py "$PROGRESS" "type:. ~/akuda-env.sh; cd ~/akuda; IP=$ip" step:5 -- "$old" || { echo "F8 FAILED"; exit 1; }
  head -1 "$PROGRESS.passwords" >"$F8_STATE/password"
  DB=$(jq -r .id "$KIT"); OLDLIN=$(record "$DB" | jq -r .current_lineage); OLDM=$(owner "$OLDLIN")
  # Also the machines of the fork and the drill, which nobody can ask for later.
  MACHINES=$(keys akuda/v1/machines/ | sed 's|.*/||; s/\.json//' | xargs)
  printf "%s=%q\n" OLD "$old" DB "$DB" OLDLIN "$OLDLIN" OLDM "$OLDM" MACHINES "$MACHINES" >"$F8_STATE/ids"
  echo "      database $DB, lineage $OLDLIN, machine $OLDM"
  echo "--- a writer here, through ssh, and the server is deleted under it"
  connect "$OLDM" "$old"; touch "$LOG"
  bin/writer write --log "$LOG" --every 5ms >"$TMP/writer.out" 2>&1 & writer=$!
  reach 1000; sleep 30
  at=$(rows); echo "\$ gcloud compute instances delete $old --zone $ZONE --delete-disks=all --quiet     ($(utc), $at rows so far)"
  gc instances delete "$old" --zone $ZONE --delete-disks=all 2>&1 | show
  check "servers named $old in Google Cloud" 0 "$(there instances "$old")"
  check "disks named $old" 0 "$(there disks "$old")"
  check "the writer was still trying" yes "$(yes_no kill -0 $writer)"
  at=$(rows); sleep 5; check "rows confirmed after that" 0 $(($(rows) - at))
  stop_writer
  lost=$(tail -1 "$LOG" | cut -d' ' -f2); echo "      $(rows) rows confirmed, the last at $lost"
  echo "      left of the database: the bucket, and here the kit, its password and the writer's log"
  [[ $failed == 0 ]] && echo "F8 PART 1 DONE: the server is lost" || { echo "F8 FAILED"; exit 1; }
}

# after latest|at: checks the database that a restore just made.
after() {
  local lin m c=0; read -r NEW_IP <"$F8_STATE/new-ip"; ssh_new
  lin=$(record "$DB" | jq -r .current_lineage); m=$(owner "$lin")
  check "a new lineage" yes "$([[ "$lin" != "$OLDLIN" && "$lin" != "$(cat "$F8_STATE/last-lineage" 2>/dev/null)" ]] && echo yes || echo no)"; echo "$lin" >"$F8_STATE/last-lineage"
  echo "      lineage $lin, machine $m"; echo "$m" >>"$F8_STATE/new-machines"
  connect "$m" "${NEW[@]}"
  local args=(); [[ $1 != at ]] || args=(--at "$(cat "$F8_STATE/at")")
  echo "\$ writer verify --log rows.log ${args[*]}"
  bin/writer verify --log "$LOG" "${args[@]}" >"$TMP/result" 2>&1 || c=$?
  show "$TMP/result"; check "verify" 0 $c; check "holes" 0 "$(value holes)"
  if [[ $1 == at ]]; then check "rows lost up to the chosen time" 0 "$(value 'rows lost')"
  else
    check "seconds lost, at most 15" yes "$(awk -v s="$(value 'seconds lost')" 'BEGIN {print (s != "" && s <= 15) ? "yes" : "no"}')"
  fi
  ssh -n "${NEW[@]}" ". ~/akuda-env.sh && cd ~/akuda && bin/akuda status shop" >"$TMP/status" 2>&1 || true; show "$TMP/status"
  check "akuda status" "shop: PROTECTED" "$(head -1 "$TMP/status")"
  [[ $failed == 0 ]]
}
ssh_new() { NEW=(-i ~/.ssh/id_ed25519 -o IdentitiesOnly=yes -o BatchMode=yes -o ConnectTimeout=5 -o StrictHostKeyChecking=accept-new -o UserKnownHostsFile="$F8_STATE/known-$NEW_IP-$(cat "$F8_STATE/new-id")" "$USER@$NEW_IP"); }

recover() {
  local new=$1 start ready
  check "servers and disks named $OLD, the lost one" "0 0" "$(there instances "$OLD") $(there disks "$OLD")"
  check "servers named $new before this" 0 "$(there instances "$new")"; [[ $failed == 0 ]] || exit 1
  local public; public=$(cd / && env -u GH_TOKEN -u GITHUB_TOKEN GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null GIT_TERMINAL_PROMPT=0 git ls-remote https://github.com/linoxbt/Akuda.git refs/heads/$BRANCH | cut -f1)
  check "the README here is the public one, by the commit of $BRANCH" "$public" "$(git rev-parse HEAD)"
  # A time in the middle of the writer's run, for --at.
  sed -n "$(($(rows) / 2))p" "$LOG" | cut -d' ' -f2 >"$F8_STATE/at"
  echo "--- a new server from the stock image"
  start=$(date +%s)
  echo "$USER:$(cat ~/.ssh/id_ed25519.pub)" >"$TMP/keys"
  echo "\$ gcloud compute instances create $new --zone $ZONE --machine-type n2-standard-4 --image $IMAGE --boot-disk-size 100GB --boot-disk-type pd-balanced --network default --enable-nested-virtualization --no-service-account --no-scopes, and an SSH key"
  gc instances create "$new" --zone $ZONE --machine-type n2-standard-4 --image $IMAGE --image-project ubuntu-os-cloud --boot-disk-size 100GB --boot-disk-type pd-balanced \
    --network default --enable-nested-virtualization --no-service-account --no-scopes --metadata-from-file=ssh-keys="$TMP/keys" 2>&1 | show
  NEW_IP=$(gc instances describe "$new" --zone $ZONE --format='value(networkInterfaces[0].networkIP)')
  gc instances describe "$new" --zone $ZONE --format='value(id)' >"$F8_STATE/new-id"; echo "$NEW_IP" >"$F8_STATE/new-ip"; ssh_new
  rm -f "$F8_STATE/last-lineage"
  within 180 ssh -n "${NEW[@]}" true || { echo "no ssh to $new"; exit 1; }
  ready=$(date +%s); echo "      it answers over ssh after $((ready - start)) s"
  echo "--- what is on it"
  ssh -n "${NEW[@]}" '. /etc/os-release; echo "$PRETTY_NAME, kernel $(uname -r), $(nproc) CPUs, $(free -g | awk "/Mem/ {print \$2}") GiB, disk $(df -h / | awk "END {print \$2}"), up since $(uptime -s) UTC"
    echo "home: $(ls -A ~ | xargs)"; ls -d /opt/akuda /var/lib/virtax /etc/virtax 2>&1; echo "virtax services: $(systemctl list-unit-files | grep -c virtax)"; ls -l /dev/kvm' 2>&1 | show
  echo "--- the one line of README.md, then the kit is copied there, then the restores"
  README_AT=$(cat "$F8_STATE/at") README_FROM=$NEW_IP python3 test/failure/readme.py "$PROGRESS" line \
    "here:date +%s >$F8_STATE/installed; scp -q $(printf '%q ' "${NEW[@]::${#NEW[@]}-1}") $KIT $USER@$NEW_IP:shop.recovery.json && echo copied" \
    readme:1 "here:date +%s >$F8_STATE/restored; test/failure/f8.sh after latest" "type:cp ~/shop.recovery.json ~/akuda/ && . ~/akuda-env.sh; cd ~/akuda; IP=$NEW_IP" step:6:2 "here:test/failure/f8.sh after at" -- "${NEW[@]}" || { echo "F8 FAILED"; exit 1; }
  echo "--- times"
  echo "      from the order for a server to ssh: $((ready - start)) s"
  echo "      the one-line install, from a clean server to a ready one: $(($(cat "$F8_STATE/installed") - ready)) s"
  echo "      akuda restore --latest, with the check of its rows: $(($(cat "$F8_STATE/restored") - $(cat "$F8_STATE/installed"))) s"
  echo "      all, from no server to a verified database: $(($(cat "$F8_STATE/restored") - start)) s"
  echo "--- what the test made is removed, on $new and in the bucket"
  ssh -n "${NEW[@]}" "$(declare -f mine onserver within remove_machines); . ~/akuda-env.sh; RUN=shop
    mine() { vx \$1 list --json | jq -r \".\$2[] | select((.name // \\\"\\\") | test(\\\"^shop(-|\\\$)\\\")) | .id\"; }
    remove_machines \$(mine machine machines); for x in \$(mine port ports); do vx port release \$x >/dev/null; done
    for x in \$(mine disk disks); do within 15 vx disk remove \$x; done; for x in \$(mine network networks); do within 5 vx network remove \$x; done
    for x in \$(mine 'secret store' stores); do within 5 vx secret store remove \$x; done; rm -f ~/akuda/shop.recovery.json ~/shop.recovery.json; onserver | wc -l" >"$TMP/left" || true
  check "left of the database on $new" 0 "$(tail -1 "$TMP/left")"
  DBS=("$DB") LINS=("$OLDLIN") OWNERS=($MACHINES $(cat "$F8_STATE/new-machines")); export -f operator
  belongings "${OWNERS[@]}" >"$TMP/objects"
  xargs -r -P 8 -I{} bash -c 'operator DELETE "/{}" >/dev/null || echo "left: {}"' <"$TMP/objects"
  echo "      removed $(wc -l <"$TMP/objects") objects"; check "left in the bucket" 0 "$(keys akuda/ | wc -l)"
  finish
}
"$@"
