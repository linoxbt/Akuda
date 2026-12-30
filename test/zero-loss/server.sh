#!/usr/bin/env bash
# Makes a server in Google Cloud from the stock image, and sets it up with the one line of
# README.md and the one package that the second server of the zero-loss mode needs.
#
# usage: server.sh NAME [DISK-TYPE] [DISK-SIZE]      AKUDA_BRANCH is the branch to install
#
# NAME is also a name for ssh, and its address in ~/.ssh/config is replaced.
set -euo pipefail
cd "$(dirname "$0")/../.."
N=$1 TYPE=${2:-pd-balanced} SIZE=${3:-100GB} ZONE=europe-west1-b
[[ $N == akuda-[23] ]] || { echo "only akuda-2 and akuda-3 are test servers"; exit 1; }
T=$(mktemp -d); chmod 700 "$T"; trap 'rm -rf "$T"' EXIT
start=$SECONDS
echo "$USER:$(cat ~/.ssh/id_ed25519.pub)" >"$T/keys"
gcloud compute instances create "$N" --zone $ZONE --machine-type n2-standard-4 --image ubuntu-2604-resolute-amd64-v20261222 --image-project ubuntu-os-cloud \
  --boot-disk-size "$SIZE" --boot-disk-type "$TYPE" --network default --enable-nested-virtualization --no-service-account --no-scopes \
  --metadata-from-file=ssh-keys="$T/keys" --quiet >"$T/gcloud" 2>&1 || { sed 's|projects/[^/]*|projects/[removed]|g' "$T/gcloud"; exit 1; }
IP=$(gcloud compute instances describe "$N" --zone $ZONE --format='value(networkInterfaces[0].networkIP)')
sed -i "/^Host $N\$/,/^\$/s/HostName .*/HostName $IP/" ~/.ssh/config
ssh-keygen -R "$IP" >/dev/null 2>&1 || true
for _ in $(seq 60); do ssh -n -o BatchMode=yes -o ConnectTimeout=4 -o StrictHostKeyChecking=accept-new "$N" true 2>/dev/null && break; sleep 2; done
echo "      $N answers over ssh after $((SECONDS - start)) s: $(ssh -n "$N" '. /etc/os-release; echo "$PRETTY_NAME, up since $(uptime -s) UTC, home: $(ls -A ~ | xargs)"')"
README_BRANCH=${AKUDA_BRANCH:-main} python3 test/failure/readme.py "$T/install" line -- "$N" >"$T/shown" 2>&1 || { tail -25 "$T/shown"; exit 1; }
ssh -n "$N" 'sudo apt-get install -y -qq postgresql-client-18 >/dev/null 2>&1'
echo "      $N is ready after $((SECONDS - start)) s: $(ssh -n "$N" '. ~/akuda-env.sh; echo "virtax $(vx version | cut -d, -f1), Akuda $(git -C ~/akuda rev-parse --short HEAD)"')"
