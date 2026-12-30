# Akuda build spec

Dec 25, 2026 · @Lino

## What we are building

Akuda is self-hosted managed Postgres on virtax. Destroy the whole server, and one command brings the database back on a new one at the second you choose.

Each Postgres VM ships encrypted base backups and WAL (its change log) to storage outside the server. The hard part is virtax’s own forking: a fork wakes up believing it is the original, so it could write into the original’s backup history. Akuda makes that impossible.

**Targets to prove by submission**

| Measure | Target |
| --- | --- |
| Confirmed writes lost when the server is destroyed | Under 15 seconds of writes |
| Restore of a 1 GB database onto a ready server | Under 5 minutes |
| Writes accepted from a fork into its parent’s archive | 0 |
| Failure tests passing on a clean server | 10 of 10 |

These are goals, not results. The README publishes whatever is measured.

**In scope:** create, continuous backup, restore to a time, safe forks, restore drills, failure tests, a CLI.

**Out of scope:** automatic failover between nodes, except for the option in the zero-loss mode, a web dashboard, other databases, connection pooling. Zero-loss mode and the disk engine are stretch goals.

## Facts checked and tests to run first

The design rests on documented behaviour and on the six day-one tests below, which passed on a virtax 0.1.23 server on Dec 27, 2026. Every later test was run again on 0.1.27 on Dec 30, see the [scorecard](../evidence/README.md).

**Confirmed in primary sources**

| Fact | Why it matters | Source |
| --- | --- | --- |
| A host service can ask its worker which machine has an address (`virtax.cluster.Hosted/WhoIs`). The answer includes the machine `id`. | The gateway identifies callers without passwords | [Services](https://docs.virtax.dev/setup/services.md), `hosted.proto` in npm package `virtax` 0.1.21 |
| Machines reach a host service even when their egress is `none` | Database VMs need no internet access | [Services](https://docs.virtax.dev/setup/services.md) |
| Guest services get `before-capture` and `after-start-from-point` hooks, 5 seconds each | Checkpoint before a fork, clean up after it | [Services](https://docs.virtax.dev/setup/services.md) |
| A fork needs every point disk copied and attached under the same name | Data lives on its own disk, so both disks are copied | [Fork](https://docs.virtax.dev/build/fork.md) |
| A fork’s memory still holds the source’s secrets | Bucket keys must never enter a database VM | [Secrets](https://docs.virtax.dev/build/secrets.md) |
| If a recovery target is set and WAL runs out first, Postgres shuts down with a fatal error | A missed target fails loudly | [Postgres 17](https://www.postgresql.org/docs/17/runtime-config-wal.html) |
| R2 supports `If-Match` and `If-None-Match` on PutObject, evaluated atomically | Ownership records can be written exactly once | [R2 S3 API](https://developers.cloudflare.com/r2/api/s3/api/) |
| WAL-G accepts a custom endpoint, path-style URLs and libsodium encryption | It can point at the gateway unchanged | [Storages](https://wal-g.readthedocs.io/STORAGES/), [WAL-G](https://wal-g.readthedocs.io/) |

**Day-one tests**

- [x] **T1. Server.** `/dev/kvm` exists, the kernel is 6.17 or newer, and `vx node list` shows every node alive.
- [x] **T2. Fork identity.** Fork a machine. `WhoIs` returns a different `id` for the copy.
- [x] **T3. Reach.** A machine with egress `none` can call a host service, and that host service can reach R2.
- [x] **T4. WAL-G through a proxy.** WAL-G uploads and downloads a 200 MB backup through a small re-signing proxy, including multipart.
- [x] **T5. Data disk.** Postgres starts with its data directory on a second virtax disk and survives stop and start.
- [x] **T6. Raw disk (disk engine only).** A helper VM reads and writes a disk attached without a mount path, and a VM boots from a disk rebuilt that way.

If T2 fails, single-writer archives cannot rest on machine IDs: stop and ask in the virtax Discord. If T4 fails, replace the proxy with a small custom upload API and drop WAL-G for WAL only. If T6 fails, drop the disk engine.

**What they found.** One Google Cloud `n2-standard-4`, Ubuntu 26.04, kernel 7.0.0-1022-gcp, virtax 0.1.23, real R2. Scripts are in `spike/`, output in `evidence/phase-0/`.

| Test | Result |
| --- | --- |
| T1 | Passed. The worker and the ingress node are `alive`. `vx node list` shows no health for a control node |
| T2 | Passed. The copy has another `id`, and a process that was already running in the parent gets the copy's `id` too |
| T3 | Passed. With egress `none` the internet times out, and the host service reaches R2 |
| T4 | Passed. 224 MB up in 6.4 s, in 11 parts, and down in 8.3 s, through Akuda's own gateway |
| T5 | Passed. Clean shutdown, and the same rows after the start |
| T6 | Passed. A 10 GiB disk copied in 4 MiB blocks was identical and booted. The copy took 118 s, 87 MB/s |

- `WhoIs` finds a machine by address, so an address must belong to one machine. virtax refuses an address that another net in the cluster has, on a separate network too. A request that a fork sent from its parent's address never reached the host service.
- `WhoIs` answers gRPC `NotFound` when no machine has the address. Every other error is a failed lookup, which the gateway refuses.
- An `oci` machine has no `/dev/disk/by-id`. A disk's name is in `/sys/block/vd*/serial`.
- A fork's log begins with its parent's lines, because the log is kept in memory.
- `vx machine logs` writes what the machine wrote to stderr to its own stderr.
- `vx machine logs` refuses a machine that has stopped. `--follow`, started while it runs, prints every line up to the last one, so Akuda follows the log of a machine from its creation.
- `vx machine exec` exits with 125 for its own failures, and a command can exit with 125 too. With `--json` the last object is `{"exited":{"code":N}}`, and only if the command ran to its end.
- The server reaches a machine at its private address. No public port is needed for that.
- virtax restarts a host service that ends, and waits 1, 2, 4, 8, 16 and then 30 seconds between tries if it keeps ending.
- virtax keeps no exit code of a machine that was stopped on request (`ended` is null).
- A public port answers only packets that arrive at the server's outside card. The server itself and the machines in the cluster cannot reach it, so a connection through it is only proven from another computer.
- Process 1 of a machine gets every orphan. Postgres must not be process 1: it takes a killed orphan, such as WAL-G after its caller was killed, for a crashed backend and restarts with all connections. So the entrypoint's shell stays process 1, passes signals on and exits with Postgres's code.
- `vx machine exec`, `fs`, `logs` and `call` talk to the worker itself. Every one-server cluster gives its worker the same internal address, `10.255.255.249`. So on a server with a cluster of its own, those commands cannot reach another cluster's machines: they reach the local worker, which refuses them. Run `akuda` on the server that it works on.
- After a server has lost its power, virtax starts its host services and the machines that ran by themselves. The end of a host service's log can then hold zero bytes in place of its last lines.
- A host service sees the server's files, because virtax does not change its root. So a stock image can start a binary that lies on the server.

## Architecture

Database VMs never touch the bucket. All traffic goes through one gateway on the server, which checks the caller’s machine ID with virtax before every request.

*Diagram: Only the owner VM can write to an archive outside the server (Akuda architecture · archive, refused fork, restore)*

Server A (will be destroyed)\
Server B (fresh virtax)\
Postgres VM: shop · Postgres 17 and WAL-G · Guest service: backups · No internet access\
Fork of shop · Believes it is the original · Has a different machine ID\
S3 gateway · Holds the bucket keys · Asks virtax who calls · One owner per archive\
Cloudflare R2 · Base backups and WAL · One folder per lineage · VMs cannot delete\
S3 gateway · Grants read only\
Restored VM · Replays WAL to your time\
WAL\
refused\
encrypted\
restore

| Part | Runs as | Job |
| --- | --- | --- |
| `akuda` | CLI on the server | Creates, forks, restores and drills databases |
| `akuda-gateway` | virtax host service | Checks ownership, signs requests, streams to R2 |
| `akuda-guest` | virtax guest service in each database VM | Answers capture and fork hooks, runs base backups, reports health |
| `akuda-wal` | Command inside the VM | Moves WAL for Postgres and returns safe exit codes |
| Postgres image | OCI machine | Postgres 17, WAL-G and the start-up logic |

The CLI writes ownership records straight to the bucket with the operator’s credentials. The gateway therefore needs no admin API, and VMs have nothing to attack there.

## Repo, server and configuration

One Go module builds four static binaries. Go fits because the gateway is mostly an HTTP proxy, WAL-G is also Go, and static binaries run inside virtax services without extra libraries.

```text
akuda/
  cmd/akuda/           CLI
  cmd/akuda-gateway/   host service: S3 proxy and ownership checks
  cmd/akuda-guest/     guest service: hooks, backups, health
  cmd/akuda-wal/       wrapper Postgres calls to push and fetch WAL
  internal/vx/            every virtax call, behind one interface
  internal/store/         bucket records and conditional writes
  internal/policy/        pure allow/deny rules, no I/O
  internal/restore/       restore state machine
  internal/client/        the role and database that clients get
  internal/create/        create, step by step, with a journal
  internal/status/        protection state and seconds at risk
  internal/fork/          fork
  internal/guest/         messages between the CLI and the guest service
  internal/identity/      who the gateway says a machine is
  internal/pending/       notes of unfinished forks and drills
  images/postgres/        Postgres 17, WAL-G, entrypoint
  images/gateway/
  deploy/cluster.toml.example
  test/failure/           F1 to F10
  test/virtax/            the phases' own tests
  tools/writer/           demo writer and verifier
  tools/walbench/         measures how fast WAL reaches the archive
  evidence/               recorded output of every test
  scripts/                the check behind make evidence, and the pictures
  docs/                   SPEC.md and the pictures
  README.md  RESULTS.md  LICENSE
```

`internal/vx` starts by calling `vx --json`. That is quick to build and has documented exit codes. Moving it to gRPC later changes one package.

### Server

Google Cloud `n2-standard-4` with nested virtualization, Ubuntu 26.04, 150 GB disk. Create a second one on demo day as the recovery server. Open these ports to your own IP only:

```bash
gcloud compute firewall-rules create akuda-dev \
  --allow=tcp:7400,tcp:30000-32767 --source-ranges=YOUR_IP/32
```

Install virtax, following the [one-server guide](https://docs.virtax.dev/setup/install/one-server.md):

```bash
mkdir -p ~/virtax-one && cd ~/virtax-one
curl -fsSL https://storage.googleapis.com/virtax-releases/install-virtax-install.sh | sh
./virtax-install init                       # answer 1 for a single node
# edit cluster.toml, then:
./virtax-install up cluster.toml --dry-run
./virtax-install up cluster.toml
curl -fsSL https://storage.googleapis.com/virtax-releases/install-vx.sh | sh
```

Google's Ubuntu image filters packets by their return path strictly. Both test servers have it set to loose, on the second one before the install:

```bash
echo 'net.ipv4.conf.all.rp_filter = 2' | sudo tee /etc/sysctl.d/61-rp-filter.conf && sudo sysctl --system
```

Google Cloud servers sit behind address translation. Use the private address for `at`, both range `blocks` and the ingress `addresses`. Use the public address only in `ssh`. `virtax-install` can also run on the server itself, over SSH to the private address. Set `outside` to the card shown by `ip route get 1.1.1.1`. Pin the virtax release you install and do not upgrade mid-build.

The pool keeps up to a quarter of itself free, so give it more than the disks need. The first test server has a 150 GB disk and a 100 GiB pool, the second one a 100 GB disk and a 60 GiB pool. Keep `.virtax-state/` safe and private: every later `up` needs it.

### Services in cluster.toml

Install virtax first, create the secret store, then add these tables and run `up` again. Do this before creating databases, because updating a single worker means stopping its machines.

```bash
vx secret store create --name akuda \
  --secret r2-key-id=./r2-key-id --secret r2-secret=./r2-secret --json
```

```toml
[[cluster.host_services]]
name = "akuda-gateway"
at = "10.64.255.200"
image = "ghcr.io/YOU/akuda-gateway:0.1.0"
command = ["/bin/akuda-gateway"]
config = { port = 9000, bucket = "akuda", endpoint = "https://ACCOUNT_ID.r2.cloudflarestorage.com" }
variables = { R2_KEY_ID = { store = "sto_...", name = "r2-key-id" }, R2_SECRET = { store = "sto_...", name = "r2-secret" } }

[[cluster.guest_services]]
name = "akuda-guest"
image = "ghcr.io/YOU/akuda-guest:0.1.0"
command = ["/bin/akuda-guest"]
hooks = ["before-capture", "after-start-from-point"]
```

Until the images are public, `deploy/cluster.toml.example` starts the gateway from a file on the server and the guest service from a file on the machine's own boot disk (both see the files of where they run, because virtax does not change their root), and `deploy/postgres-disk.sh` makes the Postgres boot disk from the stock image by the Dockerfile's steps. `akuda` finds that disk by its ID in `AKUDA_PG_DISK`. F8 showed that a clean server works this way too, without the public images.

### Postgres settings

```ini
wal_level = replica
archive_mode = on
archive_command = '/usr/local/bin/akuda-wal push "%p"'
archive_timeout = 10s
track_commit_timestamp = on
```

Postgres suggests an `archive_timeout` of about a minute, because every forced segment is full length. Akuda uses 10 seconds to cut data loss and relies on WAL-G compression to limit the cost. Make it configurable and publish the storage used.

### WAL-G settings inside the VM

```bash
AWS_ENDPOINT=http://10.64.255.200:9000
AWS_S3_FORCE_PATH_STYLE=true
AWS_REGION=auto
AWS_ACCESS_KEY_ID=unused            # the gateway ignores and replaces these
AWS_SECRET_ACCESS_KEY=unused
AWS_REQUEST_CHECKSUM_CALCULATION=WHEN_REQUIRED
AWS_RESPONSE_CHECKSUM_VALIDATION=WHEN_REQUIRED
WALG_COMPRESSION_METHOD=zstd
WALG_LIBSODIUM_KEY_TRANSFORM=hex
WALG_PREVENT_WAL_OVERWRITE=true     # false in the first try of a WAL push, see below
TOTAL_BG_UPLOADED_LIMIT=1            # each WAL push confirms its own file, see below
# WALG_LIBSODIUM_KEY comes from the database's own virtax secret
# WALG_S3_PREFIX is set by akuda-wal from the machine's lineage
```

`akuda-wal push` runs WAL-G up to twice. The first try has `WALG_PREVENT_WAL_OVERWRITE=false`, so WAL-G does not ask eight times whether the object exists, which is a third of the time of a push. That overwrites nothing: the gateway sends every upload with `If-None-Match: *`. If the first try fails, for whatever reason, the second one runs with `true`, and its result counts. WAL-G then reads an object that is there: the same content is a success, which is needed after an answer that was lost, and other content is an error.

`akuda-wal` refuses to run without a valid key, because WAL-G would upload plaintext and report success. It also turns WAL-G's background uploads off. WAL-G notes those in a file in the data directory and later trusts it without asking the bucket, but a fork or a restored copy has that file and a different archive.

## Bucket layout and records

Every writable database gets its own archive folder, called a **lineage**. A lineage has exactly one owner machine for life. Creating, restoring or adopting a database always makes a new lineage.

This is simpler than a lease that expires. Nothing needs renewing, and an old server that comes back from the dead can only write to its own old folder.

```text
akuda/v1/
  databases/<db_id>.json             current state, updated with If-Match
  lineages/<lineage_id>/meta.json    owner, written once with If-None-Match: *
  lineages/<lineage_id>/walg/...     WAL-G base backups and WAL
  machines/<machine_id>.json         what this machine may read and own
  drills/<db_id>/<timestamp>.json    restore drill results
```

**databases/&#60;db\_id>.json**

```json
{
  "id": "db_01J...", "name": "shop", "pg_major": 17,
  "cpus": 1, "memory": "1G", "data_disk": "20G",
  "current_lineage": "lin_01J...",
  "history": [{ "lineage": "lin_01J...", "from": "2026-12-27T10:00:00Z" }]
}
```

**lineages/&#60;lineage\_id>/meta.json**

```json
{
  "id": "lin_01J...", "db": "db_01J...",
  "owner_machine": "<machine id>",
  "reason": "create | restore | adopt",
  "parent": null, "restored_to": null,
  "created_at": "2026-12-27T10:00:00Z"
}
```

**machines/&#60;machine\_id>.json**

```json
{ "machine": "<machine id>", "own": "lin_01J...", "read": [], "read_until": null }
```

The gateway allows a write only when `machines/<id>.own` names the lineage **and** that lineage’s `owner_machine` is the caller. Both records must agree.

**Recovery kit.** `akuda create` writes `shop.recovery.json` with the database ID and its encryption key. The user keeps it off the server. Without it the backups cannot be read, so the CLI says so and makes the user confirm they saved it. Bucket credentials are supplied separately.

## Core protocols

### Create

1. Generate the database ID, lineage ID and encryption key. Store the key in a virtax secret and in the recovery kit.
2. Make a boot disk from the Postgres image and an empty data disk.
3. Create the machine with egress `none`, the guest service attached, and the data disk mounted at `/var/lib/postgresql/data`. Use a subfolder as `PGDATA`.
4. The entrypoint polls the gateway’s `/whoami` and waits. It has no role yet.
5. Write `meta.json`, then `machines/<id>.json`, then the database record.
6. The entrypoint sees its lineage, initialises Postgres and starts it. It makes the role `app`, which owns the database `app`. The superuser gets a random password that nobody keeps, and `pg_hba.conf` refuses it from the network.
7. The guest service takes the first base backup. Status stays `UNPROTECTED` until that finishes.
8. Allocate a public port, set who may connect, and print both that and the connection string of `app`.

**What a client can do.** The role `app` owns its database and is no superuser. It cannot run programs, read files or variables of the machine, or write files, so it can neither read the encryption key nor put a file into the archive. `test/virtax/client.sh` tries each of these, in the database, in a fork and after a restore.

`create` and `restore` ask the guest service for that backup with `BackupNow`, wait for it, and only then open the port. If `akuda` is killed meanwhile, the backup goes on.

Each step is noted in `~/.local/state/akuda/create-NAME.json`, which only the user can read and which is removed at the end. A rerun after a crash goes on from there and keeps the key and the kit. The kit is never overwritten. `--kit-saved` answers the question whether it was saved, for scripts. `--from` limits the port to ranges of addresses and can be repeated, and `--public` lets in everyone. `create`, `fork` and `restore` want one of them. The list is set before the port leads anywhere, also on a port that exists, and read back. `AKUDA_PUBLIC_ADDRESS` is the address in the connection string, because behind address translation the server does not know it.

Everything made for a machine carries the label `akuda-lineage`, and a port the label `akuda-db`. Cleaning up goes by label.

### Archive

1. Postgres calls `akuda-wal push` for each finished segment.
2. The wrapper reads its lineage from `/run/akuda/identity.json` and runs `wal-g wal-push`.
3. The gateway looks up the caller with `WhoIs`, checks ownership, re-signs the request and streams it to R2.
4. Exit 0 only after R2 confirms. Any other result is nonzero, so Postgres keeps the segment and retries.

If the gateway or R2 is down, the database keeps running and WAL builds up on the data disk. `akuda status` warns below 20% free space.

### Fork

1. Capture a point. The `before-capture` hook runs `CHECKPOINT`, limited to 4 seconds. If it times out the fork is still valid but starts slower.
2. Wait for the point, then copy its boot and data disks.
3. Start a new machine from the point on a separate network, with both disks attached under their original names.
4. The copy wakes holding the parent’s lineage in memory and may try to archive. **The gateway refuses it**, because the caller’s machine ID is not the owner.
5. The `after-start-from-point` hook asks `/whoami`, finds another machine ID than Postgres started with and no lineage, and sets `archive_command = '/bin/true'` so WAL does not fill the fork’s disk. It also ends each upload that the fork inherited from its parent: such an upload hangs on a connection that the fork never had, and Postgres looks at the new setting only once it ends.
6. Give the role `app` a new password, open a port and print the fork’s connection string.

7. Give the fork variables of its own in place of the parent's secret store. The point is removed.

`akuda` writes a machine record without rights for the fork, or it would wait for one when it starts again. After such a restart the entrypoint finds that the machine owns nothing, and Postgres starts with archiving off, with or without the guest service. If the hook did not switch it off, `akuda fork` says so after 20 seconds, and the fork's WAL piles up until it is started again.

The true owner must never stop archiving. So the guest service only acts if the machine ID has changed. A record that cannot be found is not enough.

The parent stands still for a moment while virtax copies its memory, and then shares the server's disk with that copy: 1 GB, on a disk that manages about 180 MB/s. That sharing, and not the stop, caused waits of 8 to 41 seconds, because Postgres filled each new WAL file with zeros first and so wrote everything twice. With `wal_init_zero = off` it writes once. The longest commit in F3 is now 0.5 to 1.2 seconds, and up to 2.5 seconds when two databases are forked at once. The setting does not weaken a commit: Postgres still flushes the WAL before it confirms, and a flush of a growing file also saves its size. There is no command to remove a fork yet. `vx machine remove FORK --disks all` does it, and its port, network and record stay.

Step 4 is the safety guarantee. Step 5 is housekeeping. The system must stay safe when step 5 never runs, and test F3 proves it.

### Restore

1. Read the recovery kit and database record. Work out the valid window: from the end of the oldest base backup to the newest archived segment.
2. Refuse a target outside the window and print the window. A segment’s upload time only says that its data is not newer. So if a segment is missing and the target is shortly before that, only recovery can tell on which side it lies: Akuda then warns, tries, and names the missing segment if recovery ends there.
3. Check that WAL is continuous from the chosen backup to the target. A gap stops the restore here.
4. Create a machine with no public port. Grant it read access to the old lineage for 6 hours and ownership of a new one.
5. Fetch the newest base backup that finished before the target. If the database was restored before, use the lineage that was current at the target, from `history`.
6. Write `recovery.signal` and these settings, then start Postgres:

```ini
restore_command = '/usr/local/bin/akuda-wal fetch "%f" "%p"'
recovery_target_time = '2026-12-30 14:32:07+01:00'
recovery_target_action = 'promote'
```

7. Verify: recovery has ended, `pg_amcheck` passes, and the last commit time is not after the target.
8. Take a base backup into the new lineage.
9. Switch `current_lineage` with `If-Match`, set who may connect, route the port and print the measured times.

**The original.** After step 3, Akuda looks for machines on this server that own a lineage of the database and are not stopped. If there is one, it refuses with exit code 4 and makes nothing. With `--replace` it shuts them down first: Postgres ends its last segment and archives it. For `--latest`, all of it must then be in the bucket, by the position in the log of the shutdown, or the restore stops. After any later failure the original is started again. Akuda looks once more just before step 9. It cannot see machines on other servers, and says so each time.

**An unclear write.** If R2's answer to the write in step 9 is lost, the record may have changed or not. Akuda reads it back before it tries again or reports. After every failed restore it reads the record once more and says what it found: unchanged, changed, or not known.

A restore has no journal yet. If it is killed, its machine stays, with its label, but no port leads to it and the database record is unchanged.

The settings go on Postgres's command line and not in a file, because files end up in the next base backup, and a restore from that would stop at the old target again. `recovery_target_timeline` is `current`, the timeline that step 3 checked.

Without `--at`, omit the target and recover everything available. Then also check that recovery got as far as the newest segment in the listing, because Postgres takes a segment that vanished in between for the end of the archive.

With `--at`, Postgres needs to see a commit after the target. If the database was idle from the target to the end of the archive, the restore fails loudly and says that `--latest` gives the same data.

**The exit-code trap.** Postgres reads an ordinary nonzero exit from `restore_command` as “no more WAL”. A network failure would then end recovery early and silently lose data. `akuda-wal fetch` must separate the two cases:

| WAL-G result | Wrapper exit | Effect |
| --- | --- | --- |
| Success | 0 | Continue |
| 74, file not in archive | 1 | Normal end of recovery |
| Anything else, after 5 retries in 63 seconds | 255 | Recovery aborts, nothing is promoted |

The retries last longer than the 30 seconds that virtax can wait before it restarts a gateway, so a restore survives that.

Postgres documents that shell-level failures such as “command not found” abort recovery. Exit 255 does the same on Postgres 17.12 in a local check, while exit 1 promotes. F7 on virtax showed the same in a full restore.

### Drill

A drill is a restore that owns nothing. It gets read access only, runs on an isolated network, sets `archive_command` to `/bin/true`, runs the same checks, records the timings and deletes itself. It uses the same code path as a real restore, so a passing drill means something. It takes no backup, opens no port and does not touch the database record.

It needs the recovery kit, `--kit`, because the encryption key is nowhere else that the CLI can read. That also proves that the kit works. The result, passed or failed, goes to `drills/` in the bucket.

## Components and CLI

### Gateway

The gateway is the only component that holds bucket keys. Every request follows the same path: source address, `WhoIs`, machine record, policy decision, re-sign, stream. It fails closed: if any lookup fails, the request is refused.

| Request | Owner | Read grant | Anyone else |
| --- | --- | --- | --- |
| `GET /whoami` | own identity | own identity | own identity, no role |
| `GET`, `HEAD` in the lineage | allow | allow | 403 |
| `LIST` with a prefix inside the lineage | allow | allow | 403 |
| `PUT`, `POST`, multipart upload | allow, once per object | 403 | 403 |
| Abort own multipart upload | allow | 403 | 403 |
| `DELETE` object | 403 | 403 | 403 |
| Copy object, or any path outside `lineages/<id>/walg/` | 403 | 403 | 403 |

Rules for the implementation:

- Clean and decode the path once, then reject `..`, double slashes and encoded slashes before the policy check.
- Call `WhoIs` on every request. Cache ownership by machine ID, never by IP address, because addresses get reused.
- Cache positive ownership only. It never changes, so it cannot go stale.
- Drop all incoming `Authorization` and `x-amz-security-token` headers before re-signing.
- Write once: send `If-None-Match: *` with every `PutObject` and `CompleteMultipartUpload`, whatever the caller sent. R2 [evaluates it atomically](https://developers.cloudflare.com/r2/api/s3/api/) on both. An upload to an object that exists gets 412.
- Stream bodies. Never hold a whole upload in memory.
- Log machine ID, lineage, action, decision and bytes as JSON. Never log keys.
- Expose Prometheus metrics: requests by decision, bytes, R2 latency, and refused writes by machine. Bind them to the worker’s loopback address only.

Deletes and overwrites are refused to every VM, so a compromised database cannot erase its own backups. Only the CLI prunes, using the operator’s credentials.

### Guest service

It implements `virtax.init.Guest` (`Configure`, `Hook`) and adds its own `akuda.v1.Guest`. virtax passes the bytes of `vx machine call` through, so the messages of `akuda.v1.Guest` are JSON, and no protos need to be copied:

| Method | Returns or does |
| --- | --- |
| `Status` | role, lineage, last archived segment and time, last base backup, disk free |
| `BackupNow` | runs `wal-g backup-push` |
| `Checkpoint` | runs `CHECKPOINT` with a deadline |

It starts a base backup every 6 hours by default and connects to Postgres over the local socket. Only one backup runs at a time. `backup_every` in the service's config changes the interval: `vx machine services MACHINE akuda-guest --config 'akuda-guest={...}'`.

What virtax 0.1.23 does with it:

- The service runs as root and sees the machine from outside: process 1 is virtax's init and not the machine's command. It finds the encryption key in the environment of the machine's command, because everyone who can see the machine can see a service's config.
- `vx` accepts a config that the service refuses, with exit code 0.
- If a service is taken off and given back at once, its old process goes on running.
- `vx machine call` has exit code 7 both for a service that is not there and for one that does not answer yet.

### CLI

| Command | Purpose |
| --- | --- |
| `akuda create shop --disk 20G --from CIDR` | New database and recovery kit |
| `akuda status shop` | Protection state, recovery window, seconds of data at risk |
| `akuda backup shop` | Base backup now |
| `akuda fork shop --name shop-test --from CIDR` | Safe writable copy |
| `akuda restore shop --at "2026-12-30T14:32:07+01:00" --from CIDR --kit shop.recovery.json` | Rebuild at a time. `--replace` stops an original on this server |
| `akuda restore shop --latest --from CIDR --kit shop.recovery.json` | Rebuild as recent as possible |
| `akuda drill shop --kit shop.recovery.json` | Test restore, then clean up |
| `akuda prune shop --keep 7` | Not built yet. Delete old backups, dry run unless `--yes` |
| `akuda doctor` | Not built yet. Check virtax, services, bucket and clock |

Every command supports `--json`. Exit codes follow `vx`: 0 success, 2 bad input, 3 not found, 4 not allowed now, 7 unavailable. Akuda adds 1 for any other failure, 10 for “restored, but the check found something wrong” and 11 for “the archive ends before the target”.

`status` also warns, without changing the state, if less than 20% of the data disk is free, if the last backup failed, or if the guest service does not answer.

`status` prints one of three states: `PROTECTED`, `UNPROTECTED` (no complete base backup in this lineage) or `LAGGING` (oldest unarchived write is over 60 seconds old).

Create, fork and drill record what they make locally. A rerun after a crash resumes (create) or cleans up (fork, drill). `vx` exit code 7 means a change may have happened, so check by name before retrying.

## Stretch: disk engine and zero-loss mode

Start these only when restore works every time and F1 to F10 pass. Cut them first if time runs short.

### Disk engine

It backs up any other VM, such as the web app that uses the database. It restores to the last backup, not to any second.

1. Capture a point and copy its disks.
2. Attach the copies to a helper VM as `--block NAME=DISK` with no mount path. Find each one by its name in `/sys/block/vd*/serial`: an `oci` machine has no `/dev/disk/by-id`.
3. Read in 4 MiB chunks. Hash each with keyed BLAKE3, compress with zstd, encrypt, and upload only chunks the bucket lacks.
4. Write a manifest last, listing each disk’s size and chunk order. A backup without a manifest does not exist.
5. To restore, create disks of the same size, write every chunk including zeros, flush, and boot a machine from the rebuilt disk.

The new disks arrive formatted as ext4, so zero chunks must be written, not skipped. Memory is not included, and the VM boots as if after a power cut. Each backup reads the whole disk, even when little changed.

An app restored this way can be older than its database. That is safe only when the app keeps its important data in Postgres.

### Zero-loss mode

Designed and built in [Phase 11](#phase-11-zero-loss-mode).

## Phase 7: fewer limits

Built on the branch `next`. Each part has its design here first, then tests that fail on the build before it, and then the recorded result in `evidence/phase-7/`.

### TLS

**Facts.** libpq checks the certificate's chain with `sslmode=verify-ca`, and also the name or IP address with `verify-full` ([libpq](https://www.postgresql.org/docs/17/libpq-ssl.html)). `ssl`, `ssl_cert_file` and `ssl_key_file` can change with a reload ([Postgres](https://www.postgresql.org/docs/17/runtime-config-connection.html#RUNTIME-CONFIG-CONNECTION-SSL)). `hostssl` and `hostnossl` in `pg_hba.conf` tell encrypted connections from others.

**Who signs.** Each database has a certificate authority of its own, which signs nothing else. Its private key is in the recovery kit, next to the encryption key, and never enters a machine. So a restore, on any server, makes a certificate that clients accept with the root certificate they have. A kit from before this has no such key. Then it is derived from the encryption key: that works with old kits, but whoever has the encryption key can sign too.

**The server's key** is made inside the machine and never leaves it. `akuda` asks for a signing request, signs it for the address in the connection line, and gives the certificate back:

1. `akuda-wal tls-request` in the machine makes a key and prints a request. Only its public key is used. The names come from `akuda`, not from the machine.
2. `akuda` reserves the public port, so that it knows the address, and signs.
3. `akuda-wal tls-install` puts key and certificate into one file, switches TLS on, reloads Postgres and returns once a new connection gets the new certificate.
4. Only then does the port lead to the machine.

The file is on the data disk but outside `PGDATA`, so it survives a restart and is in no base backup. Until it is there, Postgres has no TLS and refuses every connection from the network.

**A fork** wakes with its parent's key in memory and on its disk. Before its port opens, it gets a key of its own and a certificate from an authority that is made for this fork and thrown away. A client of the parent therefore does not accept the fork, nor the other way round. What stays true: a fork can read its parent's memory, the server key included, so code that takes over a fork could pose as the parent to someone whose traffic it can redirect.

**The connection line** ends in `?sslmode=verify-full&sslrootcert=NAME.crt`. `create`, `fork` and `restore` write that root certificate. It is no secret.

**Not covered:** certificates last 10 years, and there is no command to renew one. Traffic between a machine and the gateway stays inside the server and is not TLS. WAL-G encrypts the data in it before.

| Test (`test/virtax/tls.sh`, client on a second server) | Must happen |
| --- | --- |
| `psql` with the printed connection line | connects, with TLS |
| `sslmode=disable`, with the right password | refused |
| another database's root certificate | the client refuses |
| the right root, but an address that is not in the certificate | the client refuses |
| the database's root against its fork | the client refuses |
| a packet capture of a known text, on the client's server | the text is in no packet. The same capture finds it on the build before |
| a restore, and a restart of the machine | the same root certificate still works |

### Backups you can rely on

**Facts.** An R2 bucket lock rule covers a prefix for a time. Until an object is old enough, deleting or overwriting it answers 409 `ObjectLockedByBucketPolicy`, also when the write has `If-None-Match: *`. New objects can still be added. Only a token that may administer buckets can change a rule, and a token for objects cannot even read it ([bucket locks](https://developers.cloudflare.com/r2/buckets/bucket-locks/), and tried on a real bucket).

**What must stay changeable.** The lock rule is for the prefix `akuda/v1/lineages/`, where everything is written once. It must last at least as long as the restore window and one backup interval: 8 days for 7.

| Objects | Changed when | Locked |
| --- | --- | --- |
| `lineages/<id>/walg/`, `meta.json`, `current.json` | never. `prune` deletes old `walg/` objects once their lock has ended | yes |
| `databases/<id>.json` | a restore makes another lineage current | no |
| `machines/<id>.json` | a fork or a drill is removed | no |
| `drills/<id>/` | never, but no restore needs it | no |

**What a stolen bucket key can still do.** It can change the records outside the lock and add forged objects inside it. So:

- `meta.json` also holds the database's name and size. `current.json` is a new object, written once when a lineage becomes current. Both are signed with a key derived from the encryption key, which is in the recovery kit and never in the bucket. A restore, a drill and `prune` read the database's history from the signed records. A changed, forged or missing `databases/<id>.json` is reported and not believed.
- A forged backup or WAL segment does not decrypt, but it can stand in the way of a restore. `restore --at TIME --stored-before TIME` leaves out whatever the bucket got after that time. R2 sets that time, not the writer.
- It can still stop new archiving, by taking the names of coming segments or, once the gateway has restarted, by removing the machine's record. `akuda status` then says LAGGING, and `akuda watch` alerts.

A database from before this has no signed records. Its record is used as it is, and Akuda says so.

`akuda lock-check` writes one small object under the prefix and tries to delete it, because the rule itself cannot be read with the key.

**The second copy.** The gateway can have a second bucket, with a key of its own. After each upload it copies the object there, and every hour and at its start it compares the two buckets and copies what is missing. It writes an object there only if there is none, never deletes, and copies a backup's last file only after the rest. Uploads do not wait for it, so the second copy is a little behind. `akuda status` says how much.

`--from-copy` lets `restore` and `drill` read from the second bucket. The new machine still gets no bucket key: its record says that its reads go to the second bucket, and the gateway sends them there. A new lineage is always written to the first bucket. If that bucket is gone for good, set the gateway up with the second one as its first.

**Watching.** `akuda watch NAME --kit FILE --alert COMMAND [--every 1m] [--drill-every 24h]` runs until it is stopped. The command gets a text on its input and `AKUDA_ALERT` in its environment: `not-protected`, `drill-failed` or `recovered`. An alert is repeated every hour while the reason lasts, and tried again if the command fails. A state that cannot be read counts as not protected. A bad state must be seen twice in a row, so that a gateway that restarts wakes nobody. The time of the last drill comes from the bucket, so a restart does not begin the interval again. It cannot alert when its own server is dead, so it should run on another one, or something else must watch the server.

**Pruning.** `akuda prune NAME --kit FILE --keep 7d` prints what it would delete, and deletes only with `--yes`.

1. For each lineage that was current within the window, it keeps the newest backup from which the start of the window can be restored, all later backups, and all WAL from that backup on. If no backup is that old, it keeps everything.
2. Of a lineage that was replaced before the window began, it deletes the backups and WAL, and keeps the two small records.
3. Before it deletes anything, it goes through every moment in the window at which a segment or backup was stored, and the latest state. Each that can be restored now must still be restorable without the objects on the list, or it stops.
4. It refuses while a restore or a drill may read the archive.
5. It deletes a backup's last file first, so that no half backup looks whole. An object that is still locked stays, together with all that is newer in that lineage.

`--copy` prunes the second bucket instead, by what that bucket itself holds. So losing the first bucket never empties the second.

| Test (`test/virtax/lock.sh` on one server, `test/virtax/copy.sh` on another, each with test buckets) | Must happen |
| --- | --- |
| delete and overwrite every locked object of a database with the real key | each is refused with 409, and the database restores |
| delete the database's record, or put a false one there, with the real key | restored from the signed records, and the change is named |
| add a forged backup and segment with the real key | `--stored-before` restores past them |
| delete everything of the database from the first bucket | `restore --from-copy` brings it back: no holes, and rows lost counted |
| a drill that must fail, and a database whose archiving stops | the alert command runs, once for each, and again after recovery |
| `prune` with backups older than the window | the old ones are gone, the start of the window and the latest state restore, and a time before it is refused |
| `prune` on a locked bucket | nothing is deleted, and it says so |

Both scripts pass on virtax and R2, and fail on the build before. What they found on the way:

- The gateway remembers a machine's ownership until it restarts, so a deleted record alone does not stop archiving at once.
- A database that is idle has nothing to recover to after its last commit. `--at` a later time then fails, and Akuda says so.
- `akuda status` believed the names in the bucket. A false object under the next segment's name hid that Postgres still held that segment, and an idle database could stay PROTECTED for as long as nobody wrote to it. Now every segment that Postgres has not handed over counts, whatever the bucket shows, and the alert comes within 90 seconds.
- Without the guest service, an upload that a fork inherited can hang for 10 minutes. It writes nothing.

## Failure tests and benchmarks

Each test is a script that builds its own database, breaks one thing, checks the result and cleans up. `make failure` runs all of them but F8 and F10, which need other servers. The benchmarks are in `test/bench`, and `RESULTS.md` has what they measured.

| Test | Break | Must happen |
| --- | --- | --- |
| F1 | Kill the uploader mid-segment | Postgres retries, and the archive has no gap |
| F2 | Fork a database under load | Fork’s archive attempt gets 403, parent’s archive is unchanged, fork’s WAL folder stops growing |
| F3 | Fork with the guest service disabled | Still 403. The gateway alone keeps the archive safe |
| F4 | Delete one WAL object | Restore stops at the continuity check and names the missing segment |
| F5 | Corrupt one WAL object | Restore aborts. No port is routed |
| F6 | Stop the gateway for 5 minutes under load | Database keeps accepting writes, then the archive catches up |
| F7 | Stop the gateway during `restore --latest` | Recovery aborts. It never promotes early |
| F8 | Delete the server | Full restore on a clean server |
| F9 | Ask for a time outside the window | Refused, with the valid window printed |
| F10 | Bring the old server back after a restore | It writes only to its old lineage. The new one is untouched |

**What the rehearsals showed** (`make local-failure`, without virtax, unless it says otherwise):

- **F10** (`test/failure/f10-rehearsal.sh`, on virtax but on one server): an old machine that comes back writes to its old lineage only. The real test, `test/failure/f10.sh`, cuts the power of a second server under load and brings the whole server back.
- **F1:** a kill has to come after bytes of the segment have arrived, or it only hits WAL-G’s check for an existing object. The gateway’s log shows which it was.
- **F5:** an object swapped for another segment’s object decrypts without an error, and Postgres takes it for the end of the WAL and starts. The restore still fails, because Akuda checks that recovery reached the newest archived segment. So the port may be routed only after that check.

**Unit tests:** every row of the gateway policy table, path tricks (`..`, `%2f`, double slashes), wrapper exit codes, and window calculation.

**How data loss is measured.** `tools/writer` runs outside the server. It inserts numbered rows one at a time and logs each number and time only after Postgres confirms the commit. After a restore, the verifier compares the log with the table:

- **Rows lost:** confirmed in the log, missing from the table.
- **Seconds lost:** newest confirmed row minus newest restored row.
- **Holes:** missing rows below the newest restored row. This must be zero.
- **After the target:** with `--at`, rows inserted after the target. This must be zero, and so must the rows lost before it.

Each row carries the database's own time, so the writer's clock does not matter. A row whose commit was not confirmed is tried again under the same number. If the writer reconnects to a database that no longer has the rows it confirmed, it stops, because writing on would hide the loss.

**Benchmarks**, each run at least three times with the median and worst case. The results are in `RESULTS.md`:

- Restore time for 1 GB and 5 GB
- Seconds of writes lost
- `pgbench` throughput with archiving on and off
- Fork time, from command to first query
- Storage used per hour at `archive_timeout` 10 seconds and 60 seconds

State the machine type, virtax version and Postgres version beside every number.

## Day-by-day plan

The project is alive if a database restores onto an empty server by the end of Dec 28, 2026. Everything after that makes it stronger.

**Dec 26, 2026 Prove the ground**

- [ ] Read vxpg’s README for S3 backup or point-in-time restore
- [x] Server up, virtax installed, T1 to T6 run and results written down

**Dec 27, 2026 Data leaves the server**

- [x] Postgres image and entrypoint (run from a boot disk, image not published yet)
- [x] Gateway with `WhoIs`, re-signing and the policy table
- [x] Base backup and WAL visible in R2

**Dec 28, 2026 Data comes back (go/no-go)**

- [x] `akuda-wal fetch` with correct exit codes
- [x] `restore --latest` and `restore --at` with nothing of the database left on the server (a clean second server is F8)
- [x] Writer and verifier

**Gate:** if restore does not work tonight, cut drills and all stretch work, and spend the next day on restore only.

**Dec 29, 2026 Ownership**

- [x] Lineages, conditional writes, recovery kit
- [x] `create` and `status` finished (the port is reached from another server, also over the internet)
- [x] F1, F4, F5, F6, F7, F9

**Dec 30, 2026 Forks**

- [x] Hooks, `fork`, `drill`
- [x] F2, F3
- [x] F10, on two servers

**Gate:** disk engine starts only if T6 passed and every test so far is green.

**Dec 31, 2026 Numbers**

- [x] F8 on a clean server
- [x] Benchmarks, `RESULTS.md`
- [ ] Disk engine, only if the gate opened
- [ ] Feature freeze tonight

**Jan 1, 2027 Explain it**

- [ ] README, architecture picture

**Jan 2, 2027 Check it**

- [ ] Follow your own README on a new server

## README

**README, in this order**

1. What it does, in plain words, with one real event and its measured numbers
2. What it has done so far, and the proof of the main claim, step by step with links to the recorded lines
3. How to check it without a server or keys
4. How it works, how fork safety works, and how it uses virtax and R2
5. Quick start that works on a clean server
6. The record, with the command that reproduces each test
7. Limits, and what is not proven or not built
8. What was built during the hackathon, and what is third-party (virtax, Postgres, WAL-G)

**Limits to state**

- Writes not yet archived are lost when the server dies. Give the measured number.
- A restored database is unprotected until its first new base backup finishes.
- A fork can read everything its parent held at that moment, including the encryption key.
- One server means downtime during a restore. This is recovery, not high availability.
- Programs inside a fork share the original’s in-memory random state.

## Phase 11: zero-loss mode

Optional, and off unless it is switched on. A second server confirms each commit before the client hears of it, and can take the database over. Nothing here is a result: those are in [RESULTS.md](../RESULTS.md) once they are recorded.

**Promise.** If the first server dies, no write that a client was told is saved is lost, and the second server answers within 15 seconds of `akuda takeover`.

**Facts.** With `synchronous_standby_names` set and `synchronous_commit = on`, a commit is reported only after the named standby has flushed its WAL. `pg_receivewal --synchronous` flushes as it receives and says so at once. It never applies WAL, so `remote_apply` would wait for ever ([pg_receivewal](https://www.postgresql.org/docs/17/app-pgreceivewal.html)). A commit whose wait is cancelled ends with a warning: it is saved on the first server and may not be on the second.

### The parts

| Part | Where | What it does |
| --- | --- | --- |
| Receiver | second server, a systemd service outside any machine | `pg_receivewal --synchronous`, over TLS, with a replication slot and the role `akuda_receiver`, which can do nothing else |
| Port for it | first server | a second port to the same machine, open only to the second server's address. The clients' port does not change |
| Standby | second server, a machine | made from the newest base backup in the bucket. Replays what the receiver has, and sleeps |
| Keeper | second server, a systemd service | wakes the standby, lets it catch up, puts it to sleep, and deletes WAL that it no longer needs. If the keeper dies, commits go on |
| Gateway | second server | hands received WAL to the standby and to no other machine. It knows it by the ID that virtax gives, as always |

### Where the setting lives

`synchronous_standby_names` is in a file on the data disk, but outside `PGDATA`. So it survives a restart and is in no base backup. In `postgresql.auto.conf` it would be: then every restore, drill and standby would come up waiting for a receiver that it does not have.

### On and off

1. `akuda zero-loss on shop --receiver ADDRESS --link FILE`, on the first server, makes the role, the slot and the port, and writes the link file for the second server. Then it waits.
2. `akuda standby shop --link FILE --kit KIT --from CIDR`, on the second server, starts the receiver and makes the standby.
3. Until the standby is finished, the receiver uses the name `akuda_receiver_preparing`, for which no commit ever waits. Then it starts again as `akuda_receiver`. The first command sees that, and that the receiver has all WAL. Only then does it make commits wait for it. If the time is up before that, nothing waits, and the same command goes on where it was.

`akuda zero-loss off shop` empties the setting first, which releases every waiting commit, and then removes the slot, the role and the port. `akuda standby shop --remove` takes the standby away. After a takeover it leaves the machine alone, because that is the database then.

Whether commits wait is noted in two places. The database's record in the bucket names the lineage only after they begin to wait, and loses it before they are released. So a second server that was away when the mode was switched off still finds out, and `takeover` refuses unless `--accept-loss` is given. A comment on the receiver's role says the same in the WAL itself, and a takeover warns if it is missing there.

### Sleeping

Measured by hand on virtax 0.1.27 ([`pool.txt`](../evidence/phase-11/pool.txt), [`wakes.txt`](../evidence/phase-11/wakes.txt)): 100 hibernations of a Postgres machine that wrote to both its disks took 25.8 GiB of the pool, about 0.26 GiB each. Stopping the machine did not give that back, only removing its disks did. 1,000 sleeps and wakes of a machine with a read-only root all worked. So a standby that woke every five minutes would fill a 60 GiB pool in a day.

* It wakes every 6 hours, or once 8 WAL segments wait, because a takeover replays those first. It was 64 until a test cut the power after a long sleep: about 30 segments took some 9 s to replay, and the first new write came 19.3 s after the cut ([`alarms-64-segments.txt`](../evidence/phase-11/earlier/alarms-64-segments.txt)).
* It sleeps again when it has caught up and its last sleep began four hours ago or more. A busy database therefore keeps its standby awake, and it sleeps at most 6 times a day. At 0.26 GiB each that is about 1.6 GiB of the pool a day at most.
* With less than 35% of the pool free it does not sleep any more, and stays awake. `akuda standby --remove`, and making it again, gives the space back.
* `status` and `watch` warn when the pool or the free memory gets low, when the standby is behind, and when a wake failed.

WAL is deleted only below the segment that the standby would begin with after a crash: that of its last restartpoint, which the keeper asks for before each sleep.

### Takeover

`akuda takeover shop`, on the second server. Each step can be done again, so the command can be killed anywhere and run again.

0. **Check**, before anything changes: the standby was finished, the bucket answers, and no other server has taken the database over.
1. **Fence.** Kill the receiver. Write the fence file and flush it and its folder. Kill the receiver again, in case systemd has started it in between. Take the lock that the receiver holds for as long as it lives. The receiver takes that lock first, then looks for the fence, and only then runs `pg_receivewal`. So once `takeover` has the lock, the old primary can never get another confirmation, also after a reboot. If the lock does not come, `takeover` stops here.
2. **Wake** the standby, or start it if it has ended. A standby that is on its way to sleep cannot be woken before it sleeps. That takes 6 to 17 seconds, and after a power cut in the middle of it virtax never finishes it. So `takeover` stops it by force, which takes a second, and starts it, and Postgres recovers as after a crash. It waited at first, and a power cut at that moment then took [18.3 s](../evidence/phase-11/earlier/auto-falling-18-seconds.txt). The keeper does the same after 2 minutes.
3. **Replay.** Only now does the gateway also hand out the last, partial segment. The standby must reach the end of what was received. After that point the received file must hold no complete record. If it does, `takeover` refuses.
4. **Promote**, and give the machine a lineage of its own, as a restore does. Its machine record has named that lineage since it was made, so only the lineage's own record and the database's record are written now.
5. **Open the port** and print the connection line. The first base backup follows. Until it is done, `status` says UNPROTECTED.

If the receiver's disk was full, its last file can be shorter than a segment. The receiver gives a file its full length before it writes to it, so nothing in such a file was confirmed, and it is removed.

The standby never takes WAL from the bucket that is newer than the first segment of the receiver. The old primary can still archive commits there that nobody confirmed.

**Why two servers cannot both confirm.** The old primary confirms only with the receiver, and that is fenced before the new one takes its first write. This does not depend on whether the old primary is really dead.

### Takeover by itself

Optional, and off unless `akuda takeover shop --auto on` is run on the second server. It then starts a service of its own, which does the same takeover once the first server is gone. `--auto off` ends it.

1. **What it watches** is the first server, not its Postgres. It sends a ping four times a second. After one second without an answer it also tries a connection to the receiver's port. Any answer counts, a refused connection too. So a restart of Postgres, or a server that is too busy for its database, is not a lost server.
2. **When it decides.** After 6 seconds without any answer, and only if at least three quarters of the pings in that time were really sent. A second server that was itself held up therefore does not take its own pause for the other's silence. After its own start it has never heard the first server yet, and then waits 3 minutes: both may have lost their power, and the first one gets time to start. After 2 seconds without an answer it already gets its standby ready, which changes nothing for the first server.
3. **What it does.** First every check that `akuda takeover` makes, then one more look at the first server, then the fence, and then the rest. It never uses `--accept-loss`. Until the fence is written, an answer of the first server stops it. After that it goes on, also after a kill or a restart of the second server.

**A wrong guess** is possible, because a second server cannot tell a dead server from a lost network. It costs a switch: the first server's writes stop, and clients go on with the second. It cannot cost a confirmed write, because the fence comes first here too, and this does not depend on the guess.

**What it does not do.** It does not act on a Postgres that hangs while its server answers. A planned restart of the first server takes longer than 6 seconds, so switch it off before. It works once: the new database has no standby until one is made.

### The connection line

It names both servers, with `target_session_attrs=read-write`, so a client takes the one that accepts writes. Both certificates come from the database's own authority, so one root certificate is enough for `verify-full`. A server that comes back after a takeover finds in the bucket that its lineage is no longer the current one, and then takes only read-only sessions. Its commits would wait for ever in any case.

### Forks

A fork wakes with the open replication connection, the slot and the setting. It has another address, so the receiver's connection does not lead to it, and it cannot reach the receiver. Its commits therefore wait. The guest service sees that the machine is a copy, and then removes the setting, ends the inherited connection and drops the slot. Without the guest service the commits go on waiting, and `akuda fork` says so.

### Limits that stay

* Writes are slower, and they stop when the second server or its receiver is down.
* A client can switch `synchronous_commit` off for itself. Its commits are then not covered.
* A cancelled commit can be saved on the first server without being on the second one.
* After a restart, the old server can show writes that were never confirmed.
* The second server holds the WAL and the recovery kit's key, and can read the data.
* If both servers are lost at once, the bucket is left, with seconds lost.

### What was tried by hand first

[`byhand.sh`](../test/zero-loss/byhand.sh) does the receiver, the standby and a takeover with plain commands. [`pool.sh`](../test/zero-loss/pool.sh) and [`wakes.sh`](../test/zero-loss/wakes.sh) measure what sleeping costs. The mode is built only if a woken standby confirms a write within 15 seconds.
