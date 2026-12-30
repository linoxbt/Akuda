#!/usr/bin/env bash
# Sets up a clean server for Akuda: the tools, virtax, the gateway, the guest service
# and the Postgres disk. It asks for the bucket and its key, and nothing else.
#
#   curl -fsSL https://raw.githubusercontent.com/linoxbt/Akuda/main/install.sh | bash
#
# Run it as a normal user with passwordless sudo. If it stops, mend the cause and run it
# again: it goes on where it stopped. docs/INSTALL.md has the same steps by hand.
#
# R2_ENDPOINT, R2_BUCKET, R2_KEY_ID and R2_SECRET answer the questions beforehand.
# AKUDA_BRANCH installs another branch than main.
set -Eeuo pipefail

say() { printf '\n\033[1m%s\033[0m\n' "$*"; }
stop() { trap - ERR; printf '\nakuda install: %s\n' "$*" >&2; exit 1; }
trap 'stop "it stopped at the error above. Mend the cause and run the same line again: it goes on from there"' ERR

# ask NAME QUESTION [-s]: the answer comes from the terminal, because the script itself
# may come on standard input.
ask() {
  [[ -z "${!1:-}" ]] || return 0
  { : </dev/tty; } 2>/dev/null || stop "there is no terminal to ask for $1. Set it in the environment"
  # shellcheck disable=SC2229,SC2086
  read -r ${3:-} -p "$2: " "$1" </dev/tty
  [[ -z "${3:-}" ]] || echo >/dev/tty
  [[ -n "${!1}" ]] || stop "$1 is empty"
}

# check_server says everything that is missing at once, before anything is changed.
check_server() {
  local bad=() free
  [[ $(id -u) != 0 ]] || bad+=("run it as a normal user with passwordless sudo, not as root")
  [[ $(uname -m) == x86_64 ]] || bad+=("it needs an x86-64 server, and this is $(uname -m)")
  grep -qs '^ID=ubuntu' /etc/os-release && grep -qs '^VERSION_ID="26.04"' /etc/os-release || bad+=("it needs Ubuntu 26.04, the only system that Akuda is tested on")
  [[ -e /dev/kvm ]] || bad+=("there is no /dev/kvm. On a cloud server, turn on nested virtualization")
  sudo -n true 2>/dev/null || bad+=("sudo asks for a password. The virtax installer needs it without one")
  (($(nproc) >= 4)) || bad+=("it needs 4 CPUs, and this server has $(nproc)")
  (($(awk '/^MemTotal/ {print int($2 / 1000000)}' /proc/meminfo) >= 15)) || bad+=("it needs 16 GB of memory")
  if [[ ! -e /var/lib/virtax/pool.img ]]; then
    free=$(df --output=avail -BG / | tail -1 | tr -dc 0-9)
    ((free >= 80)) || bad+=("it needs 80 GB of free disk for the databases, and this server has $free GB. A 100 GB disk is enough")
  fi
  if ((${#bad[@]})); then
    printf '\nThis server cannot run Akuda yet:\n' >&2
    printf '  - %s\n' "${bad[@]}" >&2
    exit 1
  fi
}

# check_bucket reads the bucket's list once, so that a wrong key is found now.
check_bucket() {
  local code
  code=$(printf 'user = "%s:%s"\n' "$R2_KEY_ID" "$R2_SECRET" |
    curl -sS -m 30 -o /dev/null -w '%{http_code}' --aws-sigv4 aws:amz:auto:s3 -K - "$R2_ENDPOINT/$R2_BUCKET?list-type=2&max-keys=1") || code=none
  case $code in
    200) ;;
    401 | 403) stop "the bucket refuses this key (HTTP $code). Check the key, and that it may read and write $R2_BUCKET" ;;
    404) stop "there is no bucket $R2_BUCKET at $R2_ENDPOINT" ;;
    *) stop "the bucket does not answer (HTTP $code). Check the endpoint: $R2_ENDPOINT" ;;
  esac
}

settings() {
  local file=$HOME/.config/akuda/r2.env
  if [[ -s $file ]]; then
    set -a; . "$file"; set +a
    echo "The bucket's settings are in $file already."
  else
    echo "The bucket for the backups, and a key that is limited to it:"
    ask R2_ENDPOINT 'R2 endpoint, https://ACCOUNT_ID.r2.cloudflarestorage.com'
    ask R2_BUCKET 'Bucket'
    ask R2_KEY_ID 'Access key ID' -s
    ask R2_SECRET 'Secret access key' -s
    R2_ENDPOINT=${R2_ENDPOINT%/}
    [[ $R2_ENDPOINT == https://?* && $R2_ENDPOINT != https://*/* ]] || stop "the endpoint is like https://ACCOUNT_ID.r2.cloudflarestorage.com, without the bucket's name"
    [[ $R2_BUCKET =~ ^[a-z0-9][a-z0-9-]+$ ]] || stop "that is no bucket's name: $R2_BUCKET"
    [[ $R2_KEY_ID$R2_SECRET =~ ^[A-Za-z0-9/+=]+$ ]] || stop "the key has a character that no key has. Paste it again"
  fi
  check_bucket
  if [[ ! -s $file ]]; then
    (umask 077; mkdir -p "${file%/*}"
      printf 'R2_%s=%q\n' ENDPOINT "$R2_ENDPOINT" BUCKET "$R2_BUCKET" KEY_ID "$R2_KEY_ID" SECRET "$R2_SECRET" >"$file.new"
      mv "$file.new" "$file")
  fi
}

tools() {
  sudo apt-get update -qq
  sudo DEBIAN_FRONTEND=noninteractive apt-get install -y -qq git make jq curl >/dev/null
  mkdir -p ~/.local/bin
  if [[ ! -x ~/.local/go/bin/go ]]; then
    rm -rf ~/.local/go.new && mkdir -p ~/.local/go.new
    curl -fsSL https://go.dev/dl/go1.27.5.linux-amd64.tar.gz | tar xz -C ~/.local/go.new
    rm -rf ~/.local/go && mv ~/.local/go.new/go ~/.local/go && rmdir ~/.local/go.new
  fi
  [[ -d ~/akuda/.git ]] || git clone -q -b "${AKUDA_BRANCH:-main}" https://github.com/linoxbt/Akuda.git ~/akuda
  make -C ~/akuda build
}

virtax() {
  local version
  version=$(sed -n 's/^version = "\(.*\)"/\1/p' ~/akuda/deploy/one-server.toml)
  # All of our Google Cloud servers have this setting. We have not tested without it.
  echo 'net.ipv4.conf.all.rp_filter = 2' | sudo tee /etc/sysctl.d/61-rp-filter.conf >/dev/null
  sudo sysctl -q --system
  # The virtax installer works over SSH, also from the server to itself.
  mkdir -p ~/.ssh && chmod 700 ~/.ssh
  [[ -e ~/.ssh/virtax_self ]] || ssh-keygen -q -t ed25519 -N '' -f ~/.ssh/virtax_self
  grep -qsFf ~/.ssh/virtax_self.pub ~/.ssh/authorized_keys || cat ~/.ssh/virtax_self.pub >>~/.ssh/authorized_keys
  grep -qs '^Host akuda-self$' ~/.ssh/config ||
    printf 'Host akuda-self\n  HostName %s\n  IdentityFile ~/.ssh/virtax_self\n  StrictHostKeyChecking accept-new\n' "$IP" >>~/.ssh/config
  chmod 600 ~/.ssh/authorized_keys ~/.ssh/config

  mkdir -p ~/virtax && chmod 700 ~/virtax && cd ~/virtax
  curl -fsSL https://storage.googleapis.com/virtax-releases/install-virtax-install.sh | VIRTAX_VERSION=$version sh
  curl -fsSL https://storage.googleapis.com/virtax-releases/install-vx.sh | VIRTAX_VERSION=$version sh
  [[ -s cluster.toml ]] ||
    sed "s/SERVER_IP/$IP/; s/SERVER_CARD/$CARD/; s/SSH_TARGET/$USER@akuda-self/" ~/akuda/deploy/one-server.toml >cluster.toml
  ./virtax-install up cluster.toml </dev/null
}

environment() {
  cat >~/akuda-env.sh <<END
export PATH=\$HOME/.local/bin:\$HOME/.local/go/bin:\$PATH
export VIRTAX_API=$IP VIRTAX_API_KEY=\$(cat ~/virtax/.virtax-state/api-key)
set -a; . ~/.config/akuda/r2.env; set +a
export AKUDA_GATEWAY=http://10.64.255.200:9000 AKUDA_PG_DISK=\$(cat ~/virtax/disk 2>/dev/null || :)
END
  . ~/akuda-env.sh
  # The command for every shell, with these settings. The file itself holds no secret.
  printf '#!/usr/bin/env bash\n. %q && exec %q "$@"\n' "$HOME/akuda-env.sh" "$HOME/akuda/bin/akuda" | sudo tee /usr/local/bin/akuda >/dev/null
  sudo chmod 755 /usr/local/bin/akuda
}

services() {
  local store
  cd ~/virtax
  if ! grep -q '^name = "akuda-gateway"' cluster.toml; then
    [[ -s store ]] || { vx secret store create --name akuda-r2 --json | jq -er .id >store.new && mv store.new store; }
    store=$(<store)
    printf %s "$R2_KEY_ID" | vx secret set "$store/r2-key-id"
    printf %s "$R2_SECRET" | vx secret set "$store/r2-secret"
    sudo install -D -m 755 ~/akuda/bin/akuda-gateway /opt/akuda/akuda-gateway
    cp cluster.toml cluster.toml.new
    sed "s/sto_\.\.\./$store/g; s/\"BUCKET\"/\"$R2_BUCKET\"/; s|https://ACCOUNT_ID.r2.cloudflarestorage.com|$R2_ENDPOINT|" \
      ~/akuda/deploy/cluster.toml.example >>cluster.toml.new
    mv cluster.toml.new cluster.toml
  fi
  ./virtax-install up cluster.toml </dev/null
  # `up` drains the server before it changes it. One that was cut off leaves it drained,
  # and the next one finds nothing to change and leaves it so.
  if vx node list --json | jq -e '.members[] | select(.name == "worker-0") | .membership != "serving"' >/dev/null; then
    vx node undrain worker-0
  fi
}

# remove_all KIND LIST NAME: everything of this kind with this name.
remove_all() {
  local id
  vx "$1" list --json | jq -r --arg n "$3" ".$2[] | select(.name == \$n) | .id" | while read -r id; do
    [[ $1 != machine ]] || vx machine stop "$id" --force --wait >/dev/null 2>&1 </dev/null || :
    for _ in 1 2 3 4 5 6 7 8 9; do vx "$1" remove "$id" >/dev/null 2>&1 </dev/null && break; sleep 1; done
  done
}

postgres_disk() {
  [[ ! -s ~/virtax/disk ]] || return 0
  # What a run that was cut off here has left.
  remove_all machine machines akuda-image
  remove_all network networks akuda-image
  remove_all disk disks akuda-postgres
  (cd ~/akuda && deploy/postgres-disk.sh </dev/null) >~/virtax/disk.new
  mv ~/virtax/disk.new ~/virtax/disk
}

main() {
  # A virtax that somebody set up for something else is not ours to change.
  if [[ ! -e ~/virtax/.akuda ]] && { [[ -e ~/virtax/cluster.toml ]] || [[ -d /etc/virtax ]]; }; then
    stop "virtax is on this server already, and this did not install it. docs/INSTALL.md says how to add Akuda by hand"
  fi
  if [[ -e ~/virtax/.akuda-done ]]; then
    echo "Akuda is set up here already. Try: akuda create shop --from ADDRESS/32"
    return
  fi
  check_server
  IP=$(ip route get 1.1.1.1 | grep -oP 'src \K\S+') CARD=$(ip route get 1.1.1.1 | grep -oP 'dev \K\S+')
  export PATH=$HOME/.local/bin:$HOME/.local/go/bin:$PATH
  settings
  mkdir -p -m 700 ~/virtax && touch ~/virtax/.akuda
  say "1 of 4: tools, and Akuda itself"; tools
  say "2 of 4: virtax"; virtax; environment
  say "3 of 4: the gateway, which alone has the bucket's key"; services
  say "4 of 4: the Postgres disk"; postgres_disk; environment
  touch ~/virtax/.akuda-done
  say "Akuda is ready."
  cat <<END
Make a database. --from says which computers may connect to it, at $IP. It has to be
another computer: a port never answers the server that it is on.

  akuda create shop --from ADDRESS/32

Keep ~/virtax/.virtax-state private and safe: every later change of virtax needs it.
END
}

# In a function, so that a download that breaks off runs nothing.
main
