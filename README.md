# Akuda

**Lose the server. Keep the database.**

Your Postgres server dies. One command brings the database back, normally with only seconds lost, or at any second you choose. A copy of it can never damage its backups.

Akuda is self-hosted managed Postgres on [virtax](https://docs.virtax.dev). It sends every change to your own Cloudflare R2 bucket, encrypted, normally within about 10 seconds. When the server dies, **one command** brings the database back on another one: as it was at the last archived second, or at any time you choose. You can also fork a running database, memory and all, and the fork **cannot touch the original's backups**.

**What that looks like:** on 27 December 2026 we had Google Cloud delete a server, disk and all, while a client was writing to its database. Then we asked for a new, empty server and followed this README on it, word for word. **4 minutes and 41 seconds** later the database was back and checked: 9,889 of 10,067 confirmed rows, the last **1.45 seconds** lost, and **no holes** ([the loss](evidence/phase-5/f8-part-1.txt#L77), [the recovery](evidence/phase-5/f8-part-2.txt#L410)).

**Watch it happen:** [the demo video, 2:35](https://youtu.be/9uapHNQnhT4), recorded before TLS was added · **Website and full guide:** [akuda-postgres.netlify.app](https://akuda-postgres.netlify.app) · **Every result:** [scorecard](evidence/README.md) · **How fast it is:** [RESULTS.md](RESULTS.md) · **Check it yourself:** [no keys needed](#check-it-yourself-no-server-no-keys) · **Install it:** [quick start](#quick-start) · **What it cannot do:** [limits](#limits-and-safety) · **How it is designed:** [docs/SPEC.md](docs/SPEC.md)

## What it has done so far

| | |
| --- | --- |
| Failure tests passed, on real virtax servers and a real R2 bucket | **10 of 10** |
| Writes lost when a database is destroyed while small rows are written | **0.6 to 7.6 s**, in 14 recorded runs. [More during a bulk load](RESULTS.md#the-slow-results) |
| Rows lost when restoring to a chosen time | **0**, in 6 of 6 runs |
| Holes in restored data | **0**, in every restore we checked |
| Time to restore, with the first new backup | **20 to 37 s** for a few thousand rows, **55 s** for 1 GB, **2 min 30 s** for 5 GB |
| Cost of archiving under `pgbench` | about **6%** of the throughput |
| Time to fork a running database | **10 to 22 s**, by load |
| From no server at all to a verified database | **281 s**, installation included |
| Writes by a fork that reached its parent's backups | **0** |

The failure tests used small databases, a few thousand rows. **[RESULTS.md](RESULTS.md)** has all benchmarks, slow results included, and [Record so far](#record-so-far) the counts.

![The recorded output of F8: the server is deleted, and the database is back on a new one with 1.45 s lost and 0 holes](docs/recovery.svg)

## Four clicks to check it

1. [The server is deleted](evidence/phase-5/f8-part-1.txt#L77) under a writing client, with its disk. The bucket and the recovery kit are all that is left.
2. [A new server from the stock image](evidence/phase-5/f8-part-2.txt#L30): nothing installed. The lines after it are this README's own commands and what they printed.
3. [The verifier's answer](evidence/phase-5/f8-part-2.txt#L326): every restored row compared with the client's own log.
4. [A fork tries to write to its parent's backups](evidence/phase-4/f2.txt#L47), with the parent's identity and key, and gets `403 Forbidden`.

## Proof: a deleted server, and its database on a new one

Every step is a line in a recorded output that you can open. All times are UTC, on 27 December 2026.

| Step | When | Proof |
| --- | --- | --- |
| `shop` is created with steps 1 to 5 of the quick start, and its first backup is in the bucket | 20:53:37 | [create, status, fork, drill](evidence/phase-5/f8-part-1.txt) |
| A client on another server writes to it all the time, and Google Cloud is told to delete the server and its disk | 20:54:42 | [the order](evidence/phase-5/f8-part-1.txt#L77) |
| The last write is confirmed. 10,067 rows are confirmed by now, and then nothing answers | 20:55:15 | [the last row](evidence/phase-5/f8-part-1.txt#L85) |
| A new server is made from the stock Ubuntu image. It answers after 40 s | 20:56 | [what is on it](evidence/phase-5/f8-part-2.txt#L30) |
| Steps 1 to 4 of the quick start are pasted into its terminal. It is ready after 207 s | 21:00 | [all of the output](evidence/phase-5/f8-part-2.txt#L41) |
| `akuda restore shop --latest`: 1.45 s lost, 0 holes, and the database is protected again | 21:00:57 | [restore and check](evidence/phase-5/f8-part-2.txt#L326) |
| `akuda restore shop --at` a second in the middle of the writing: 0 rows lost, and none from after it | 21:01:24 | [verdict](evidence/phase-5/f8-part-2.txt#L386) |

The client keeps its own log of every row that the database confirmed. The verifier compares that log with the restored database, so Akuda is not marking its own work.

We did it again on 28 December ([the loss](evidence/phase-6/f8-part-1.txt), [the recovery](evidence/phase-6/f8-part-2.txt)): 2.79 s lost, 0 holes, and 249 s from no server to a verified database. On 29 December ([the loss](evidence/phase-7/f8-part-1.txt), [the recovery](evidence/phase-7/f8-part-2.txt)): 2.86 s lost, 0 holes, and 288 s. And on 30 December with the present build ([the loss](evidence/phase-9/f8-part-1.txt), [the recovery](evidence/phase-9/f8-part-2.txt)): 0.60 s lost, 0 holes, and 289 s. The last two runs cloned the branch with their build, which was not in `main` yet. A run before these two recovered just as well, with 2.72 s lost, but our test left one object behind in the bucket, so [we do not count it](evidence/README.md#runs-that-failed).

## Who it is for

Somebody who runs Postgres on a server of their own, because of the price or because the data has to stay with them, and who would have to work out how to restore it on the day the server dies. Their job: get the database back, know how much is missing, and not make it worse in a hurry.

That is why a restore is one command, why it checks the data before it lets anybody in, and why `akuda drill` rehearses the whole thing while nothing is wrong.

## Check it yourself, no server, no keys

From a clone, with Go 1.27, a C compiler, Python 3 and git:

```bash
git clone https://github.com/linoxbt/Akuda.git && cd Akuda
make verify      # builds every program and runs the unit tests with the race detector
make evidence    # checks every recorded output, and that this README shows its numbers
make vuln        # looks for known vulnerabilities in the Go code. Needs the internet
```

`make evidence` prints:

```
recorded outputs:  102, from 18 commits
failure tests:     F1 F2 F3 F4 F5 F6 F7 F8 F9 F10
restores verified: 31, with 0 holes and 0 changed rows
forbidden writes:  17 tried, all refused
EVIDENCE OK
```

It checks the recordings and cannot repeat them. To do that you need a server and a bucket: see [Run the tests yourself](#run-the-tests-yourself).

## How it works

1. **Create.** `akuda create shop` starts Postgres in a virtax machine of its own, with no internet access. It writes a **recovery kit**, a small file with the encryption key, and asks you to save it elsewhere before it goes on.
2. **Every change leaves the server.** Postgres hands its change log (WAL) to Akuda at least every 10 seconds. During a bulk load the uploads can fall [minutes behind](RESULTS.md#pushing-wal-faster). It is encrypted inside the machine and goes to the bucket through the **gateway**, the only program that has the bucket's keys.
3. **The server dies.** Nothing on it is needed any more. The bucket has the backups, and you have the kit.
4. **Restore.** On any server with virtax and Akuda, `akuda restore shop --latest` or `--at TIME` builds a new machine, replays the changes and checks every table. It takes a first new backup, and only then opens the port.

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

A restore, in order:

```
check that the time asked for is covered and no piece is missing
make a new machine that may read the old archive and write only to a new one
download the backup, replay the changes up to the target
check every table and index                            <- nobody can connect before this
first backup into the new archive
the database's record points to the new archive        <- until here, nothing has changed
open the port
```

## How a fork is kept away from the backups

A fork is a copy of a running machine, memory included. It wakes up believing that it is the original, with the original's settings and encryption key, and could write into the original's backup history. One wrong file there can ruin a restore.

1. **Every archive has one owner.** Two records in the bucket must agree that a machine owns an archive before the gateway lets it write. Machines cannot change them.
2. **virtax says who is calling.** A fork has a machine ID of its own, even for a program that was already running when it was copied. The gateway asks virtax on every request and trusts nothing that the machine says about itself.
3. **The fork is refused.** It gets 403, also with its parent's identity file and key.
4. **Then it is tidied up.** The guest service switches archiving off in the fork, so that its disk does not fill. Safety does not depend on this: [F3](evidence/phase-4/f3.txt) passes without it.

![The recorded output of F2: the fork's writes are refused with 403, and its parent is restored with 0 rows lost](docs/fork.svg)

The same rule covers an old server that comes back after its database was restored elsewhere. It goes on writing to its old archive and is refused at the new one ([F10](evidence/phase-4/f10.txt#L69)).

**What a database machine can never do**, whatever runs in it: read or write an archive that it does not own or was not given, overwrite or delete a backup, its own included, or see the bucket's keys.

**What a client of the database can never do** with the connection that Akuda prints: run programs in the machine, read the encryption key, or put files into the archive ([the test](test/virtax/client.sh)).

## How virtax is used

| virtax feature | What Akuda does with it | Where |
| --- | --- | --- |
| **Machines** | Each database has one of its own, with no internet access | [internal/vx](internal/vx) |
| **Disks** | A boot disk copied from one Postgres disk, and a separate data disk | [internal/vx](internal/vx), [deploy/postgres-disk.sh](deploy/postgres-disk.sh) |
| **Points** | A fork starts from a point: the memory and disks of the running database | [internal/fork](internal/fork) |
| **Networks** | Each database, fork and restore gets a closed network of its own | [internal/vx](internal/vx) |
| **Host service** | The gateway. It asks virtax which machine is calling, so there is no password to steal | [internal/gateway](internal/gateway), [internal/identity](internal/identity) |
| **Guest service** | `akuda-guest` takes the scheduled backups, with hooks before a capture and after a fork wakes | [cmd/akuda-guest](cmd/akuda-guest) |

## How Cloudflare R2 is used

- **It is the only thing that has to survive.** Backups, WAL and the records of who owns what are all there, under `akuda/v1/`.
- **It holds nothing readable.** Backups and WAL are encrypted before they leave the database's machine. The key is in your kit and never in the bucket.
- **Nothing is written twice.** Every upload says "only if this does not exist yet", so a backup cannot be replaced, not even by its owner.
- **One key, in one place.** Use a key that is limited to one bucket. Only the gateway and the `akuda` command have it.

## Quick start

These commands work on a clean server: [F8](evidence/phase-5/f8-part-2.txt#L41) pasted them into a terminal on new servers made from the stock Ubuntu image. Steps 1 to 4 took 3.5 minutes there.

You need a server with Ubuntu 26.04, `/dev/kvm`, 4 CPUs, 16 GB of memory and a 100 GB disk, a user with passwordless `sudo`, and an R2 bucket with a key limited to it. On Google Cloud, use an `n2-standard-4` with nested virtualization. No firewall port has to be open. Run everything on the server, in one shell.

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

`--from` says who may connect to the database's port, and can be given several times. Akuda does not guess: it wants `--from`, or `--public` for everyone who gets through the server's firewall, and prints who may connect.

The connection is for the role `app`, which owns the database `app` and has no other right. The superuser stays inside the machine, for Akuda itself.

Connections from the network must use TLS. The connection line ends in `sslmode=verify-full&sslrootcert=shop.crt`, so that a client also checks that it reached this database. **Give clients a copy of `shop.crt`**, in the folder they run in, or with its path in the line. It is no secret, and stays the same after a restore. A fork has [one of its own](evidence/phase-7/tls.txt).

**Copy `shop.recovery.json` off the server.** It holds the encryption key, and without
it the backups cannot be read.

**6. When the server is gone**, do steps 1 to 4 on another one, copy the kit there, and:

```bash
bin/akuda restore shop --latest --from $IP/32 --kit shop.recovery.json
bin/akuda restore shop --at "2026-12-30T14:32:07+01:00" --from $IP/32 --replace --kit shop.recovery.json   # or a chosen time
```

The second command has `--replace` because after the first one `shop` runs on this server. Akuda refuses to restore beside a running original, because its clients would go on writing to a copy that is no longer the database. With `--replace` it shuts the original down first and keeps its disks. For `--latest` it also checks that every write of the original is in the bucket before it goes on. If the restore then fails, it starts the original again.

**Akuda sees only the server it runs on.** If the original still runs on another one, Akuda cannot know. Stop it there yourself.

**7. Before it holds data that matters**

- **Lock the backups.** In Cloudflare, open the bucket's settings, add a bucket lock rule for the prefix `akuda/v1/lineages/`, and keep objects for 8 days or more. Then `bin/akuda lock-check` must say `locked`. Use no prefix above it: Akuda has to change the records next to it.
- **Keep a second copy.** Make another bucket with a key of its own, and use the two lines for it in [deploy/cluster.toml.example](deploy/cluster.toml.example). `akuda status` says whether the copy is complete.
- **Get alerts.** [deploy/akuda-watch.service](deploy/akuda-watch.service) runs `akuda watch`. Run it on another server than the database's: a dead server alerts nobody.

[.env.example](.env.example) lists every setting that `akuda` reads.

## Commands

| Command | What it does |
| --- | --- |
| `akuda create NAME` | A new database, its recovery kit and its first backup. Goes on where it stopped if it was killed |
| `akuda status NAME` | PROTECTED, LAGGING or UNPROTECTED, how many seconds are at risk, and the times you can restore to |
| `akuda backup NAME` | A full backup now. The guest service also takes them on a schedule |
| `akuda fork NAME --name FORK` | A running copy with a password of its own and no access to the backups |
| `akuda drill NAME --kit FILE` | A test restore that checks the data and removes itself |
| `akuda watch NAME --kit FILE --alert COMMAND` | Runs until you stop it. Does a drill every day, and runs your command when the database is not PROTECTED, when a drill fails, and when it is well again |
| `akuda prune NAME --kit FILE --keep 7d` | Lists the backups that no restore within the last 7 days needs, and deletes them with `--yes` |
| `akuda lock-check` | Tries to delete a small new object among the backups, to show whether the bucket's lock works |
| `akuda restore NAME --latest` or `--at TIME` | The database again, on a new machine. `--replace` stops an original that still runs on this server. `--dry-run` only says what would be restored |

`create`, `fork` and `restore` want `--from CIDR` or `--public`, also for a port that exists already. `--json` prints the result for a script. `restore` and `drill` take `--from-copy`, to read from the second bucket. `restore --at` takes `--stored-before TIME`, to leave out what somebody added to the bucket later.

| Exit code | Meaning |
| --- | --- |
| 0, 1, 2 | Success, a failure without a code of its own, bad input |
| 3, 4, 7 | Not found, not possible now, the bucket does not answer or its answer is unclear |
| 10 | Restored, but the check found something wrong |
| 11 | The archive ends before the time that was asked for |

After a failed restore, Akuda reads the database's record again and says whether it is unchanged, has changed, or could not be read.

## Record so far

<!-- evidence:start -->
From `make evidence`, counted from the recorded outputs in [evidence/](evidence):

| | |
| --- | --- |
| Failure tests passed | 10 of 10 |
| Recorded outputs, each with its command, commit, versions, time and exit code | 129, all with exit code 0 |
| Restored databases compared with the writer's own log, row by row | 78 times |
| Holes found, and rows that had changed | 0 and 0 |
| Direct writes tried by a machine that may not write there | 49, all refused with 403 |
| Older and failed runs that are kept, with what fixed them | 71 |
| Last recorded | 2026-12-30 |
<!-- evidence:end -->

Also in the record, as it happened:

- **Four faults in Akuda were found by these tests**, and are fixed. One of them: a false object in the bucket hid that a write was not saved yet, and `akuda status` said PROTECTED.
- **We once reported a pass that was none.** A platform check had stopped before its verdict. That is why every output now has its exit code.

All of them are in [Runs that failed](evidence/README.md#runs-that-failed).

## Run the tests yourself

On a server that is set up as above, after `. ~/akuda-env.sh`. The tests make their own databases and remove them. They use your real bucket and need `sudo`. F6 and F7 stop the gateway for every database, so run those alone.

| Test | What we break | Result | Command |
| --- | --- | --- | --- |
| Restore | The database is destroyed, then restored both ways | [Pass](evidence/phase-9/phase2.txt) | `make virtax-phase2` |
| F1 | The uploader is killed half way | [Pass](evidence/phase-9/f1.txt) | `test/failure/f1.sh` |
| F2 | A database is forked under load | [Pass](evidence/phase-9/f2.txt) | `test/failure/f2.sh` |
| F3 | The same, without the guest service | [Pass](evidence/phase-9/f3.txt) | `test/failure/f3.sh` |
| F4 | A WAL segment is missing from the bucket | [Pass](evidence/phase-9/f4.txt): the restore stops and names it | `test/failure/f4.sh` |
| F5 | A WAL segment is corrupted | [Pass](evidence/phase-9/f5.txt): the restore fails, and no port leads to it | `test/failure/f5.sh` |
| F6 | The gateway is away for 5 minutes | [Pass](evidence/phase-9/f6.txt): 15,580 of 15,580 rows restored | `test/failure/f6.sh` |
| F7 | The gateway stops during a restore | [Pass](evidence/phase-9/f7.txt): nothing is promoted early | `test/failure/f7.sh` |
| F8 | The server is deleted, and a clean one takes over | Pass: [the loss](evidence/phase-9/f8-part-1.txt), [the recovery](evidence/phase-9/f8-part-2.txt) | `test/failure/f8.sh`, `lose` and then `recover` |
| F9 | A time outside the window is asked for | [Pass](evidence/phase-9/f9.txt): refused, with the window | `test/failure/f9.sh` |
| F10 | A server loses its power, and comes back after the restore | [Pass](evidence/phase-9/f10.txt): it writes only to its old archive | `F10_SERVER=HOST test/failure/f10.sh` |
| Stolen bucket key | With the real key: delete and overwrite locked backups, and add false records and backups | [Pass](evidence/phase-9/lock.txt), and [fails on the build before](evidence/phase-7/lock-before.txt) | `test/virtax/lock.sh` |
| Second copy | Everything of a database is deleted from the first bucket. Also alerts and `prune` | [Pass](evidence/phase-9/copy.txt), and [fails on the build before](evidence/phase-7/copy-before.txt) | `test/virtax/copy.sh` |
| TLS | From a second server: no TLS, a wrong certificate, a wrong name, and a recording of the network packets | [Pass](evidence/phase-9/tls.txt), and [fails on the build before](evidence/phase-7/tls-before.txt) | `make virtax-tls SERVER=HOST` |
| Internet | A client on another server connects to the public address, through one firewall rule for its address and that port | [Pass](evidence/phase-7/internet.txt) | `test/virtax/internet.sh` |
| WAL upload | A segment that is saved already, with the same and with other content, answers that get lost, a fork, and the gateway away | [Pass](evidence/phase-9/push.txt): nothing is overwritten | `BEFORE=PROGRAM test/virtax/push.sh` |
| Drill | A test restore that removes itself | [Pass](evidence/phase-9/drill.txt) | `make virtax-drill` |

F8 deletes a Google Cloud server and makes a new one. F10 needs a second server and somebody to start it again. The first lines of both scripts say what they expect. [How the evidence is recorded](evidence/METHOD.md) is written down too.

## Limits and safety

- **The last seconds are lost.** Writes that were not archived when the server died are gone: 0.6 to 7.6 seconds in our recorded runs, with small rows, and 10.7 and 10.9 seconds in two rehearsals of the [demo](demo).
- **During a bulk load it is more than a minute.** A server deleted in the middle of a 5 GB load lost [69 s of writes](evidence/phase-9/bulk-load.txt), 2,330 of the 3,500 MB loaded so far among them, with 0 holes. It was [76 s](evidence/phase-8/bulk-load.txt) before uploads became [about a third faster](RESULTS.md#pushing-wal-faster). The later it dies the more is lost: after 5 GB in 276 s, about 3 GB was not in the bucket yet and needed [268 s more](evidence/phase-5/bench-5gb.txt#L24), measured with the slower uploads. `akuda status` shows how far behind it is, but it still says PROTECTED until that is 60 s.
- **When virtax's storage pool is full, Postgres stands still with no error.** All databases on a server share one pool. When it has almost no room left, their writes wait, without a message from Postgres: in [one of our tests](evidence/phase-8/earlier/wal-pushes-pool-full.txt) for over an hour. They go on when a disk you no longer need is removed. Akuda does not watch the pool, so look yourself, before a big load and from time to time. `worker-0` is the server's name in `vx node list`:

  ```console
  $ vx node get worker-0 | grep Pool
                  Pool: 100 GiB
             Pool free: 97.1 GiB
  ```

- **It is recovery, not high availability.** The database is down until the restore ends.
- **Lose the kit and the server, and the backups are unreadable.** Nobody can make the key again, so keep a copy off the server.
- **Akuda sees only its own server.** It refuses to restore beside an original that runs there, and cannot see one on another server. An old server that comes back runs its old database. Its backups are kept apart, but a client that still connects there writes to the old copy, and `akuda status` there says LAGGING. Two servers can also each create a database with the same name at the same moment. Commands that take only a name then refuse to work.
- **TLS certificates cannot be renewed.** Every connection from the network is encrypted, clients check that they reached the right database, and anything else is [refused](evidence/phase-7/tls.txt). A certificate lasts 10 years, and only a restore makes a new one. Whoever has the recovery kit can sign for the database. The passwords are as safe as the place where you keep the connection line.
- **A fork can read everything that its parent held at that moment**, including the encryption key, the private key of its TLS certificate, the passwords of other roles and data in memory. It gets a certificate of its own, but somebody who takes over a fork and can redirect your clients' traffic could pose as the parent. Its programs also share the original's random state, so restart anything that makes keys or tokens.
- **A fork makes its parent wait**: [0.5 to 1.2 s](evidence/phase-7/f3-alone-3.txt) for the longest commit in three runs of F3 alone, and up to [2.5 s](evidence/phase-7/f2-with-f3-3.txt) with two forks at once. It was up to [40.6 s](evidence/phase-7/earlier/f3-40-seconds.txt#L37) before, because Postgres [wrote everything twice](evidence/phase-7/walwrites-before.txt) to a disk that was already busy saving the fork's memory. A slower disk, more memory or a bulk load, which was [up to 11 s](RESULTS.md#forks) on an earlier build and was not measured again, makes it longer. Akuda does not warn before it forks a busy database.
- **Databases made before 28 December 2026 have no role `app`.** Their superuser had been given to clients, and is now kept off the network. Make such a database again, or add the role by hand. **Databases made before 29 December 2026 have no TLS**: a restore with `--replace` gives them one, and until then `akuda fork` cannot fork them.
- **Whoever runs the server can do everything.** The `akuda` command and the gateway have the bucket's keys. Without a lock on the bucket, those keys can delete every backup, and Akuda does not set the lock for you.
- **With a lock, a stolen bucket key can still do harm.** It could not delete or overwrite any of [the stored backups](evidence/phase-7/lock.txt), and a deleted or false database record was noticed and not believed. But it can add false objects, which you then pass over with `--stored-before`, and it can stop new backups, which `akuda watch` reports. When an object's lock ends, the key can delete it. Whoever can administer your Cloudflare account can remove the lock. A database made by an earlier version has no signed records until its next restore.
- **The second copy is a little behind**, normally seconds. It is made by the gateway on the same server, so what had not been copied when the server died is only in the first bucket. The gateway never deletes there: `akuda prune --copy` does. Someone who takes over the server has the keys of both buckets, so lock both.
- **`akuda watch` cannot report the death of its own server.** Run it on another one, or let something else watch that server.
- **The gateway sets no limits.** One machine can fill the bucket, or slow down the archiving of the others.
- **The bucket grows until you prune it, and commands get slower with it.** Every backup is a full one, every 6 hours. `akuda prune` deletes old ones, but only when you run it, and not what a new restore may still read. `status`, `create` and `restore` read the whole list of archived WAL. For a database that writes all the time that is, calculated and not measured, 14 requests after a day, 381 after 30 days and about 4,600 after a year. An idle database costs about 23,000 reads a day, also calculated.
- **A restore that fails or is killed leaves its machine behind**, with the encryption key on it, and cannot go on. If it was killed after `--replace` had stopped the original, that stays stopped until you start it. Akuda prints the command for it first.
- **If only the last step of a restore fails**, the port, no command can open the port later. Akuda says so, and the data is safe.
- **`create` can get stuck for good** if its machine stops at a bad moment. The database's name is then taken.
- **Some waits have no end**: for a recovery, for a first backup, and in the guest service for a scheduled backup that hangs, which holds up all later ones.
- **Postgres has fixed settings.** `shared_buffers` stays at 128 MB, whatever `--memory` says. The WAL interval of 10 seconds and the backup interval of 6 hours have no option. `akuda status` shows some problems of the guest service only with `--json`.
- **The unit tests cover the commands and the rules, and little of the rest.** The gateway program and the guest service have none, and GitHub's checks run no test on virtax. Most of what this page claims rests on the recorded runs.

**Not proven yet:** databases over 5 GB, a disk that runs full, and servers other than Google Cloud `n2-standard-4`.

**Not built yet:** commands to list or delete a database or a fork, to check a server (`doctor`), and to change a port or a password. Pruning on a schedule. Resuming a restore. Incremental backups and parallel uploads of WAL. Public container images, and base images that are pinned by digest and not only by tag.

## Tech stack and layout

Go 1.27, one module. Third-party: virtax 0.1.23 runs the machines, Postgres 17.12 is the database, [WAL-G](https://github.com/wal-g/wal-g) 3.0.10 packs, encrypts and unpacks the backups, and Cloudflare R2 stores them. The code uses the AWS SDK, pgx and gRPC. Everything else in this repo was built during the hackathon, in December 2026.

| Folder | What is in it |
| --- | --- |
| [cmd/](cmd) | The programs: `akuda`, `akuda-gateway`, `akuda-guest` in each database's machine, and `akuda-wal`, which moves the WAL |
| [internal/](internal) | What they are made of: the gateway's rules, create, fork, restore, status, and the bucket's records |
| [images/](images), [deploy/](deploy) | The Postgres machine, and the cluster files that the quick start uses |
| [tools/writer](tools/writer) | The client that logs each confirmed row, and the verifier |
| [tools/walbench](tools/walbench) | The bulk load and the trial of several pushes at once, for the benchmarks only |
| [test/](test) | `failure/` has F1 to F10, `bench/` the benchmarks, `virtax/` the other tests on a server, `local/` rehearsals in Docker |
| [evidence/](evidence) | The scorecard and every recorded output, failed runs included |
| [spike/](spike) | The first checks of what virtax can do |
| [scripts/](scripts) | The check behind `make evidence`, and the pictures above, drawn from the recordings |
| [docs/](docs) | The design, and the pictures |
| [site/](site) | The website and the guide, as plain files without a build step |
| [demo/](demo) | A real server deleted and its database restored, as one script to watch or record |

## Licence

[MIT](LICENSE), copyright (c) 2026 linoxbt.
