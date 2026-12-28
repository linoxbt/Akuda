#!/usr/bin/env bash
# Makes the boot disk "akuda-postgres" without a registry: the steps of
# images/postgres/Dockerfile, done in a machine that starts from the stock image.
# Prints the disk's ID. Machines boot from copies of it. Needs `make build`.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."
FROM=docker.io/library/$(sed -n 's/^FROM //p' images/postgres/Dockerfile)
URL=$(grep -o 'https://[^ ]*' images/postgres/Dockerfile)
SUM=$(grep -o 'sha256:[0-9a-f]*' images/postgres/Dockerfile | cut -d: -f2)
id() { jq -r .id; }
tmp=$(mktemp -d); trap 'rm -rf "$tmp"' EXIT
curl -fsSL "$URL" -o "$tmp/w.tgz" && echo "$SUM  $tmp/w.tgz" | sha256sum -c >&2
tar xzf "$tmp/w.tgz" -C "$tmp"

net=$(vx network create --name akuda-image --json | id)
disk=$(vx disk from-image "$FROM" --name akuda-postgres --json | id)
vx disk wait "$disk" >&2
m=$(vx machine create "$disk" --name akuda-image --net eth0="$net" --egress eth0=none --wait --json --command sleep -- 600 | id)
put() { vx machine fs write "$m" "$2" <"$1" >&2; vx machine exec "$m" -- chmod "$3" "$2"; }
put "$tmp/wal-g-pg-24.04-amd64" /usr/local/bin/wal-g 755
put bin/akuda-wal /usr/local/bin/akuda-wal 755
put bin/akuda-guest /usr/local/bin/akuda-guest 755
put images/postgres/entrypoint.sh /usr/local/bin/akuda-entrypoint 755
put images/postgres/verify.sh /usr/local/bin/akuda-verify 755
vx machine exec "$m" -- mkdir -p /etc/akuda
put images/postgres/akuda.conf /etc/akuda/postgresql.conf 644
put images/postgres/pg_hba.conf /etc/akuda/pg_hba.conf 644
put images/postgres/client.sql /docker-entrypoint-initdb.d/client.sql 644
vx machine exec "$m" -- bash -ec "echo \"include '/etc/akuda/postgresql.conf'\" >>/usr/share/postgresql/postgresql.conf.sample
  install -d -o postgres -g postgres /run/akuda; wal-g --version; sync" >&2
vx machine stop "$m" --wait >&2
for _ in 1 2 3 4 5 6 7 8; do vx machine remove "$m" >/dev/null 2>&1 && break; sleep 1; done
vx network remove "$net" >/dev/null
echo "$disk"
