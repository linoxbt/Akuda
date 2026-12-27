# Akuda

Akuda is self-hosted managed Postgres on [virtax](https://docs.virtax.dev): when a
server dies, one command brings the database back on another one, as of its last
archived second or a time you choose. In our recorded tests that took **20 to 33
seconds** for a small database and lost **1.5 to 7.6 seconds** of writes, with
**no holes** and **no write by a fork** in its parent's backups.

**10 of 10 failure tests pass** on real virtax servers and Cloudflare R2. In the hardest
one, the server is deleted with its disk. **4 minutes and 41 seconds** after asking for
a new one, the database was back and verified, and that includes installing everything.
The [scorecard](evidence/README.md) has every result with its full output.

> This is a first draft. "Not proven yet" marks everything that no recorded test shows.

## What we built, and what we use

**Built during the hackathon:** everything in this repo.

| Part | Job |
| --- | --- |
| `akuda` | The command line: create, status, backup, fork, restore, drill |
| `akuda-gateway` | The only program with the bucket's keys. Decides who may read and write which backups |
| `akuda-guest` | Runs beside each database: takes backups, and switches archiving off in a fork |
| `akuda-wal` | Moves Postgres's change log (WAL), and never mistakes an outage for the end of a backup |
| Tests | Ten failure tests, and a writer and verifier that count what was lost |

**Third-party:** virtax 0.1.23 runs the machines. Postgres 17.12 is the database.
[WAL-G](https://github.com/wal-g/wal-g) 3.0.10 packs, encrypts and unpacks the
backups. Cloudflare R2 stores them. The Go code uses the AWS SDK, pgx and gRPC.

## How it uses virtax

| virtax feature | What Akuda does with it |
| --- | --- |
| **Machines** | Each database has a machine of its own, with no internet access |
| **Disks** | A boot disk copied from one Postgres disk, and a separate data disk |
| **Points** | A fork starts from a point: the memory and disks of the running database |
| **Networks** | Each database, fork and restore gets a closed network of its own |
| **Host service** | The gateway. It asks virtax which machine is calling, on every request, so there is no password to steal |
| **Guest service** | `akuda-guest`, with hooks before a capture and after a fork wakes |

```mermaid
flowchart LR
  subgraph server [virtax server]
    db[Postgres machine] -->|backups and WAL| gw[Gateway]
    fork[Fork] -.->|write refused, 403| gw
    gw <-->|who is calling?| vx[virtax]
  end
  gw -->|encrypted, one owner per archive| r2[(Cloudflare R2)]
  r2 -->|akuda restore| new[Postgres machine on another server]
```

## Quick start

This list works on a clean server: [test F8](evidence/phase-5/f8-part-2.txt) pasted
these exact commands into a terminal on new servers made from the stock Ubuntu image.
Steps 1 to 4 took 3.5 minutes there.

You need a server with Ubuntu 26.04, `/dev/kvm`, 4 CPUs, 16 GB of memory and a 100 GB
disk, a user with passwordless `sudo`, and an R2 bucket with a key limited to it. On
Google Cloud, use an `n2-standard-4` with nested virtualization. No firewall port has
to be open. Run everything on the server, in one shell.

**1. Tools and this repo**

```bash
sudo apt-get update && sudo apt-get install -y git make jq curl
mkdir -p ~/.local && curl -fsSL https://go.dev/dl/go1.27.5.linux-amd64.tar.gz | tar xz -C ~/.local
export PATH=$HOME/.local/bin:$HOME/.local/go/bin:$PATH
git clone https://github.com/linoxbt/Akuda.git ~/akuda && cd ~/akuda && make build
```

**2. virtax**

```bash
# All of our Google Cloud servers have this setting. We have not tested without it.
echo 'net.ipv4.conf.all.rp_filter = 2' | sudo tee /etc/sysctl.d/61-rp-filter.conf && sudo sysctl -q --system

# The installer works over SSH, also from the server to itself.
ssh-keygen -q -t ed25519 -N '' -f ~/.ssh/virtax_self && cat ~/.ssh/virtax_self.pub >>~/.ssh/authorized_keys
IP=$(ip route get 1.1.1.1 | grep -oP 'src \K\S+') CARD=$(ip route get 1.1.1.1 | grep -oP 'dev \K\S+')
printf 'Host akuda-self\n  HostName %s\n  IdentityFile ~/.ssh/virtax_self\n  StrictHostKeyChecking accept-new\n' $IP >>~/.ssh/config

mkdir -p ~/virtax && chmod 700 ~/virtax && cd ~/virtax
curl -fsSL https://storage.googleapis.com/virtax-releases/install-virtax-install.sh | VIRTAX_VERSION=0.1.23 sh
curl -fsSL https://storage.googleapis.com/virtax-releases/install-vx.sh | VIRTAX_VERSION=0.1.23 sh
sed "s/SERVER_IP/$IP/; s/SERVER_CARD/$CARD/; s/SSH_TARGET/$USER@akuda-self/" ~/akuda/deploy/one-server.toml >cluster.toml
./virtax-install up cluster.toml
```

Keep `~/virtax/.virtax-state` private and safe. Every later change needs it.

**3. The bucket's keys, and the settings for `akuda`**

```bash
read -rp 'R2 endpoint, https://ACCOUNT_ID.r2.cloudflarestorage.com: ' R2_ENDPOINT; read -rp 'Bucket: ' R2_BUCKET
read -rsp 'Access key ID: ' R2_KEY_ID; echo; read -rsp 'Secret access key: ' R2_SECRET; echo
(umask 077; mkdir -p ~/.config/akuda
 printf 'R2_%s=%q\n' ENDPOINT "$R2_ENDPOINT" BUCKET "$R2_BUCKET" KEY_ID "$R2_KEY_ID" SECRET "$R2_SECRET" >~/.config/akuda/r2.env)

cat >~/akuda-env.sh <<END
export PATH=\$HOME/.local/bin:\$HOME/.local/go/bin:\$PATH
export VIRTAX_API=$IP VIRTAX_API_KEY=\$(cat ~/virtax/.virtax-state/api-key)
set -a; . ~/.config/akuda/r2.env; set +a
export AKUDA_GATEWAY=http://10.64.255.200:9000 AKUDA_PG_DISK=\$(cat ~/virtax/disk 2>/dev/null)
END
. ~/akuda-env.sh
```

**4. The gateway, the guest service and the Postgres disk**

```bash
STORE=$(vx secret store create --name akuda-r2 --json | jq -r .id)
printf %s "$R2_KEY_ID" | vx secret set $STORE/r2-key-id; printf %s "$R2_SECRET" | vx secret set $STORE/r2-secret
sudo install -D -m 755 ~/akuda/bin/akuda-gateway /opt/akuda/akuda-gateway
sed "s/sto_\.\.\./$STORE/g; s/\"BUCKET\"/\"$R2_BUCKET\"/; s|https://ACCOUNT_ID.r2.cloudflarestorage.com|$R2_ENDPOINT|" \
  ~/akuda/deploy/cluster.toml.example >>cluster.toml
./virtax-install up cluster.toml
cd ~/akuda && deploy/postgres-disk.sh >~/virtax/disk && . ~/akuda-env.sh
```

**5. A database**

```bash
bin/akuda create shop --disk 5G --from $IP/32 --kit shop.recovery.json
bin/akuda status shop
bin/akuda fork shop --name shop-test --from $IP/32
bin/akuda drill shop --kit shop.recovery.json
```

`--from` says who may connect to the database's port. Without it, every address may.

**Copy `shop.recovery.json` off the server.** It holds the encryption key, and without
it the backups cannot be read.

**6. When the server is gone**, do steps 1 to 4 on another one, copy the kit there, and:

```bash
bin/akuda restore shop --latest --from $IP/32 --kit shop.recovery.json
bin/akuda restore shop --at "2026-12-30T14:32:07+01:00" --from $IP/32 --kit shop.recovery.json   # or a chosen time
```

## How fork safety works

A fork is a copy of a running machine, memory included. It wakes up believing that it
is the original, with the original's settings and encryption key, and could write into
the original's backup history. One wrong file there can ruin a restore.

1. **Every archive has one owner.** Two records in the bucket must agree that a machine
   owns an archive before the gateway lets it write. Machines cannot change them.
2. **virtax says who is calling.** A fork has a machine ID of its own, even for a
   program that was already running when it was copied. The gateway asks virtax on every
   request and trusts nothing that the machine says about itself.
3. **The fork is refused.** It gets 403, also with its parent's identity file and key.
   Nobody can overwrite or delete a backup through the gateway, not even its owner.
4. **Then it is tidied up.** The guest service switches archiving off in the fork, so
   that its disk does not fill. Safety does not depend on this: F3 passes without it.

The same rule covers an old server that comes back after its database was restored
elsewhere. It goes on writing to its old archive and is refused at the new one (F10).

## Results

All on Google Cloud `n2-standard-4` servers with Ubuntu 26.04, virtax 0.1.23, Postgres
17.12 and Cloudflare R2, on 2026-12-27. The databases were small: a few thousand rows.
Each result links to its recorded output.

| Measured | Result | Proof |
| --- | --- | --- |
| Writes lost with `--latest`, database destroyed under load | 7.56 s, 7.30 s, 7.25 s, 2.97 s and 1.45 s, 0 holes | [1](evidence/phase-2/phase2.txt), [2](evidence/phase-3/phase2-again.txt), [3](evidence/phase-4/phase2-again.txt), [4](evidence/phase-4/f10.txt), [5](evidence/phase-5/f8-part-2.txt) |
| Rows lost with `--at`, up to the chosen time | 0 in 4 of 4 runs | 1, 2, 3 and 5 above |
| Time to restore, `--latest` | 23.7 s, 24.8 s, 26.3 s, 28.1 s and 32.6 s | the same five |
| Time to restore, `--at` | 20.0 s, 21.0 s, 22.4 s and 24.9 s | 1, 2, 3 and 5 above |
| From no server to a verified database, with virtax and Akuda installed on the way | 281 s | [F8](evidence/phase-5/f8-part-2.txt) |
| A fork's writes that reached its parent's archive | 0 | [F2](evidence/phase-4/f2.txt), [F3](evidence/phase-4/f3.txt) |
| Restore of 1 GB and 5 GB, `pgbench`, fork time, storage per hour | **Not proven yet** | |

`make verify` builds every program and runs `make test`: vet and the unit tests with
the race detector. It needs no virtax and no bucket, only Go and a C compiler
(`sudo apt-get install -y gcc libc6-dev`).

To reproduce a result, run its command in the repo after `. ~/akuda-env.sh`. The tests
make their own databases and remove them. They use your real bucket and need `sudo`.
F6 and F7 stop the gateway for every database, so run those alone.

| Test | What we break | Result | Command |
| --- | --- | --- | --- |
| Restore | The database is destroyed, then restored both ways | [Pass](evidence/phase-4/phase2-again.txt) | `make virtax-phase2` |
| F1 | The uploader is killed half way | [Pass](evidence/phase-4/f1-again.txt) | `test/failure/f1.sh` |
| F2 | A database is forked under load | [Pass](evidence/phase-4/f2.txt) | `test/failure/f2.sh` |
| F3 | The same, without the guest service | [Pass](evidence/phase-4/f3.txt) | `test/failure/f3.sh` |
| F4 | A WAL segment is missing from the bucket | [Pass](evidence/phase-4/f4-again.txt): the restore stops and names it | `test/failure/f4.sh` |
| F5 | A WAL segment is corrupted | [Pass](evidence/phase-4/f5-again.txt): the restore fails, and no port leads to it | `test/failure/f5.sh` |
| F6 | The gateway is away for 5 minutes | [Pass](evidence/phase-4/f6.txt): 15,845 of 15,845 rows restored | `test/failure/f6.sh` |
| F7 | The gateway stops during a restore | [Pass](evidence/phase-4/f7.txt): nothing is promoted early | `test/failure/f7.sh` |
| F8 | The server is deleted, and a clean one takes over | Pass: [the loss](evidence/phase-5/f8-part-1.txt), [the recovery](evidence/phase-5/f8-part-2.txt) | `test/failure/f8.sh`, `lose` and then `recover` |
| F9 | A time outside the window is asked for | [Pass](evidence/phase-4/f9-again.txt): refused, with the window | `test/failure/f9.sh` |
| F10 | A server loses its power, and comes back after the restore | [Pass](evidence/phase-4/f10.txt): it writes only to its old archive | `F10_SERVER=HOST test/failure/f10.sh` |
| Drill | A test restore that removes itself | [Pass](evidence/phase-4/drill.txt) | `make virtax-drill` |

F8 deletes a Google Cloud server and makes a new one. F10 needs a second server and
somebody to start it again. The first lines of both scripts say what they expect. Failed runs are kept too, with [what fixed them](evidence/README.md#runs-that-failed).

## Limits

- **The last seconds are lost.** Writes that were not archived when the server died are
  gone: 1.5 to 7.6 seconds in our runs. WAL is sent at least every 10 seconds.
- **It is recovery, not high availability.** The database is down until the restore ends.
- **A restored database is unprotected until its first new backup is done.** `akuda
  restore` waits for that backup before it opens the port.
- **A fork can read everything that its parent held at that moment**, including the
  encryption key and data in memory.
- **Programs in a fork share the original's random state in memory.** Restart anything
  that makes keys or tokens.
- **A fork makes its parent wait.** Under heavy load, with two tests at once, one commit
  waited 5.9 s in [F2](evidence/phase-4/f2.txt) and 15.1 s in [F3](evidence/phase-4/f3.txt).
- **An old server that comes back runs its old database.** Its backups are kept apart,
  but a client that still connects there writes to the old copy. `akuda status` on that
  server also reports LAGGING for the restored database, because it sees only its own machines.
- **Connections have no TLS**, so do not send real data over a public network.
- **The public port is not proven yet** from another computer.
- **Larger databases are not proven yet.** Neither is a disk that runs full.
- **Not built yet:** removing a fork with one command, deleting old backups, resuming a
  restore that was killed, and public container images.

## Licence

[MIT](LICENSE), copyright (c) 2026 linoxbt.
