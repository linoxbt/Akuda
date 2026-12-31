# Akuda

[![ci](https://github.com/linoxbt/Akuda/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/linoxbt/Akuda/actions/workflows/ci.yml)

**Lose the server. Keep the database.**

Your Postgres server dies. Akuda brings the database back in one of two ways, and you choose:

- **With a second server, it takes over by itself.** In 58 power cuts, **0 of 49,824 confirmed writes were lost**, and nobody typed a command in 33 of them. This is [the zero-loss mode](#the-zero-loss-mode-a-second-server-that-confirms), and it is off until you switch it on.
- **With one server, one command rebuilds it** from your own Cloudflare R2 bucket, normally with only seconds lost, or at any second you choose:

```bash
akuda restore shop --latest --kit shop.recovery.json --from 203.0.113.7/32
```

And a copy of the database can never damage its backups. That is harder than it sounds on [virtax](https://docs.virtax.dev), which can copy a running machine, memory and keys included: [the hard part](#the-hard-part-a-copy-that-believes-it-is-the-original).

Akuda is self-hosted managed Postgres on virtax, for people who run a database on servers of their own.

**[Watch the takeover, 2:16](https://youtu.be/Zosa_yR2fgU)** · **[Watch a deleted server come back, 2:35](https://youtu.be/9uapHNQnhT4)** (an earlier build) · **[Website and guide](https://akuda-postgres.netlify.app)** · **[Every test result](evidence/README.md)** · **[Benchmarks](RESULTS.md)** · **[Design](docs/SPEC.md)**

![The recorded output of F11: the power of the first server is cut 13 times, the second server takes over without a command, and 0 of 6958 confirmed writes are lost](docs/takeover.svg)

*31 December 2026: we cut the first server's power while a client was writing. [The whole recording](evidence/phase-11/auto-cuts-1.txt), and [what this mode costs](RESULTS.md#what-the-zero-loss-mode-costs).*

**On this page:** [Scorecard](#scorecard) · [The proof](#the-proof-a-deleted-server-and-its-database-on-a-new-one) · [The problem](#the-problem) · [The hard part](#the-hard-part-a-copy-that-believes-it-is-the-original) · [What Akuda joins together](#what-akuda-joins-together) · [Who it is for](#who-it-is-for) · [Quick start](#quick-start) · [For AI agents](#for-ai-agents) · [Commands](#commands) · [How it works](#how-it-works) · [Zero-loss mode](#the-zero-loss-mode-a-second-server-that-confirms) · [Failure tests](#tested-by-breaking-it) · [Benchmarks](#benchmarks) · [What went wrong](#what-went-wrong-and-what-we-did) · [Security](#who-can-do-what) · [Limits](#limits) · [Check it yourself](#check-it-yourself)

## Scorecard

**35 ✅ proven · 5 ⚠️ works, with a cost · 3 ❌ not there yet.** Failure tests: **20 of 20 passed**, on real virtax servers and a real R2 bucket. Every ✅ links to a recording with its command, commit and exit code.

| | What we want | What we got | Score | Proof |
| --- | --- | --- | --- | --- |
| Confirmed writes lost when the first server loses its power | 0 | **0 of 49,824**, in 58 power cuts, with 0 holes | ✅ | [by itself](evidence/phase-11/auto-cuts-1.txt#L61), [by command](evidence/phase-11/cuts-1.txt#L48) |
| From the power cut to the next confirmed write, and nobody types anything | Under 15 s | **9.8 s** in the middle and **12.2 s** at worst, in 25 cuts | ✅ | [1](evidence/phase-11/auto-cuts-1.txt), [2](evidence/phase-11/auto-cuts-2.txt) |
| Both servers run, and only the network between them is cut | They never both confirm | The first one confirmed **0 of 28** tries | ✅ | [wrong guess](evidence/phase-11/wrong-guess.txt#L55) |
| Writes by a fork that reach the original's backups | 0 | **0**, with the original's identity and key | ✅ | [F2](evidence/phase-11/f2.txt#L70) |
| The server is deleted, and the database is back on a new one | It works, by the written steps | **249 to 321 s** from no server to a checked database, in 6 passing runs | ✅ | [loss](evidence/phase-10/f8-part-1.txt), [recovery](evidence/phase-10/f8-part-2.txt) |
| Holes in restored data | 0 | **0** in 135 checked restores | ✅ | `make evidence` |
| One line sets up a clean server | It works as written | Ready in **173 s**, **208 s** and **245 s** | ✅ | [install](evidence/phase-10/install.txt), [newest F8](evidence/phase-11/f8-part-2.txt#L306), [F8 before](evidence/phase-10/f8-part-2.txt#L306) |
| What a commit costs | Little | **2.8 ms instead of 0.7**, and `pgbench` does **23% less** | ⚠️ | [price](evidence/phase-11/price.txt#L39) |
| Writes lost when the server dies in the middle of a 5 GB import | Under 15 s | **69 s.** The uploads fall behind | ⚠️ | [bulk load](evidence/phase-9/bulk-load.txt) |
| A warning when virtax's storage pool is full | A warning | Postgres stands still with no error | ❌ | [seen in a test](evidence/phase-8/earlier/wal-pushes-pool-full.txt) |

<details>
<summary><b>All 43 lines, each with its proof</b></summary>

| | What we want | What we got | Score | Proof |
| --- | --- | --- | --- | --- |
| **Getting the database back** | | | | |
| The server is deleted, and the database is back on a new one | It works, by the written steps | **249 to 321 s** from no server to a checked database, in 6 passing runs | ✅ | [loss](evidence/phase-10/f8-part-1.txt), [recovery](evidence/phase-10/f8-part-2.txt) |
| Writes lost when a database dies, with small rows | Under 15 s | **8.1 s at most**, in 23 recorded runs | ✅ | [newest F8](evidence/phase-11/f8-part-2.txt#L231), [the most](evidence/phase-10/earlier/agent-unclear-wording.txt#L158) |
| Rows lost when going back to a chosen second | 0 | **0** | ✅ | [restore](evidence/phase-11/phase2.txt), [F8](evidence/phase-10/f8-part-2.txt#L292) |
| Holes in restored data | 0 | **0** in 135 checked restores | ✅ | `make evidence` |
| Time to restore 1 GB | Under 5 minutes | **55 s**, and 2 min 30 s for 5 GB, on an earlier build | ✅ | [1 GB](evidence/phase-5/bench-1gb.txt), [5 GB](evidence/phase-5/bench-5gb.txt) |
| A piece of the log is missing or damaged | The restore stops | It stops, and nobody can connect to a bad copy | ✅ | [F4](evidence/phase-11/f4.txt), [F5](evidence/phase-11/f5.txt) |
| The gateway is away for 5 minutes | Nothing is lost | 15,633 of 15,633 rows restored | ✅ | [F6](evidence/phase-11/f6.txt) |
| Writes lost when the server dies in the middle of a 5 GB import | Under 15 s | **69 s.** The uploads fall behind | ⚠️ | [bulk load](evidence/phase-9/bulk-load.txt) |
| **Forks, and servers that come back** | | | | |
| Writes by a fork that reach the original's backups | 0 | **0**, with the original's identity and key | ✅ | [F2](evidence/phase-11/f2.txt#L70) |
| The same, with Akuda's guest service switched off | 0 | **0** | ✅ | [F3](evidence/phase-11/f3.txt#L81) |
| An old server comes back after the restore | It cannot touch the new archive | Refused with 403 | ✅ | [F10](evidence/phase-11/f10.txt#L83) |
| How long the original waits while it is forked | Not noticeable | **0.4 to 1.6 s** for the longest commit with one fork at a time, and **3.4 to 5.1 s** with two at once | ⚠️ | [one](evidence/phase-10/f3-alone-1.txt#L37), [two](evidence/phase-10/f2.txt#L34) |
| **With a second server: the zero-loss mode, an option** | | | | |
| Confirmed writes lost when the first server loses its power | 0 | **0 of 49,824**, in 58 power cuts, with 0 holes | ✅ | [by itself](evidence/phase-11/auto-cuts-1.txt#L61), [by command](evidence/phase-11/cuts-1.txt#L48) |
| From the power cut to the next confirmed write, and nobody types anything | Under 15 s | **9.8 s** in the middle and **12.2 s** at worst, in 25 cuts | ✅ | [1](evidence/phase-11/auto-cuts-1.txt), [2](evidence/phase-11/auto-cuts-2.txt) |
| The same after `akuda takeover` is typed | Under 15 s | **5.7 s** in the middle and **10.7 s** at worst, in 25 cuts | ✅ | [1](evidence/phase-11/cuts-1.txt), [2](evidence/phase-11/cuts-2.txt) |
| Google Cloud deletes the first server, once in the middle of a 5 GB load | 0 confirmed writes lost | **0** in 3 deletions, and all 2,950 MB that were confirmed are there | ✅ | [1](evidence/phase-11/deleted-rows.txt), [2](evidence/phase-11/deleted-rows-command.txt), [the load](evidence/phase-11/deleted-load.txt#L61) |
| Both servers run, and only the network between them is cut | They never both confirm | The first one confirmed **0 of 28** tries | ✅ | [wrong guess](evidence/phase-11/wrong-guess.txt#L55) |
| Postgres restarts, the network is away for 4 s, or the server is busy | No takeover | **None in 30 tries**, 10 of each | ✅ | [false alarms](evidence/phase-11/alarms.txt) |
| The takeover itself is killed, or its server is reset in the middle | Run it again, and it goes on | It did, in **24 of 24** tries | ✅ | [by command](evidence/phase-11/kills.txt), [by itself](evidence/phase-11/auto-kills.txt) |
| A database in this mode is forked | The fork takes nothing, and disturbs nothing | 40 forks: none of their data reached the second server, and none got a false "saved" | ✅ | [with the guest service](evidence/phase-11/forks-on.txt), [without](evidence/phase-11/forks-off.txt) |
| Both servers are deleted at once | The bucket is enough | Restored from it, **4.2 s lost**, 0 holes | ✅ | [both](evidence/phase-11/deleted-both.txt#L46) |
| What a commit costs | Little | **2.8 ms instead of 0.7**, and `pgbench` does **23% less** | ⚠️ | [price](evidence/phase-11/price.txt#L39) |
| The second server or its receiver is down | Writes go on | Writes **stop** until it is back or the mode is switched off. Nothing is confirmed falsely | ⚠️ | [receiver](evidence/phase-11/receiver.txt), [full disk](evidence/phase-11/disk.txt) |
| **Security** | | | | |
| The bucket's keys in a database's machine | Never | None found | ✅ | [keys](evidence/phase-4/phase1-again.txt) |
| A client runs programs, reads the key or writes into the archive | Refused | Refused, also in a fork and after a restore | ✅ | [client](evidence/phase-11/client.txt) |
| Connections without TLS, or with a false certificate | Refused | Refused. The recorded packets hold none of the text | ✅ | [TLS](evidence/phase-11/tls.txt) |
| Addresses that are not on the list | No answer | No answer | ✅ | [port](evidence/phase-11/port.txt), [internet](evidence/phase-7/internet.txt) |
| A stolen bucket key, with a bucket lock | Backups stay | Every delete and overwrite of a locked backup refused | ✅ | [lock](evidence/phase-11/lock.txt#L31) |
| Everything is deleted from the first bucket | The second one is enough | Restored, 3.1 s lost, 0 holes | ✅ | [copy](evidence/phase-11/copy.txt) |
| **Running it** | | | | |
| One line sets up a clean server | It works as written | Ready in **173 s**, **208 s** and **245 s** | ✅ | [install](evidence/phase-10/install.txt), [newest F8](evidence/phase-11/f8-part-2.txt#L306), [F8 before](evidence/phase-10/f8-part-2.txt#L306) |
| That line is stopped half way | Run it again, and it goes on | It does, after 3 times Ctrl-C and 2 cut connections | ✅ | [interruptions](evidence/phase-10/install-stopped.txt) |
| The same by hand, step by step | It works as written | Ready in **208 s** | ✅ | [by hand](evidence/phase-10/install-by-hand.txt) |
| The server restarts | Everything comes back by itself | The gateway and the database did, and archiving went on | ✅ | [reboot](evidence/phase-10/reboot.txt) |
| `create` is killed half way | It goes on | It goes on, after two `kill -9` | ✅ | [create](evidence/phase-11/create.txt) |
| Rehearse a restore, and leave nothing behind | It removes itself | It does, and it can only read | ✅ | [drill](evidence/phase-11/drill.txt) |
| A failed drill, or a stopped archive | Raises an alert | It does | ✅ | [alerts](evidence/phase-11/copy.txt) |
| What archiving costs | Little | About **6%** of `pgbench` throughput, on an earlier build | ✅ | [pgbench](evidence/phase-5/bench-pgbench.txt) |
| Tests on virtax on GitHub | Every test, with every change | Only F3, on branches, with an S3 server in place of R2. It passed 5 times in a row | ⚠️ | [f3.yml](.github/workflows/f3.yml) |
| **AI agents** | | | | |
| One sentence to an agent: check, back up, rehearse a restore | It does all three | It did, in 29 s | ✅ | [the agent](evidence/phase-10/agent-claude.txt) |
| An agent deletes something, replaces a running database or sees a key or password | Never | No tool for it, every try refused, and none in any answer | ✅ | [every tool](evidence/phase-10/agent.txt) |
| **Not there yet** | | | | |
| With one server: the database stays up when it dies | No downtime | It is down until the restore ends. [With a second one](#the-zero-loss-mode-a-second-server-that-confirms) it is seconds | ❌ | [limits](#limits) |
| A warning when virtax's storage pool is full | A warning | Postgres stands still with no error | ❌ | [seen in a test](evidence/phase-8/earlier/wal-pushes-pool-full.txt) |
| Databases over 5 GB, and servers other than Google Cloud | Tested | Not tested | ❌ | [limits](docs/LIMITS.md) |

</details>

The [full results page](evidence/README.md) has every test, every benchmark and every failed run.

## The proof: a deleted server, and its database on a new one

Google Cloud deleted a server, disk and all, while a client was writing to its database. A new, empty server, set up with one line, had the database back, checked, 321 seconds after we ordered it.

![The recorded output of F8: the server is deleted, and the database is back on a new one with 6.26 s lost and 0 holes](docs/recovery.svg)

Every step is a line in a recording. All times are UTC, on 30 December 2026.

| Step | When | Proof |
| --- | --- | --- |
| A database named `shop` is created, and its first backup is in the bucket | 12:04:14 | [create, status, fork, drill](evidence/phase-10/f8-part-1.txt#L18) |
| A client on another server writes to it all the time, and Google Cloud is told to delete the server and its disk | 12:05:18 | [the order](evidence/phase-10/f8-part-1.txt#L70) |
| The last write is confirmed. 10,645 rows are confirmed by now, and then nothing answers | 12:05:50 | [the last row](evidence/phase-10/f8-part-1.txt#L79) |
| A new server is ordered, with the stock Ubuntu image. It answers after 37 s | 12:06 | [what is on it](evidence/phase-10/f8-part-2.txt#L21) |
| The [one line](#quick-start) is pasted into its terminal. It is ready after 245 s | 12:11 | [all of the output](evidence/phase-10/f8-part-2.txt#L32) |
| `akuda restore shop --latest`: 6.26 s lost, 0 holes, and the database is protected again | 12:11:47 | [restore and check](evidence/phase-10/f8-part-2.txt#L208) |
| `akuda restore shop --at` a second in the middle of the writing: 0 rows lost, and none from after it | 12:12:12 | [the verdict](evidence/phase-10/f8-part-2.txt#L279) |

The client keeps its own log of every row that the database confirmed. The verifier compares that log with the restored database, so Akuda does not mark its own work.

It was not a lucky run. The same test on other builds:

| | 27 December | 28 December | 29 December | 30 December | 30 December, one line | 31 December, one line |
| --- | --- | --- | --- | --- | --- | --- |
| Writes lost | 1.45 s | 2.79 s | 2.86 s | 0.60 s | **6.26 s** | **6.55 s** |
| Holes | 0 | 0 | 0 | 0 | **0** | **0** |
| From no server to a checked database | 281 s | 249 s | 288 s | 289 s | **321 s** | **276 s** |
| virtax | 0.1.23 | 0.1.23 | 0.1.23 | 0.1.23 | **0.1.27** | **0.1.27** |
| Recording | [loss](evidence/phase-5/f8-part-1.txt), [recovery](evidence/phase-5/f8-part-2.txt) | [loss](evidence/phase-6/f8-part-1.txt), [recovery](evidence/phase-6/f8-part-2.txt) | [loss](evidence/phase-7/f8-part-1.txt), [recovery](evidence/phase-7/f8-part-2.txt) | [loss](evidence/phase-9/f8-part-1.txt), [recovery](evidence/phase-9/f8-part-2.txt) | [loss](evidence/phase-10/f8-part-1.txt), [recovery](evidence/phase-10/f8-part-2.txt) | [loss](evidence/phase-11/f8-part-1.txt), [recovery](evidence/phase-11/f8-part-2.txt) |

How much is lost depends on when in the 10 seconds between two uploads the server dies. The last four runs installed the branch that was about to be merged. Tries that a mistake in our test script spoiled are [listed too](evidence/README.md#runs-that-failed).

## The problem

You run Postgres on a server of your own, because of the price or because the data has to stay with you. Then three things can ruin your day:

- **The server dies, and the backup was on it**, or it was from last night.
- **Somebody deletes the wrong table.** Now you need the database as it was one second before that, not as it was this morning.
- **Nobody ever tried the restore.** You find out whether the backup works on the day you need it.

virtax adds a fourth. It can copy a running machine, memory included, and a copied database goes on writing into the original's backups.

## The hard part: a copy that believes it is the original

virtax can fork a running machine, memory included. That is wonderful for testing on real data, and dangerous for a database. The copy wakes up with the original's settings, encryption key and running programs, and goes on archiving into the **original's** backup history. One wrong file there can ruin the restore that you need most.

The copy cannot be asked to behave, because it does not know that it is a copy. So Akuda never asks it:

1. **virtax says who is calling.** Machines hold no bucket key. They reach the bucket only through Akuda's gateway, which asks virtax for the caller's machine ID on every request. A fork has a new ID, even for a program that was running when it was copied.
2. **Every archive has one owner.** Two records in the bucket must agree that this machine owns this archive. Machines cannot change them.
3. **Nothing is ever overwritten.** Every upload says "only if this does not exist yet", also for the owner.
4. **When in doubt, the answer is no.** If the gateway cannot find out who is calling, it refuses.

The fork gets [`403 Forbidden`](evidence/phase-11/f2.txt#L75), even with its parent's identity and key. It is just as harmless [with Akuda's own guest service switched off](evidence/phase-11/f3.txt#L88). The same rule stops [an old server that comes back](evidence/phase-11/f10.txt#L83) after its database was restored elsewhere.

![The recorded output of F2: the fork's writes are refused with 403, and its parent is restored with 0 rows lost](docs/fork.svg)

## What Akuda joins together

Postgres archives its log, WAL-G packs it and R2 keeps it. Those parts are well known. Keeping a fork away from the original's backups is not something that only Akuda does, either. This is what Akuda puts together, and each part has its recordings:

- **The platform decides who may write a backup.** virtax's own word for which machine is calling takes the place of a password or key, which a copied machine would have too.
- **A fork of a live database that you can really use.** It has the data, a password and a port of its own, and no way to write to the original's archive.
- **No database machine ever holds the bucket's key**, so somebody who takes one over cannot delete its backups.
- **A restore that has to prove itself.** Every table and index is checked and a new backup is taken before the first client can connect.

**All of the code here was written during the hackathon, in December 2026.** It uses virtax, Postgres, WAL-G and the libraries in [go.mod](go.mod).

## Who it is for

| Who | What they get |
| --- | --- |
| **Somebody who runs one or a few Postgres databases on their own server** (the main user) | One command to get the database back, a clear answer to how much is missing, and checks before anybody can connect |
| **A developer who needs real data to test on** | A running copy in 10 to 22 s, with its own password, that cannot hurt the original's backups |
| **Whoever has to say that the backups work** | `akuda drill`, which restores, checks and removes itself, and `akuda watch`, which does it every day and raises an alert |

**Who it is not for.** With one server, the last seconds are lost and the database is down until it is restored. If that is too much, use a second server and the [zero-loss mode](#the-zero-loss-mode-a-second-server-that-confirms). Akuda is not for programs other than Postgres.

## Quick start

You need a server with Ubuntu 26.04, `/dev/kvm`, 4 CPUs, 16 GB of memory and a 100 GB disk, and an R2 bucket with a key limited to it. On the server, one line installs virtax and Akuda. It asks for the bucket and its key, and goes on where it stopped if you run it again:

```bash
curl -fsSL https://raw.githubusercontent.com/linoxbt/Akuda/main/install.sh | bash
```

It took [173 s](evidence/phase-10/install.txt) and [245 s](evidence/phase-10/f8-part-2.txt#L306) on two new servers. It needs a user with passwordless `sudo`, and stops if virtax is there already. [install.sh](install.sh) is short enough to read first, and [the same steps by hand](docs/INSTALL.md) are four blocks to paste. Then:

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

**Tested on a real server, from another one.** [An AI agent](evidence/phase-10/agent-claude.txt) got one sentence, "Check my database shop, back it up, and rehearse a restore to prove that it can be brought back", and did it in 29 s. [Every tool](evidence/phase-10/agent.txt) was also called by a second client, which tried to delete, stop and replace things and was refused each time. When its connection was cut in the middle of a restore, the restore finished.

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
| `akuda mcp` | Tools for an AI agent, over MCP on standard input and output. `--allow-fork` and `--allow-restore` add those two. It has no tool that deletes, stops or shows a key |
| `akuda zero-loss on NAME --receiver ADDRESS` | Makes every commit wait until a second server has it too. `off` ends that and releases what waits. An option, see [the zero-loss mode](docs/INSTALL.md#the-zero-loss-mode) |
| `akuda standby NAME --link FILE --kit FILE` | On the second server: receives every change, and keeps a sleeping copy of the database. `--remove` takes it away |
| `akuda takeover NAME` | On the second server: shuts the first one out, and makes the copy the database. `--auto on` lets the second server do it by itself once the first one is gone |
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

**A restore gets an archive of its own.** The old one stays as it was, so you can go back again, to another second.

## The zero-loss mode: a second server that confirms

An option, and **off unless you switch it on**. Without it, nothing changes.

1. **Every commit waits for the second server.** A small receiver there writes each change to its disk and says so. Only then does your client hear that its write is saved.
2. **A copy of the database sleeps there**, as a hibernated virtax machine. It wakes now and then to catch up.
3. **The first server dies.** `akuda takeover shop` on the second one, or nothing at all with `--auto on`: the copy wakes, replays the last changes and is the database.
4. **Clients find it by themselves.** Their connection line names both servers.

The automatic takeover starts only when **nothing answers for the first server any more**. If the server lives and only its database has stopped, or a network device refuses connections in its place, type `akuda takeover`. [Why, and what it cost once](docs/LIMITS.md#the-zero-loss-mode).

**Why two servers can never both confirm a write.** A takeover first makes sure, on the disk, that the receiver never answers the first server again. Only then does the copy wake up. The first server cannot confirm anything without that answer, whether it is dead, cut off or only slow. So a wrong guess costs a switch, and never a confirmed write.

**And a fork?** It wakes up with the open connection to the receiver and the setting that makes commits wait. It still cannot use them, because virtax gives it an address of its own. So the receiver takes nothing from it, and its commits wait until Akuda's guest service tells it that it is a copy.

[How to switch it on](docs/INSTALL.md#the-zero-loss-mode) · [What it costs](RESULTS.md#what-the-zero-loss-mode-costs) · [Its limits](docs/LIMITS.md#the-zero-loss-mode)

## How virtax is used

| virtax feature | What Akuda does with it | Where |
| --- | --- | --- |
| **Machines** | Each database has one of its own, with no internet access | [internal/vx](internal/vx) |
| **Host service** | The gateway. It asks virtax which machine is calling, so there is no password to steal | [internal/gateway](internal/gateway), [internal/identity](internal/identity) |
| **Points** | A fork starts from one: the memory and disks of the running database | [internal/fork](internal/fork) |
| **Guest service** | Takes the scheduled backups, with hooks before a capture and after a fork wakes | [cmd/akuda-guest](cmd/akuda-guest) |
| **Hibernation** | The sleeping copy of the zero-loss mode. It takes no memory until it is needed | [internal/standby](internal/standby) |
| **Networks** | Each database, fork and restore gets a closed one of its own | [internal/vx](internal/vx) |
| **Disks** | A boot disk copied from one Postgres disk, and a separate data disk | [deploy/postgres-disk.sh](deploy/postgres-disk.sh) |

## How Cloudflare R2 is used

- **It is the only thing that has to survive.** Backups, WAL and the records of who owns what are all there, under `akuda/v1/`.
- **It holds nothing readable.** Backups and WAL are encrypted before they leave the database's machine. The key is in your kit and never in the bucket.
- **Nothing is written twice.** Every upload says "only if this does not exist yet", so a backup cannot be replaced, not even by its owner.
- **One key, in one place.** Use a key that is limited to one bucket. Only the gateway and the `akuda` command have it.

## Check it yourself

**In four clicks.** Every link is a line of a recording, with its command, commit and exit code:

1. [The server is deleted](evidence/phase-10/f8-part-1.txt#L70) under a writing client, with its disk.
2. [A new server from the stock image](evidence/phase-10/f8-part-2.txt#L21), with nothing installed. The lines after it are the one-line install and what it printed.
3. [The verdict](evidence/phase-10/f8-part-2.txt#L230): every restored row compared with the client's own log, so Akuda does not mark its own work.
4. [A fork tries to write to its parent's backups](evidence/phase-11/f2.txt#L70), with its parent's identity and key.

**On your computer**, without a server or keys, with Go 1.27, a C compiler and Python 3:

```bash
git clone https://github.com/linoxbt/Akuda.git && cd Akuda
make verify      # builds every program and runs the 138 unit tests with the race detector
make evidence    # checks every recording, and that this README shows its numbers
```

**On GitHub**, without a server: the [fork test](.github/workflows/f3.yml) installs virtax on a free runner and runs F3 there. Its bucket is an S3 server on the runner and not R2, so it is a rehearsal. In a copy of this repo you can start it yourself under *Actions*.

**On a server of your own:** [run every test](docs/TESTS.md).

## Tested by breaking it

Twenty ways to lose data, each tried on real virtax with a real bucket, and without mocks. All of them passed on one build of the programs, on 31 December 2026, with virtax 0.1.27. F11 to F20 need the zero-loss mode, and F1 to F10 ran without it.

| | What we break | What happens | Result |  |
| --- | --- | --- | --- | --- |
| **F1** | The uploader is killed half way | The pieces are sent again. 521 of 521 rows restored | ✅ | [output](evidence/phase-11/f1.txt) |
| **F2** | A database is forked while clients write to it | The fork's writes get 403. The original is restored with 0 rows lost | ✅ | [output](evidence/phase-11/f2.txt) |
| **F3** | The same, with the guest service switched off | The original is just as safe. The log piles up in the fork until it restarts | ✅ | [output](evidence/phase-11/f3.txt) |
| **F4** | A piece of the log is deleted from the bucket | The restore stops and names the piece. Times before the gap still work | ✅ | [output](evidence/phase-11/f4.txt) |
| **F5** | A piece of the log is corrupted | The restore fails, and no port leads to the result | ✅ | [output](evidence/phase-11/f5.txt) |
| **F6** | The gateway is away for 5 minutes | The database goes on and confirms 14,179 rows meanwhile. All 15,633 are restored | ✅ | [output](evidence/phase-11/f6.txt) |
| **F7** | The gateway stops during a restore | Nothing is promoted, and the original is started again. After an outage of 31 s the restore goes on, with 0 rows lost | ✅ | [output](evidence/phase-11/f7.txt) |
| **F8** | The server is deleted for good | A clean one takes over: 6.55 s lost, 0 holes, and 0 rows lost with `--at` | ✅ | [loss](evidence/phase-11/f8-part-1.txt), [recovery](evidence/phase-11/f8-part-2.txt) |
| **F9** | A time outside the window is asked for | Refused with the times that are possible, and nothing is made | ✅ | [output](evidence/phase-11/f9.txt) |
| **F10** | A server loses its power, and comes back after the restore | Restored on a second server in 21 s, 2.23 s lost. The old server's writes to the new archive get 403 | ✅ | [output](evidence/phase-11/f10.txt) |
| **F11** | The first server's power is cut under a writing client, 58 times | The second one takes over: 0 of 49,824 confirmed writes lost, 0 holes | ✅ | by itself [1](evidence/phase-11/auto-cuts-1.txt), [2](evidence/phase-11/auto-cuts-2.txt), [3](evidence/phase-11/auto-slept.txt), [4](evidence/phase-11/auto-falling.txt), by command [1](evidence/phase-11/cuts-1.txt), [2](evidence/phase-11/cuts-2.txt) |
| **F12** | A database in this mode is forked, 20 times with the guest service and 20 without | With it the fork works normally. Without it its commits wait. The original goes on, with a wait of 1.4 s at most | ✅ | [with](evidence/phase-11/forks-on.txt), [without](evidence/phase-11/forks-off.txt) |
| **F13** | The receiver on the second server dies | Writes stop, and `akuda status` says why. They go on when it is back, or when the mode is switched off | ✅ | [output](evidence/phase-11/receiver.txt) |
| **F14** | The network between the two servers is cut while both run | The second one takes over. The first confirmed 0 of 30 and 0 of 28 tries | ✅ | [by command](evidence/phase-11/network.txt), [by itself](evidence/phase-11/wrong-guess.txt) |
| **F15** | The second server's disk is full | Writes stop, nothing is confirmed falsely, and they go on once there is room | ✅ | [output](evidence/phase-11/disk.txt) |
| **F16** | A takeover is killed at every step, or its server is reset there, 24 times | It finishes when it is run again, or by itself. 0 rows lost | ✅ | [by command](evidence/phase-11/kills.txt), [by itself](evidence/phase-11/auto-kills.txt) |
| **F17** | Google Cloud deletes the first server, 3 times | 0 confirmed writes lost, also in the middle of a 5 GB load | ✅ | [1](evidence/phase-11/deleted-rows.txt), [2](evidence/phase-11/deleted-rows-command.txt), [load](evidence/phase-11/deleted-load.txt) |
| **F18** | Both servers are deleted at once | A new one restores from the bucket, 4.18 s lost, 0 holes | ✅ | [output](evidence/phase-11/deleted-both.txt) |
| **F19** | Postgres restarts, a short network break, a busy server, 10 times each | No takeover. A real power cut after that still starts one | ✅ | [output](evidence/phase-11/alarms.txt) |
| **F20** | After a takeover, the old server becomes the second one | The database moves back with a second takeover, 0 rows lost | ✅ | [output](evidence/phase-11/again.txt) |

We also [broke ten of the safety rules on purpose](evidence/phase-11/broken-rules.txt), one at a time. A test noticed each.

<!-- evidence:start -->
From `make evidence`, counted from the recorded outputs in [evidence/](evidence):

| | |
| --- | --- |
| Failure tests passed | 20 of 20 |
| Recorded outputs, each with its command, commit, versions, time and exit code | 215, all with exit code 0 |
| Restored databases compared with the writer's own log, row by row | 135 times |
| Holes found, and rows that had changed | 0 and 0 |
| Power cuts with the zero-loss mode on, and confirmed writes lost in them | 58, and 0 of 49,824 |
| Direct writes tried by a machine that may not write there | 77, all refused with 403 |
| Older and failed runs that are kept, with what fixed them | 121 |
| Last recorded | 2026-12-31 |
<!-- evidence:end -->

## Benchmarks

One Google Cloud `n2-standard-4` server, and databases with 1 CPU and 1 GB of memory. [RESULTS.md](RESULTS.md) has the method, every run and the slow results. All but the uploads were measured on an earlier build.

| | Result | Proof |
| --- | --- | --- |
| Restore 1 GB, with the check and the first new backup | **55 s**, median of 3, 55 s at most | [output](evidence/phase-5/bench-1gb.txt) |
| Restore 5 GB | **150 s**, median of 3, 165 s at most | [output](evidence/phase-5/bench-5gb.txt) |
| `pgbench` with archiving on, against off | **553** against **591** transactions a second. The runs overlap | [output](evidence/phase-5/bench-pgbench.txt) |
| Fork a running database | **10 s** under light load, **16 s** under `pgbench`, **22 s** during a bulk load | [output](evidence/phase-5/bench-fork.txt) |
| Log stored in an hour | **0 MB** idle, **1 MB** at 1 row a second, **84 MB** at 50 `pgbench` transactions a second | [output](evidence/phase-5/bench-storage.txt) |
| Archive a 2 GB load | **15.7 MB/s**, and 11.5 before the uploads were made faster | [output](evidence/phase-9/load-before-after.txt) |
| Zero-loss mode, one commit | **2.83 ms** against **0.68 ms** without it. 99% are under 4.74 ms, against 1.51 | [output](evidence/phase-11/price.txt) |
| Zero-loss mode, `pgbench` with 8 clients | **380** against **496** transactions a second | [output](evidence/phase-11/price.txt) |
| Upload one 16 MB piece of the log | **0.77 s**, and 1.16 before | [output](evidence/phase-9/push.txt) |

## What went wrong, and what we did

These tests found eight faults in Akuda itself. All eight are fixed, and the recordings are kept.

| What went wrong | What we did |
| --- | --- |
| **`akuda status` said PROTECTED when it was not.** A false object in the bucket had the name of the next piece of the log, so a write that was not saved yet was taken for saved ([126 s](evidence/phase-7/earlier/copy-failed-short-wait.txt), [187 s](evidence/phase-7/earlier/copy-failed-hidden-write.txt)) | It now asks Postgres itself what is still waiting |
| **A fork inherited an upload that hung**, and its own log piled up. Nothing got through to the original's backups ([output](evidence/phase-4/earlier/f2-failed-inherited-upload.txt)) | The guest service ends such uploads |
| **A restore gave up after 30 s**, and the gateway was back after 30.8 s. Nothing was promoted ([output](evidence/phase-3/earlier/f7-failed-long-restart.txt)) | It tries for 63 s |
| **An installation that was cut off could not go on.** virtax had stopped giving the server work and stayed that way, so the next run ended with an error ([output](evidence/phase-10/earlier/install-stopped-1.txt)) | The installer puts the server back to work |
| **It also left a half-made Postgres disk and a network behind** ([output](evidence/phase-10/earlier/install-stopped-1.txt#L420)) | It removes them before it goes on |
| **A killed `create` could hold up archiving** for up to 60 s ([log](evidence/phase-3/earlier/postgres-as-process-1.txt)) | A shell stays the machine's first process |
| **A takeover came after 19.3 s, and not within 15.** The sleeping copy had about 30 pieces of the log to replay, because it woke only once 64 waited | It wakes at 8, and is made ready after 2 s of silence. In 66 power cuts by itself since then: 14.7 s at most |
| **Another came after 18.3 s.** The power went while the copy was falling asleep, which took 15 s on a slow disk, and the takeover waited for that ([output](evidence/phase-11/earlier/auto-falling-18-seconds.txt)) | It is stopped at once and started again. [4 cuts at that moment](evidence/phase-11/auto-falling.txt): 12.2 s at most |

One slow result was as bad as a fault: forking a busy database held up a commit for [40.6 s](evidence/phase-7/earlier/f3-40-seconds.txt#L37), because Postgres wrote everything twice. After the fix it was 2.5 s at most with virtax 0.1.23. With 0.1.27, on a server with a smaller disk, it is [1.6 s](evidence/phase-10/f3-alone-1.txt#L37) with one fork and [5.1 s](evidence/phase-10/f2.txt#L34) with two at once.

We also tried [2, 4 and 8 uploads at once](RESULTS.md#pushing-wal-faster) and left it out: it slowed down the load itself, and a server that died half way could leave a hole in the log. [Every failed run](evidence/README.md#runs-that-failed), mistakes in our own tests included, is on the results page.

## Who can do what

| Who | Can | Cannot |
| --- | --- | --- |
| **A database's machine**, whatever runs in it | Add to its own archive, and read it | Write to another archive, overwrite or delete a backup, its own included, or see the bucket's keys |
| **A fork** | Read what its original held when it was copied, its key and passwords included | Write to any archive, or read its original's |
| **A client** with the connection that Akuda prints | Everything in its own database | Run programs, read the encryption key, put files into the archive, or become superuser |
| **Somebody who has only the bucket** | See names, sizes, times and who owns what | Read the data. The key is in your recovery kit |
| **A thief with the bucket's key** | Add false files, and stop new backups. Without a lock, delete everything | With a [bucket lock](docs/INSTALL.md), delete or overwrite a stored backup until its lock ends |
| **Whoever runs the server** | Everything | |

## Limits

- **The last seconds are lost.** What was not in the bucket when the server died is gone. During a large import that is more than a minute.
- **It is recovery, not high availability.** The database is down until the restore ends. With the zero-loss mode that is seconds, but then writes are slower, and stop while the second server is away.
- **Lose the kit and the server, and the backups are unreadable.** Nobody can make the key again.
- **Akuda sees only its own server.** If the original still runs on another one, stop it there yourself.
- **A fork can read what its parent held**, its encryption key and passwords included. It cannot write to the backups, but give it only to people who may see the data.
- **Without a bucket lock, whoever runs the server can delete the backups.** Akuda does not set the lock for you, and `akuda lock-check` says whether there is one.
- **A full virtax storage pool stops Postgres without an error**, and Akuda does not watch it.
- **GitHub runs only F3 on virtax**, with an S3 server on the runner in place of R2. What this page claims rests on the recorded runs, all on Google Cloud `n2-standard-4` servers with virtax 0.1.27 and, before that, 0.1.23, and with databases up to 5 GB.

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
| [test/](test) | `failure/` has F1 to F10, `bench/` the benchmarks, `zero-loss/` F11 to F20, `virtax/` the other tests on a server, `ci/` the fork test on GitHub, `local/` rehearsals in Docker |
| [evidence/](evidence) | The scorecard and every recorded output, failed runs included |
| [spike/](spike) | The first checks of what virtax can do |
| [scripts/](scripts) | The check behind `make evidence`, and the pictures above, drawn from the recordings |
| [docs/](docs) | The design, and the pictures |
| [site/](site) | The website and the guide, as plain files without a build step |
| [demo/](demo) | A real server deleted, and its database restored or taken over, as scripts to watch or record |

## Licence

[MIT](LICENSE), copyright (c) 2026 linoxbt.
