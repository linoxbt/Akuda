# Akuda

[![ci](https://github.com/linoxbt/Akuda/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/linoxbt/Akuda/actions/workflows/ci.yml)

**Lose the server. Keep the database.**

Your Postgres server dies. One command brings the database back, normally with only seconds lost, or at any second you choose. A copy of it can never damage its backups.

```bash
akuda restore shop --latest --kit shop.recovery.json --from 203.0.113.7/32
```

Akuda is self-hosted managed Postgres on [virtax](https://docs.virtax.dev), for people who run a database on a server of their own. It sends every change, encrypted, to your own Cloudflare R2 bucket.

**[Watch it, 2:35](https://youtu.be/9uapHNQnhT4)** (recorded before TLS was added) · **[Website and guide](https://akuda-postgres.netlify.app)** · **[Every test result](evidence/README.md)** · **[Benchmarks](RESULTS.md)** · **[Design](docs/SPEC.md)**

![The recorded output of F8: the server is deleted, and the database is back on a new one with 0.60 s lost and 0 holes](docs/recovery.svg)

*30 December 2026: Google Cloud deleted a server, disk and all, while a client was writing to its database. A new, empty server had the database back, checked, 289 seconds after we ordered it.*

## In numbers

| | |
| --- | --- |
| Failure tests passed, on real virtax servers and a real R2 bucket | **10 of 10** |
| Writes lost when a database dies while small rows are written | **0.6 to 7.6 s**, in 14 recorded runs |
| Writes lost when a server is deleted in the middle of a 5 GB import | **69 s**. [Archiving falls behind a bulk load](RESULTS.md#the-slow-results) |
| Rows lost when restoring to a chosen second | **0** |
| Holes in restored data | **0**, in every restore we checked |
| Writes by a fork that reached its parent's backups | **0** |
| From no server at all to a checked database | **289 s**, installation included |
| Time to restore 1 GB, and 5 GB | **55 s**, and **2 min 30 s**, [measured on an earlier build](RESULTS.md) |
| What archiving costs | about **6%** of `pgbench` throughput |

## The hard part: a copy that believes it is the original

virtax can fork a running machine, memory included. That is wonderful for testing on real data, and dangerous for a database. The copy wakes up with the original's settings, encryption key and running programs, and goes on archiving into the **original's** backup history. One wrong file there can ruin the restore that you need most.

The copy cannot be asked to behave, because it does not know that it is a copy. So Akuda never asks it:

1. **virtax says who is calling.** Machines hold no bucket key. They reach the bucket only through Akuda's gateway, which asks virtax for the caller's machine ID on every request. A fork has a new ID, even for a program that was running when it was copied.
2. **Every archive has one owner.** Two records in the bucket must agree that this machine owns this archive. Machines cannot change them.
3. **Nothing is ever overwritten.** Every upload says "only if this does not exist yet", also for the owner.
4. **When in doubt, the answer is no.** If the gateway cannot find out who is calling, it refuses.

The fork gets [`403 Forbidden`](evidence/phase-9/f2.txt#L67), even with its parent's identity and key. It is just as harmless [with Akuda's own guest service switched off](evidence/phase-9/f3.txt#L87). The same rule stops [an old server that comes back](evidence/phase-9/f10.txt#L72) after its database was restored elsewhere.

![The recorded output of F2: the fork's writes are refused with 403, and its parent is restored with 0 rows lost](docs/fork.svg)

## What is new

Postgres archives its log, WAL-G packs it and R2 keeps it. Those parts are well known. New here is what joins them:

- **The platform decides who may write a backup.** virtax's own word for which machine is calling takes the place of a password or key, which a copied machine would have too.
- **A fork of a live database that you can really use.** It has the data, a password and a port of its own, and no way to write to the original's archive.
- **No database machine ever holds the bucket's key**, so somebody who takes one over cannot delete its backups.
- **A restore that has to prove itself.** Every table and index is checked and a new backup is taken before the first client can connect.

**All of the code here was written during the hackathon, in December 2026.** It uses virtax, Postgres, WAL-G and the libraries in [go.mod](go.mod).

## Quick start

You need a server with Ubuntu 26.04, `/dev/kvm`, 4 CPUs, 16 GB of memory and a 100 GB disk, and an R2 bucket with a key limited to it. On the server, one line installs virtax and Akuda. It asks for the bucket and its key, and goes on where it stopped if you run it again:

```bash
curl -fsSL https://raw.githubusercontent.com/linoxbt/Akuda/main/install.sh | bash
```

It needs a user with passwordless `sudo`, and stops if virtax is there already. [install.sh](install.sh) is short enough to read first, and [the same steps by hand](docs/INSTALL.md) are four blocks to paste. Then:

```bash
akuda create shop --from 203.0.113.7/32                   # who may connect
akuda status shop                                         # PROTECTED, and how many seconds are at risk
akuda fork shop --name shop-test --from 203.0.113.7/32    # a running copy to try things on
akuda drill shop --kit shop.recovery.json                 # a rehearsed restore that removes itself
```

**Copy `shop.recovery.json` off the server.** It holds the only key to the backups. When the server is gone, set up another one, copy the kit there, and restore one way or the other:

```bash
akuda restore shop --latest --from 203.0.113.7/32 --kit shop.recovery.json
akuda restore shop --at "2026-12-30T14:32:07+01:00" --from 203.0.113.7/32 --kit shop.recovery.json
```

**[All commands](docs/COMMANDS.md)** · **[Before it holds data that matters](docs/INSTALL.md)**: lock the backups, keep a second copy, get alerts · **[Problems and fixes](https://akuda-postgres.netlify.app/guide)**

## For AI agents

`akuda mcp` gives an AI agent tools over [MCP](https://modelcontextprotocol.io), through your own SSH. No port is opened, and the agent gets no key. With Claude Code, on your computer:

```bash
claude mcp add akuda -- ssh USER@SERVER akuda mcp
```

| The agent can | |
| --- | --- |
| List the databases, see how safe each one is, plan a restore, take a backup, rehearse a restore | Always |
| Make a fork to try something on | Only with `--allow-fork` |
| Restore a database | Only with `--allow-restore`, and never over one that runs |
| Delete a database or a backup, stop a machine, read a key or a password | **Never. There is no tool for it** |

So an agent can try a risky migration on a fork of the real data, and cannot reach the backups from there.

## How it works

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

- **Every change leaves the server.** Postgres hands over its log at least every 10 seconds. It is encrypted inside the machine, and the gateway stores it.
- **A restore proves itself before anybody can connect.** It checks that no piece is missing, builds a new machine, replays the log and checks every table and index. It takes a first new backup, and only then points the database's record to the new archive and opens the port. Until then the record is untouched, so a restore that fails can be tried again.
- **A restore gets an archive of its own.** The old one stays as it was, so you can go back again, to another second.
- **A stolen bucket key is not the end.** With a bucket lock, [it could not delete or overwrite a stored backup](evidence/phase-9/lock.txt), and false records were not believed.

## How virtax is used

| virtax feature | What Akuda does with it | Where |
| --- | --- | --- |
| **Machines** | Each database has one of its own, with no internet access | [internal/vx](internal/vx) |
| **Host service** | The gateway. It asks virtax which machine is calling, so there is no password to steal | [internal/gateway](internal/gateway), [internal/identity](internal/identity) |
| **Points** | A fork starts from one: the memory and disks of the running database | [internal/fork](internal/fork) |
| **Guest service** | Takes the scheduled backups, with hooks before a capture and after a fork wakes | [cmd/akuda-guest](cmd/akuda-guest) |
| **Networks** | Each database, fork and restore gets a closed one of its own | [internal/vx](internal/vx) |
| **Disks** | A boot disk copied from one Postgres disk, and a separate data disk | [deploy/postgres-disk.sh](deploy/postgres-disk.sh) |

## Check it yourself

**In four clicks.** Every link is a line of a recording, with its command, commit and exit code:

1. [The server is deleted](evidence/phase-9/f8-part-1.txt#L80) under a writing client, with its disk.
2. [A new server from the stock image](evidence/phase-9/f8-part-2.txt#L31), with nothing installed. The lines after it are our own setup steps and what they printed.
3. [The verdict](evidence/phase-9/f8-part-2.txt#L353): every restored row compared with the client's own log, so Akuda does not mark its own work.
4. [A fork tries to write to its parent's backups](evidence/phase-9/f2.txt#L62), with its parent's identity and key.

**On your computer**, without a server or keys, with Go 1.27, a C compiler and Python 3:

```bash
git clone https://github.com/linoxbt/Akuda.git && cd Akuda
make verify      # builds every program and runs the unit tests with the race detector
make evidence    # checks every recording, and that this README shows its numbers
```

**On a server of your own:** [run every test](docs/TESTS.md).

## Tested by breaking it

| | What we break | What happens |
| --- | --- | --- |
| [F1](evidence/phase-9/f1.txt) | The uploader is killed half way | It is sent again, and every row is restored |
| [F2](evidence/phase-9/f2.txt) | A database is forked under load | The fork gets 403, and 0 rows of its parent are lost |
| [F3](evidence/phase-9/f3.txt) | The same, without the guest service | The parent is just as safe |
| [F4](evidence/phase-9/f4.txt) | A piece of the log is missing from the bucket | The restore stops and names it |
| [F5](evidence/phase-9/f5.txt) | A piece of the log is corrupted | The restore fails, and no port leads to it |
| [F6](evidence/phase-9/f6.txt) | The gateway is away for 5 minutes | 15,580 of 15,580 rows restored |
| [F7](evidence/phase-9/f7.txt) | The gateway stops during a restore | Nothing is promoted early |
| F8 | The server is deleted for good | [The loss](evidence/phase-9/f8-part-1.txt), and [the recovery](evidence/phase-9/f8-part-2.txt) on a new one |
| [F9](evidence/phase-9/f9.txt) | A time outside the window is asked for | Refused, with the times that are possible |
| [F10](evidence/phase-9/f10.txt) | A server loses its power, and comes back after the restore | It writes only to its old archive |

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

**What went wrong is in there too.** These tests found four faults in Akuda, now fixed. In one, a false object in the bucket hid a write that was not saved yet, and `akuda status` said PROTECTED. Forking a busy database once held up a commit for [40.6 s](evidence/phase-7/earlier/f3-40-seconds.txt#L37), because Postgres wrote everything twice. After the fix the longest was [2.5 s](evidence/phase-7/f2-with-f3-3.txt). [Every failed run](evidence/README.md#runs-that-failed) is kept.

## Limits

- **The last seconds are lost.** What was not in the bucket when the server died is gone. During a large import that is more than a minute.
- **It is recovery, not high availability.** The database is down until the restore ends.
- **Lose the kit and the server, and the backups are unreadable.** Nobody can make the key again.
- **Akuda sees only its own server.** If the original still runs on another one, stop it there yourself.
- **A fork can read what its parent held**, its encryption key and passwords included. It cannot write to the backups, but give it only to people who may see the data.
- **Without a bucket lock, whoever runs the server can delete the backups.** Akuda does not set the lock for you, and `akuda lock-check` says whether there is one.
- **A full virtax storage pool stops Postgres without an error**, and Akuda does not watch it.
- **GitHub's checks run nothing on virtax.** What this page claims rests on the recorded runs, all on Google Cloud `n2-standard-4` servers with virtax 0.1.23, with databases up to 5 GB.

**[All limits](docs/LIMITS.md)**, what is not proven yet and what is not built.

## What is in the code

Go 1.27, one module. virtax runs the machines, Postgres 17.12 is the database, [WAL-G](https://github.com/wal-g/wal-g) 3.0.10 packs and encrypts the backups, and Cloudflare R2 stores them.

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
