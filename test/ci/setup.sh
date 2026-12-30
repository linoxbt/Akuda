#!/usr/bin/env bash
# Sets up a throw-away computer with KVM, such as a runner of GitHub Actions, for the
# failure tests: virtax, Akuda, and an S3 server on this computer in place of R2. It needs
# no secret. It uses the functions of install.sh, without its check of the server, because
# a runner has another Ubuntu and a smaller disk than Akuda asks for.
set -Eeuo pipefail
cd "$(dirname "$0")/../.."
[[ ${CI:-} == true ]] || { echo "this changes the whole computer, so it only runs with CI=true"; exit 1; }
echo 'KERNEL=="kvm", GROUP="kvm", MODE="0666", OPTIONS+="static_node=kvm"' | sudo tee /etc/udev/rules.d/99-kvm.rules >/dev/null
sudo udevadm control --reload-rules && sudo udevadm trigger --name-match=kvm
sudo apt-get update -qq && sudo apt-get install -y -qq openssh-server >/dev/null && sudo systemctl start ssh
[[ -d ~/akuda ]] || git clone -q . ~/akuda
sed -i "s/^size = .*/size = \"${POOL:-24GiB}\"/" ~/akuda/deploy/one-server.toml

sed '$d' install.sh >/tmp/install-functions.sh; . /tmp/install-functions.sh
IP=$(ip route get 1.1.1.1 | grep -oP 'src \K\S+') CARD=$(ip route get 1.1.1.1 | grep -oP 'dev \K\S+')
export PATH=$HOME/.local/bin:$HOME/.local/go/bin:$PATH
say "0 of 4: an S3 server on this computer, in place of R2"
R2_ENDPOINT=http://$IP:7070 R2_BUCKET=akuda-ci R2_KEY_ID=ci$RANDOM$RANDOM R2_SECRET=$(head -c 24 /dev/urandom | base64 | tr -dc A-Za-z0-9)
export R2_ENDPOINT R2_BUCKET R2_KEY_ID R2_SECRET
mkdir -p /tmp/s3
ROOT_ACCESS_KEY=$R2_KEY_ID ROOT_SECRET_KEY=$R2_SECRET docker run -d --name akuda-s3 --network host -e ROOT_ACCESS_KEY -e ROOT_SECRET_KEY -v /tmp/s3:/data versity/versitygw:latest --port :7070 --region auto posix /data >/dev/null
for _ in $(seq 30); do
  printf 'user = "%s:%s"\n' "$R2_KEY_ID" "$R2_SECRET" | curl -sS --fail -X PUT --aws-sigv4 aws:amz:auto:s3 -K - --data-binary "<CreateBucketConfiguration><LocationConstraint>auto</LocationConstraint></CreateBucketConfiguration>" "$R2_ENDPOINT/$R2_BUCKET" 2>/dev/null && break; sleep 1; done
(umask 077; mkdir -p ~/.config/akuda; printf 'R2_%s=%q\n' ENDPOINT "$R2_ENDPOINT" BUCKET "$R2_BUCKET" KEY_ID "$R2_KEY_ID" SECRET "$R2_SECRET" >~/.config/akuda/r2.env)
settings
mkdir -p -m 700 ~/virtax
say "1 of 4: tools, and Akuda itself"; tools
say "2 of 4: virtax"; virtax; environment
say "3 of 4: the gateway, which alone has the bucket's key"; services
say "4 of 4: the Postgres disk"; postgres_disk; environment
say "ready: virtax $(vx version | cut -d, -f1), Akuda $(git -C ~/akuda rev-parse --short HEAD), $(. /etc/os-release; echo "$PRETTY_NAME"), kernel $(uname -r), $(nproc) CPUs, $(free -g | awk '/Mem/ {print $2}') GiB"
