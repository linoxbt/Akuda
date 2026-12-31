# Results

What backups, restores, archiving and forks cost, slow results included. Every number
comes from a recorded output that you can open, and every recorded run is in here.

**The setup:** virtax 0.1.23, Postgres 17.12 and WAL-G 3.0.10 on one Google Cloud
`n2-standard-4` server (4 CPUs, 16 GB, Ubuntu 26.04), and a real Cloudflare R2 bucket.
Each database had Akuda's default machine: **1 CPU and 1 GB of memory**. Measured on 27
and 28 December 2026, each benchmark alone on the server; only the port test ran beside
the storage one.

**An earlier build:** these runs used the build of commit `1f22b95`. The benchmarks ran on
virtax 0.1.23, and not again on 0.1.27, on which every other test was last run. Since then the role of
clients, the callers of a port and the checks around a restore have changed, and the
benchmarks were not run again. The port test was, see below. With today's build a
restore beside a running original first stops it.

## In short

| Question | Answer |
| --- | --- |
| How long does a restore take? | **55 s** for 1 GB and **2 min 30 s** for 5 GB, with every row compared afterwards. The target was under 5 minutes for 1 GB |
| What is lost when a server dies? | **8.1 s** of writes at most, in 23 runs with small rows. **69 s during a bulk load**, see below |
| What does archiving cost? | About **6%** of `pgbench` throughput, but the runs overlap |
| How long does a fork take? | **10 to 22 s**, by load |
| How long does its parent wait? | Its longest commit took **0.3 s** under light load, **0.5 s** (1.2 s at worst) under `pgbench`, and **6 s** (11 s at worst) during a bulk load, where it was already 5 s without a fork |
| What does the zero-loss mode cost? | One commit takes **2.83 ms** in place of 0.68, and `pgbench` does **23% less**. It is off unless you want it |
| How long is the database away when the first server dies? | With that mode, **9.8 s** in the middle and **12.2 s** at worst, and no confirmed write is lost |
| What does it store? | About **80 MB of WAL an hour** at 50 `pgbench` transactions a second, and nothing for an idle database |

## The slow results

- **Archiving falls behind a bulk load.** 5 GB of random rows were loaded in 276 s. At
  that moment [188 segments](evidence/phase-5/bench-5gb.txt#L24), about 3 GB, were not in
  the bucket yet, and it took 268 s more until they were. Over the whole load, about 8 MB
  of WAL a second reached the bucket. Uploads are faster [since then](#pushing-wal-faster),
  but a load is still faster than they are. The 5 GB were not loaded again.
  `akuda status` shows how far behind a database is.
- **A server that dies during a bulk load loses more than a minute.** We
  [deleted one](evidence/phase-9/bulk-load.txt) in the middle of a 5 GB load, while a
  client committed small rows. 2,149 of its 6,306 rows were lost, the last 68.6 s, and
  2,330 of the 3,500 MB loaded so far. There were 0 holes. With the slower uploads of the
  build before it was [76.4 s](evidence/phase-8/bulk-load.txt), and 2,740 of 3,630 MB. It
  was one run each, so the difference may be partly chance.
  [Why, and what would help](#pushing-wal-faster).
- **A bulk load makes other clients wait**, fork or no fork. With 20 MB a second of random
  data going in, a small commit took [up to 11 s](evidence/phase-5/bench-fork.txt#L57).
- **Without a recent backup, a restore is slower.** With all of 1 GB in the WAL, recovery
  took 71 s, and 35 s from a full backup.
- **A fork takes twice as long under load**: 22 s during a bulk load, 10 s under light load.
- **The new backup is almost half of a 5 GB restore**: 65 of 150 s. The port opens only
  after it, so the database is protected from its first client on.

## Backup and restore

The rows are random bytes, which do not compress. That is the worst case for the network.
Before each restore, the machine and its disks were removed. Medians of 3 runs, in
seconds, with the fastest and the slowest:

| | 1 GB | 5 GB |
| --- | --- | --- |
| `akuda backup` | 18.1 (17.3 to 18.7) | 65.1 (64.9 to 67.4) |
| **`akuda restore --latest`, all of it** | **54.5** (52.5 to 55.0) | **149.8** (145.5 to 164.7) |
| of that, download and recovery | 34.7 (34.1 to 35.8) | 67.2 (66.3 to 83.9) |
| of that, the check of every table and index | 3.2 (2.9 to 4.0) | 14.9 (12.6 to 23.8) |
| of that, the first new backup | 15.3 (15.0 to 16.4) | 65.5 (59.5 to 65.6) |
| Stored per backup | 852 MB | 4,255 MB |

Every restored database had the same rows as before, 840,000 and 4,200,000, by count and
checksum. Proof: [1 GB](evidence/phase-5/bench-1gb.txt), [5 GB](evidence/phase-5/bench-5gb.txt).

## `pgbench` with archiving on and off

Scale 50 (792 MB), 8 clients, 60 s a run. The runs took turns: on, off, off, on, on, off.
Each began after a restart, 20 s of warming up and a checkpoint. "Off" is
`archive_mode = off`.

| | Median | Slowest | Fastest |
| --- | --- | --- | --- |
| Archiving on | 553 transactions/s, 14.5 ms | 543 | 564 |
| Archiving off | 591 transactions/s, 13.5 ms | 537 | 605 |

The slowest run of all had archiving **off**, so 3 runs each are too few to call the 6% exact.
At the end of the runs with archiving, 0 or 1 segments were waiting, and they were in the
bucket about 1 s later. [Proof](evidence/phase-5/bench-pgbench.txt).

## Forks

A client on the server committed one row 100 times a second and timed each commit. The
fork's time is that of the whole command, until its port is open. Medians of 5 runs, with
the fastest and the slowest:

| Load on the parent | `akuda fork` | Longest commit during the fork | Longest commit in the 15 s before |
| --- | --- | --- | --- |
| Light: only that client | 9.6 s (9.4 to 13.8) | 287 ms (230 to 365) | 210 ms (73 to 228) |
| Heavy: and 4 `pgbench` clients at full speed | 16.1 s (15.6 to 16.5) | 491 ms (247 to 1,203) | 14 ms (10 to 24) |
| Bulk: and 20 MB a second of random data | 21.5 s (19.7 to 21.8) | 6,158 ms (5,633 to 11,287) | 4,896 ms (3,184 to 11,022) |

The fork's first query was answered within 0.2 s after the command ended.
[Proof](evidence/phase-5/bench-fork.txt). 

### The long waits in F3, and what caused them

In F3 one commit waited [15.1 s](evidence/phase-4/f3.txt), then
[28.6 s](evidence/phase-6/f3.txt#L37), then
[40.6 s](evidence/phase-7/earlier/f3-40-seconds.txt#L37). It did not grow with each build.
The same build, run six times on the same server, gave 7.8 to 37.1 s.

virtax saves the machine's 1 GB of memory to disk, and the server's disk is then at its
limit of about 180 MB/s. Postgres filled each new WAL file with zeros before it used it, so
it wrote everything twice: [1,304 MB](evidence/phase-7/walwrites-before.txt) for 671 MB of
WAL. A commit had to wait behind all of that. Akuda now sets `wal_init_zero = off`, and the
same work writes [684 MB](evidence/phase-7/walwrites.txt).

| F3, longest commit during the fork | Before | After |
| --- | --- | --- |
| Alone, 3 runs | [8.18](evidence/phase-7/earlier/f3-alone-1.txt), [9.37](evidence/phase-7/earlier/f3-alone-2.txt), [7.80 s](evidence/phase-7/earlier/f3-alone-3.txt) | [0.47](evidence/phase-7/f3-alone-1.txt), [0.58](evidence/phase-7/f3-alone-2.txt), [1.17 s](evidence/phase-7/f3-alone-3.txt) |
| At the same time as F2, 3 runs | [9.28](evidence/phase-7/earlier/f3-with-f2.txt), [25.67](evidence/phase-7/earlier/f3-with-f2-2.txt), [37.12 s](evidence/phase-7/earlier/f3-with-f2-3.txt) | [2.04](evidence/phase-7/f3-with-f2-1.txt), [1.62](evidence/phase-7/f3-with-f2-2.txt), [0.98 s](evidence/phase-7/f3-with-f2-3.txt) |
| F2 in those runs | [6.54](evidence/phase-7/earlier/f2-with-f3.txt), [9.54](evidence/phase-7/earlier/f2-with-f3-2.txt), [8.14 s](evidence/phase-7/earlier/f2-with-f3-3.txt) | [2.34](evidence/phase-7/f2-with-f3-1.txt), [0.94](evidence/phase-7/f2-with-f3-2.txt), [2.50 s](evidence/phase-7/f2-with-f3-3.txt) |

On the present build one more run of both at once gave [1.72 s](evidence/phase-7/f3.txt) in F3
and [0.81 s](evidence/phase-7/f2.txt) in F2.

**On virtax 0.1.27** one fork at a time costs about the same, and two at once cost more:

| Longest commit during the fork, virtax 0.1.27 | |
| --- | --- |
| F3 alone, 3 runs | [1.60](evidence/phase-10/f3-alone-1.txt#L37), [1.19](evidence/phase-10/f3-alone-2.txt#L37), [0.39 s](evidence/phase-10/f3-alone-3.txt#L37) |
| F3 at the same time as F2, 3 runs | [4.31](evidence/phase-10/f3.txt#L37), [4.26](evidence/phase-10/f3-with-f2-2.txt#L37), [4.74 s](evidence/phase-10/f3-with-f2-3.txt#L37) |
| F2 in those runs | [5.11](evidence/phase-10/f2.txt#L34), [4.01](evidence/phase-10/f2-with-f3-2.txt#L34), [4.27 s](evidence/phase-10/f2-with-f3-3.txt#L34) |

These runs were on another server, whose 100 GB disk writes at most 168 MB/s. The runs with
virtax 0.1.23 had a disk of 150 GB. So we cannot say how much of the difference comes from
virtax and how much from the disk. Two more runs of F3 alone gave
[1.34](evidence/phase-10/earlier/f3-alone-1-failed-asked-too-early.txt#L37) and
[0.60 s](evidence/phase-10/earlier/f3-alone-2-failed-asked-too-early.txt#L37), and are listed as failed for
another reason.

The recordings of the older build end with exit code 1, because the programs were newer than
the boot disk under test. The table of light, heavy and bulk load above was not measured
again.

## Storage per hour

What the WAL took in the bucket in three periods of 10 minutes, times 6. Medians:

| Database | WAL sent every 10 s (the default) | Every 60 s |
| --- | --- | --- |
| Idle | 0 MB, 0 objects | 0 MB, 0 objects |
| 1 row a second | 1.0 MB, 360 objects | 0.4 MB, 60 objects |
| 50 `pgbench` transactions a second | 83.5 MB, 360 objects | 77.6 MB, 66 objects |

So a short interval costs a busy database about 5 times the uploads and hardly any more
space. `pgbench` rows compress well, and random data would take far more. A full backup
every 6 hours comes on top, and the bucket grows until you run `akuda prune`. [Proof](evidence/phase-5/bench-storage.txt).

## The database's port, from another server

[The test](evidence/phase-10/port.txt), run again with the present build and virtax 0.1.27, used a second server in the same private network,
and no firewall rule was changed.

| The second server is | What it gets |
| --- | --- |
| On the list (`--from`) | A connection, and 97 rows confirmed in 5 s |
| On the list, with a wrong password | Refused by Postgres |
| Not on the list | No answer at all, in 4 of 4 tries on 2 ports, even with the right password |

"Not on the list" was tried by changing the list, with the same second server.

## Pushing WAL faster

**Akuda now archives a bulk load about a third faster.** WAL-G asked the bucket 8 questions
before each upload, to make sure that nothing is overwritten. The gateway refuses that
anyway, so Akuda uploads first, and asks only if the upload fails.

The same [2 GB of random rows](evidence/phase-9/load-before-after.txt), one push at a time, 3
runs each, in turns and with new databases each round. Medians, with the range in brackets:

| | The build before | Now |
| --- | --- | --- |
| Archived, load and catching up | 11.5 MB/s (11.0 to 11.8) | **15.7 MB/s** (15.5 to 16.0), 36% more |
| Archived during the load | 8.9 MB/s | 12.5 |
| The load took | 41.3 s | 41.7 |
| Not in the bucket, at most | 1,711 MB | 1,544 |
| Oldest segment not in the bucket | 128 s | 86 |
| CPU of all pushes | 45.3 s | 44.2 |
| Memory of the pushes, at most | 62 MB | 61 |
| Longest commit of a small client | 1.22 s | 1.22 |

**What it costs:** a push that is refused at first runs WAL-G twice. [Medians](evidence/phase-9/push.txt)
of 10, and of 3 without a gateway:

| One push of 16 MB | The build before | Now |
| --- | --- | --- |
| A new segment, the normal case | 1,164 ms | **767 ms** |
| Already saved, the same content: succeeds | 304 ms | 651 ms |
| Already saved, other content: fails, and the object is unchanged | 239 ms | 638 ms |
| The gateway is away: fails, and Postgres tries again | 141 ms | 547 ms |

Run [again on virtax 0.1.27](evidence/phase-10/push.txt), a new segment took 1,151 ms before and **695 ms** now.

### What we measured before that

These runs are from before the change, with the programs of `55675f1`, in a machine of the
default size, with 1 CPU and 1 GB. "As today" in the outputs means that build.

**Where the time goes.** [One push](evidence/phase-8/wal-one.txt) of a segment that does not
compress takes 1,180 ms, the median of 10. The parts are medians too:

| Part of the push | Time |
| --- | --- |
| 8 questions to the bucket: does this object exist? | 390 ms |
| The bucket's answer, after everything was sent | 311 ms |
| Compress, encrypt and sign | 232 ms |
| Send, through the gateway | 211 ms |
| Start and end the programs | 33 ms |

Without the questions the same push took 764 ms.

**What the choices give.** The same [2 GB of random rows](evidence/phase-8/wal-pushes.txt), 3
runs each, medians. A small client committed 50 times a second meanwhile. The slowest of its
commits in any run is in brackets.

| | 1 push, as it was then | 2 at once | 4 at once | 8 at once | 64 MB segments, 1 push |
| --- | --- | --- | --- | --- | --- |
| Archived, load and catching up | 11.7 MB/s | 16.7 | 19.5 | 20.3 | 18.7 |
| The load took | 41 s | 44 | 73 | 99 | 43 |
| Oldest segment not in the bucket | 126 s | 75 | 30 | 6 | 62 |
| Not in the bucket, at most | 1,711 MB | 1,527 | 738 | 134 | 1,476 |
| CPU of all pushes | 47 s | 61 | 73 | 74 | 41 |
| Memory of the pushes, at most | 62 MB | 124 | 247 | 290 | 98 |
| Longest commit of the small client | 1.6 s (2.3) | 0.4 s (0.6) | 1.2 s (3.3) | 0.4 s (0.4) | 1.2 s (1.3) |

- With 4 or 8 pushes, the one CPU is full. Archiving hardly gets faster than with 4; the load
  gets slower, and that is what keeps the backlog small.
- Several pushes can end out of order. After a crash a segment can then be missing with later
  ones in the bucket, and `akuda restore --latest` refuses such an archive today. Akuda still pushes one at a time.
- 64 MB segments make a quiet database [write more](evidence/phase-8/wal-switch.txt): it still
  ends a segment every 10 s, and writes 68 MB to its disks each time instead of 18 MB, about
  435 GB a day more. Akuda does not support them: `akuda backup` fails, and the search for
  gaps counts 16 MB segments.

## What the zero-loss mode costs

With the [zero-loss mode](docs/INSTALL.md#the-zero-loss-mode) a commit is confirmed only when a
second server has it on its disk. [Three runs of each](evidence/phase-11/price.txt), in turns, on virtax 0.1.27. The
client was a third computer. Medians, with the range in brackets:

| | Mode off | Mode on |
| --- | --- | --- |
| One client, one row in each commit | 0.68 ms (0.65 to 0.73) | **2.83 ms** (2.78 to 3.21) |
| The same, 99% are under | 1.51 ms (1.47 to 2.48) | **4.74 ms** (4.23 to 5.52) |
| `pgbench`, 8 clients | 496 a second (495 to 496) | **380** (350 to 415), 23% less |
| `pgbench`, average time of a transaction | 16.1 ms (16.1 to 16.2) | **21.1 ms** (19.3 to 22.8) |

**So a client that writes one row after the other gets about a quarter as many done.** The second
server had a slow disk, 500 GB `pd-standard`. With the faster one, `pd-balanced`, a commit took
[about as long](evidence/phase-11/asleep.txt), 2.7 to 2.9 ms. `pgbench` was not measured with it.

**While the copy falls asleep, commits are much slower for some seconds.** That happens at most 6
times a day. In [three runs](evidence/phase-11/asleep.txt) 99% of the commits in the worst 5 seconds
took under **209 to 440 ms**, and the longest one 680 ms. virtax writes the copy's memory to the same
disk on which the second server confirms.

**What it gives.** The first server's power was cut under a writing client. All times in seconds:

| From | Cuts | Median | Worst | Confirmed writes lost |
| --- | --- | --- | --- | --- |
| The cut, and nobody types anything, [1](evidence/phase-11/auto-cuts-1.txt), [2](evidence/phase-11/auto-cuts-2.txt) | 25 | **9.8** | **12.2** | 0 of 13,762 |
| The command, [1](evidence/phase-11/cuts-1.txt), [2](evidence/phase-11/cuts-2.txt) | 25 | **5.7** | **10.7** | 0 of 16,897 |
| The cut, in those same 25 | | 9.7 | 14.8 | |
| The cut, while the copy sleeps and 7 pieces of the log wait, by itself, [output](evidence/phase-11/auto-slept.txt) | 4 | 10.4 | 10.7 | 0 of 18,217 |
| The cut, while the copy falls asleep, by itself, [output](evidence/phase-11/auto-falling.txt) | 4 | 10.8 | 12.2 | 0 of 948 |

- **The same tests one commit earlier**, with the same programs, had worse times and no loss either:
  up to [14.7 s](evidence/phase-11/earlier/auto-cuts-1-f3141e5.txt) from the cut by itself, and up to
  [12.7 s](evidence/phase-11/earlier/cuts-1-f3141e5.txt) from the command, which was 16.7 s from the cut.
- **6 of those seconds are waiting on purpose.** The second server acts only after 6 s of silence, so
  that a restart of Postgres or a short network break does not set it off.
- **The times come in steps of about 2.4 s**, because our client tries the dead server first in each
  round and gives it 2 s.
- **The slowest ones had the slow disk on the second server.** With the faster one, `pd-balanced`,
  the first new write came in under 10 s in all of those 25 cuts by itself.
- **A server that is deleted dies slowly.** Google Cloud shuts it down first, and it went on
  confirming for about 35 s after the order. In [the 5 GB load](evidence/phase-11/deleted-load.txt#L65) it
  then still answered a ping while its database had stopped. Clients waited **98.8 s**, because the
  second server takes over only from a server that is silent. Nothing confirmed was lost.
- **A sleeping copy costs storage.** Each sleep kept [about 0.26 GiB](evidence/phase-11/pool.txt) of virtax's
  pool, and 1,000 sleeps of [a machine that writes nothing](evidence/phase-11/wakes.txt) had no failure.

## Not measured

- Databases over 5 GB, and larger machines.
- Other clouds or server types.

## Run it yourself

On a server set up as in the [installation guide](docs/INSTALL.md), with nothing else running:

```bash
make bench                      # everything but the port, about 85 minutes
test/bench/port.sh SERVER       # needs a second server
```

The benchmarks upload about 40 GB and then delete it.

## Every measurement

Written by `make evidence` from the recorded outputs:

<!-- bench:start -->
| Measured | Median | Smallest | Largest | Runs |
| --- | --- | --- | --- | --- |
| [push, a new segment, the build before](evidence/phase-10/push.txt) | 1150.5 ms | 972 | 1298 | 10 |
| [push, a new segment, this build](evidence/phase-10/push.txt) | 694.5 ms | 547 | 1300 | 10 |
| [push, already saved, the same, the build before](evidence/phase-10/push.txt) | 343 ms | 224 | 591 | 10 |
| [push, already saved, the same, this build](evidence/phase-10/push.txt) | 585.5 ms | 494 | 1082 | 10 |
| [push, already saved, another one, the build before](evidence/phase-10/push.txt) | 260 ms | 183 | 536 | 10 |
| [push, already saved, another one, this build](evidence/phase-10/push.txt) | 536.5 ms | 463 | 711 | 10 |
| [push, no gateway, the build before](evidence/phase-10/push.txt) | 100 ms | 58 | 117 | 3 |
| [push, no gateway, this build](evidence/phase-10/push.txt) | 459 ms | 361 | 480 | 3 |
| [1 GB, recovery when everything is WAL](evidence/phase-5/bench-1gb.txt) | 71.3 s | 70.3 | 71.5 | 3 |
| [1 GB, akuda backup](evidence/phase-5/bench-1gb.txt) | 18.1 s | 17.3 | 18.7 | 3 |
| [1 GB, akuda restore, all of it](evidence/phase-5/bench-1gb.txt) | 54.5 s | 52.5 | 55 | 3 |
| [1 GB, of that: download and recovery](evidence/phase-5/bench-1gb.txt) | 34.7 s | 34.1 | 35.8 | 3 |
| [1 GB, of that: the check of every table and index](evidence/phase-5/bench-1gb.txt) | 3.2 s | 2.9 | 4 | 3 |
| [1 GB, of that: the first new backup](evidence/phase-5/bench-1gb.txt) | 15.3 s | 15 | 16.4 | 3 |
| [5 GB, akuda backup](evidence/phase-5/bench-5gb.txt) | 65.1 s | 64.9 | 67.4 | 3 |
| [5 GB, akuda restore, all of it](evidence/phase-5/bench-5gb.txt) | 149.8 s | 145.5 | 164.7 | 3 |
| [5 GB, of that: download and recovery](evidence/phase-5/bench-5gb.txt) | 67.2 s | 66.3 | 83.9 | 3 |
| [5 GB, of that: the check of every table and index](evidence/phase-5/bench-5gb.txt) | 14.9 s | 12.6 | 23.8 | 3 |
| [5 GB, of that: the first new backup](evidence/phase-5/bench-5gb.txt) | 65.5 s | 59.5 | 65.6 | 3 |
| [light load, akuda fork](evidence/phase-5/bench-fork.txt) | 9.6 s | 9.4 | 13.8 | 5 |
| [light load, from the command to the fork's first answer](evidence/phase-5/bench-fork.txt) | 9.6 s | 9.4 | 13.9 | 5 |
| [light load, longest commit of the parent during the fork](evidence/phase-5/bench-fork.txt) | 287 ms | 230 | 365 | 5 |
| [light load, longest commit in the 15 s before](evidence/phase-5/bench-fork.txt) | 210 ms | 73 | 228 | 5 |
| [heavy load, akuda fork](evidence/phase-5/bench-fork.txt) | 16.1 s | 15.6 | 16.5 | 5 |
| [heavy load, from the command to the fork's first answer](evidence/phase-5/bench-fork.txt) | 16.2 s | 15.7 | 16.5 | 5 |
| [heavy load, longest commit of the parent during the fork](evidence/phase-5/bench-fork.txt) | 491 ms | 247 | 1203 | 5 |
| [heavy load, longest commit in the 15 s before](evidence/phase-5/bench-fork.txt) | 14 ms | 10 | 24 | 5 |
| [bulk load, akuda fork](evidence/phase-5/bench-fork.txt) | 21.5 s | 19.7 | 21.8 | 5 |
| [bulk load, from the command to the fork's first answer](evidence/phase-5/bench-fork.txt) | 21.7 s | 19.8 | 22 | 5 |
| [bulk load, longest commit of the parent during the fork](evidence/phase-5/bench-fork.txt) | 6158 ms | 5633 | 11287 | 5 |
| [bulk load, longest commit in the 15 s before](evidence/phase-5/bench-fork.txt) | 4896 ms | 3184 | 11022 | 5 |
| [archiving on](evidence/phase-5/bench-pgbench.txt) | 552.7 tps | 542.5 | 563.8 | 3 |
| [archiving off](evidence/phase-5/bench-pgbench.txt) | 590.9 tps | 536.8 | 605.4 | 3 |
| [average latency, archiving on](evidence/phase-5/bench-pgbench.txt) | 14.5 ms | 14.2 | 14.7 | 3 |
| [average latency, archiving off](evidence/phase-5/bench-pgbench.txt) | 13.5 ms | 13.2 | 14.9 | 3 |
| [segments that waited when an archiving run ended](evidence/phase-5/bench-pgbench.txt) | 1 segments | 0 | 1 | 3 |
| [time until they were in the bucket](evidence/phase-5/bench-pgbench.txt) | 1 s | 0.9 | 1.3 | 3 |
| [idle-10 s, WAL stored per hour](evidence/phase-5/bench-storage.txt) | 0 MB | 0 | 0 | 3 |
| [idle-10 s, objects per hour](evidence/phase-5/bench-storage.txt) | 0 objects | 0 | 12 | 3 |
| [idle-60 s, WAL stored per hour](evidence/phase-5/bench-storage.txt) | 0 MB | 0 | 0.1 | 3 |
| [idle-60 s, objects per hour](evidence/phase-5/bench-storage.txt) | 0 objects | 0 | 18 | 3 |
| [row-10 s, WAL stored per hour](evidence/phase-5/bench-storage.txt) | 1 MB | 1 | 1 | 3 |
| [row-10 s, objects per hour](evidence/phase-5/bench-storage.txt) | 360 objects | 354 | 360 | 3 |
| [row-60 s, WAL stored per hour](evidence/phase-5/bench-storage.txt) | 0.4 MB | 0.4 | 0.4 | 3 |
| [row-60 s, objects per hour](evidence/phase-5/bench-storage.txt) | 60 objects | 60 | 60 | 3 |
| [tps50-10 s, WAL stored per hour](evidence/phase-5/bench-storage.txt) | 83.5 MB | 79.4 | 86.8 | 3 |
| [tps50-10 s, objects per hour](evidence/phase-5/bench-storage.txt) | 360 objects | 360 | 360 | 3 |
| [tps50-60 s, WAL stored per hour](evidence/phase-5/bench-storage.txt) | 77.6 MB | 68.8 | 89.9 | 3 |
| [tps50-60 s, objects per hour](evidence/phase-5/bench-storage.txt) | 66 objects | 66 | 72 | 3 |
| [push of random, whole push](evidence/phase-8/wal-one.txt) | 1180 ms | 1003 | 2018 | 10 |
| [push of random, questions, whether the object exists](evidence/phase-8/wal-one.txt) | 390 ms | 361 | 472 | 10 |
| [push of random, compress, encrypt and sign, between the questions and the upload](evidence/phase-8/wal-one.txt) | 232 ms | 220 | 736 | 10 |
| [push of random, upload: until the machine has sent all](evidence/phase-8/wal-one.txt) | 119 ms | 87 | 180 | 10 |
| [push of random, upload: until the gateway has sent all, after that](evidence/phase-8/wal-one.txt) | 92 ms | 42 | 337 | 10 |
| [push of random, upload: the bucket's answer, after that](evidence/phase-8/wal-one.txt) | 311 ms | 21 | 474 | 10 |
| [push of random, start and end of the programs](evidence/phase-8/wal-one.txt) | 33 ms | 32 | 104 | 10 |
| [push of random, CPU of the machine, within all that](evidence/phase-8/wal-one.txt) | 270 ms | 256 | 847 | 10 |
| [push of text, whole push](evidence/phase-8/wal-one.txt) | 724 ms | 645 | 889 | 10 |
| [push of text, questions, whether the object exists](evidence/phase-8/wal-one.txt) | 353 ms | 308 | 383 | 10 |
| [push of text, compress, encrypt and sign, between the questions and the upload](evidence/phase-8/wal-one.txt) | 169 ms | 160 | 339 | 10 |
| [push of text, upload: until the machine has sent all](evidence/phase-8/wal-one.txt) | 3 ms | 2 | 112 | 10 |
| [push of text, upload: until the gateway has sent all, after that](evidence/phase-8/wal-one.txt) | 24 ms | 2 | 65 | 10 |
| [push of text, upload: the bucket's answer, after that](evidence/phase-8/wal-one.txt) | 134 ms | 26 | 192 | 10 |
| [push of text, start and end of the programs](evidence/phase-8/wal-one.txt) | 32 ms | 30 | 39 | 10 |
| [push of text, CPU of the machine, within all that](evidence/phase-8/wal-one.txt) | 194 ms | 186 | 222 | 10 |
| [push of big, whole push](evidence/phase-8/wal-one.txt) | 2290 ms | 2095 | 3032 | 10 |
| [push of big, questions, whether the object exists](evidence/phase-8/wal-one.txt) | 418 ms | 318 | 439 | 10 |
| [push of big, compress, encrypt and sign, between the questions and the upload](evidence/phase-8/wal-one.txt) | 232 ms | 227 | 486 | 10 |
| [push of big, upload: until the machine has sent all](evidence/phase-8/wal-one.txt) | 1361 ms | 1184 | 1962 | 10 |
| [push of big, upload: until the gateway has sent all, after that](evidence/phase-8/wal-one.txt) | 1 ms | 1 | 182 | 10 |
| [push of big, upload: the bucket's answer, after that](evidence/phase-8/wal-one.txt) | 231 ms | 46 | 250 | 10 |
| [push of big, start and end of the programs](evidence/phase-8/wal-one.txt) | 34 ms | 32 | 36 | 10 |
| [push of big, CPU of the machine, within all that](evidence/phase-8/wal-one.txt) | 903 ms | 876 | 1391 | 10 |
| [push of random, whole push](evidence/phase-8/wal-one.txt) | 764 ms | 734 | 1011 | 10 |
| [push of random, upload: until the machine has sent all](evidence/phase-8/wal-one.txt) | 176 ms | 130 | 268 | 10 |
| [push of random, upload: until the gateway has sent all, after that](evidence/phase-8/wal-one.txt) | 88 ms | 56 | 190 | 10 |
| [push of random, upload: the bucket's answer, after that](evidence/phase-8/wal-one.txt) | 277 ms | 157 | 371 | 10 |
| [push of random, start and end of the programs, compress, encrypt and sign](evidence/phase-8/wal-one.txt) | 241 ms | 237 | 282 | 10 |
| [push of random, CPU of the machine, within all that](evidence/phase-8/wal-one.txt) | 252 ms | 244 | 272 | 10 |
| [a shell that does nothing](evidence/phase-8/wal-one.txt) | 1 ms | 1 | 1 | 10 |
| [wal-g --version, so only its start](evidence/phase-8/wal-one.txt) | 21 ms | 20 | 21 | 10 |
| [wal-g to a local file, random, compressed](evidence/phase-8/wal-one.txt) | 134 ms | 130 | 138 | 10 |
| [wal-g to a local file, random, compressed and encrypted](evidence/phase-8/wal-one.txt) | 168.5 ms | 160 | 190 | 10 |
| [wal-g to a local file, text, compressed](evidence/phase-8/wal-one.txt) | 134.5 ms | 129 | 136 | 10 |
| [wal-g to a local file, text, compressed and encrypted](evidence/phase-8/wal-one.txt) | 153.5 ms | 148 | 158 | 10 |
| [wal-g to a local file, big, compressed](evidence/phase-8/wal-one.txt) | 429 ms | 419 | 526 | 10 |
| [wal-g to a local file, big, compressed and encrypted](evidence/phase-8/wal-one.txt) | 568 ms | 553 | 590 | 10 |
| [PUT of 1 MB straight to the bucket, without the connecting](evidence/phase-8/wal-one.txt) | 172 ms | 140 | 236 | 10 |
| [PUT of 15 MB straight to the bucket, without the connecting](evidence/phase-8/wal-one.txt) | 377 ms | 339 | 534 | 10 |
| [PUT of 60 MB straight to the bucket, without the connecting](evidence/phase-8/wal-one.txt) | 1337.5 ms | 756 | 1875 | 10 |
| [16 MB segments, 1 push at a time (as today), archived over load and catching up](evidence/phase-8/wal-pushes.txt) | 11.7 MB/s | 11.4 | 11.9 | 3 |
| [16 MB segments, 1 push at a time (as today), archived during the load](evidence/phase-8/wal-pushes.txt) | 8.9 MB/s | 8.1 | 8.9 | 3 |
| [16 MB segments, 1 push at a time (as today), archived after the load](evidence/phase-8/wal-pushes.txt) | 12.6 MB/s | 12.2 | 13.1 | 3 |
| [16 MB segments, 1 push at a time (as today), the load took](evidence/phase-8/wal-pushes.txt) | 41.2 s | 41.2 | 41.2 | 3 |
| [16 MB segments, 1 push at a time (as today), not in the bucket at most](evidence/phase-8/wal-pushes.txt) | 1711 MB | 1711 | 1728 | 3 |
| [16 MB segments, 1 push at a time (as today), the oldest segment waited at most](evidence/phase-8/wal-pushes.txt) | 126.1 s | 123.2 | 131 | 3 |
| [16 MB segments, 1 push at a time (as today), CPU used by all pushes](evidence/phase-8/wal-pushes.txt) | 46.7 s | 43.5 | 46.8 | 3 |
| [16 MB segments, 1 push at a time (as today), CPU of the machine while catching up](evidence/phase-8/wal-pushes.txt) | 51 % | 47 | 52 | 3 |
| [16 MB segments, 1 push at a time (as today), memory of the pushes at most](evidence/phase-8/wal-pushes.txt) | 62 MB | 62 | 62 | 3 |
| [16 MB segments, 1 push at a time (as today), memory left in the machine at least](evidence/phase-8/wal-pushes.txt) | 616 MB | 611 | 622 | 3 |
| [16 MB segments, 1 push at a time (as today), longest commit of the small client](evidence/phase-8/wal-pushes.txt) | 1563 ms | 1412 | 2328 | 3 |
| [16 MB segments, 2 pushes at once, archived over load and catching up](evidence/phase-8/wal-pushes.txt) | 16.7 MB/s | 16.6 | 17.9 | 3 |
| [16 MB segments, 2 pushes at once, archived during the load](evidence/phase-8/wal-pushes.txt) | 12.5 MB/s | 11.4 | 13.3 | 3 |
| [16 MB segments, 2 pushes at once, archived after the load](evidence/phase-8/wal-pushes.txt) | 19.7 MB/s | 18.9 | 20.7 | 3 |
| [16 MB segments, 2 pushes at once, the load took](evidence/phase-8/wal-pushes.txt) | 44.1 s | 43.9 | 45.4 | 3 |
| [16 MB segments, 2 pushes at once, not in the bucket at most](evidence/phase-8/wal-pushes.txt) | 1527 MB | 1493 | 1544 | 3 |
| [16 MB segments, 2 pushes at once, the oldest segment waited at most](evidence/phase-8/wal-pushes.txt) | 75.2 s | 68.2 | 76.7 | 3 |
| [16 MB segments, 2 pushes at once, CPU used by all pushes](evidence/phase-8/wal-pushes.txt) | 61.2 s | 57.6 | 63.2 | 3 |
| [16 MB segments, 2 pushes at once, CPU of the machine while catching up](evidence/phase-8/wal-pushes.txt) | 80 % | 78 | 81 | 3 |
| [16 MB segments, 2 pushes at once, memory of the pushes at most](evidence/phase-8/wal-pushes.txt) | 124 MB | 124 | 124 | 3 |
| [16 MB segments, 2 pushes at once, memory left in the machine at least](evidence/phase-8/wal-pushes.txt) | 592 MB | 577 | 592 | 3 |
| [16 MB segments, 2 pushes at once, longest commit of the small client](evidence/phase-8/wal-pushes.txt) | 382 ms | 373 | 623 | 3 |
| [16 MB segments, 4 pushes at once, archived over load and catching up](evidence/phase-8/wal-pushes.txt) | 19.5 MB/s | 18.8 | 19.9 | 3 |
| [16 MB segments, 4 pushes at once, archived during the load](evidence/phase-8/wal-pushes.txt) | 17.8 MB/s | 16.4 | 18.5 | 3 |
| [16 MB segments, 4 pushes at once, archived after the load](evidence/phase-8/wal-pushes.txt) | 23.6 MB/s | 23.2 | 24.2 | 3 |
| [16 MB segments, 4 pushes at once, the load took](evidence/phase-8/wal-pushes.txt) | 73.4 s | 72.6 | 77.5 | 3 |
| [16 MB segments, 4 pushes at once, not in the bucket at most](evidence/phase-8/wal-pushes.txt) | 738 MB | 721 | 889 | 3 |
| [16 MB segments, 4 pushes at once, the oldest segment waited at most](evidence/phase-8/wal-pushes.txt) | 30.3 s | 29.7 | 36.7 | 3 |
| [16 MB segments, 4 pushes at once, CPU used by all pushes](evidence/phase-8/wal-pushes.txt) | 72.5 s | 70.5 | 74.9 | 3 |
| [16 MB segments, 4 pushes at once, CPU of the machine while catching up](evidence/phase-8/wal-pushes.txt) | 97 % | 95 | 98 | 3 |
| [16 MB segments, 4 pushes at once, memory of the pushes at most](evidence/phase-8/wal-pushes.txt) | 247 MB | 223 | 247 | 3 |
| [16 MB segments, 4 pushes at once, memory left in the machine at least](evidence/phase-8/wal-pushes.txt) | 490 MB | 481 | 515 | 3 |
| [16 MB segments, 4 pushes at once, longest commit of the small client](evidence/phase-8/wal-pushes.txt) | 1154 ms | 819 | 3272 | 3 |
| [16 MB segments, 8 pushes at once, archived over load and catching up](evidence/phase-8/wal-pushes.txt) | 20.3 MB/s | 19.9 | 21.2 | 3 |
| [16 MB segments, 8 pushes at once, archived during the load](evidence/phase-8/wal-pushes.txt) | 19.9 MB/s | 19.6 | 20.7 | 3 |
| [16 MB segments, 8 pushes at once, archived after the load](evidence/phase-8/wal-pushes.txt) | 31.6 MB/s | 29.7 | 34.4 | 3 |
| [16 MB segments, 8 pushes at once, the load took](evidence/phase-8/wal-pushes.txt) | 98.7 s | 94.3 | 100.5 | 3 |
| [16 MB segments, 8 pushes at once, not in the bucket at most](evidence/phase-8/wal-pushes.txt) | 134 MB | 117 | 134 | 3 |
| [16 MB segments, 8 pushes at once, the oldest segment waited at most](evidence/phase-8/wal-pushes.txt) | 6 s | 5.7 | 6.1 | 3 |
| [16 MB segments, 8 pushes at once, CPU used by all pushes](evidence/phase-8/wal-pushes.txt) | 74.4 s | 73.1 | 75 | 3 |
| [16 MB segments, 8 pushes at once, CPU of the machine while catching up](evidence/phase-8/wal-pushes.txt) | 87 % | 87 | 91 | 3 |
| [16 MB segments, 8 pushes at once, memory of the pushes at most](evidence/phase-8/wal-pushes.txt) | 290 MB | 241 | 297 | 3 |
| [16 MB segments, 8 pushes at once, memory left in the machine at least](evidence/phase-8/wal-pushes.txt) | 441 MB | 433 | 492 | 3 |
| [16 MB segments, 8 pushes at once, longest commit of the small client](evidence/phase-8/wal-pushes.txt) | 364 ms | 305 | 413 | 3 |
| [64 MB segments, 1 push at a time, archived over load and catching up](evidence/phase-8/wal-pushes.txt) | 18.7 MB/s | 18.5 | 18.8 | 3 |
| [64 MB segments, 1 push at a time, archived during the load](evidence/phase-8/wal-pushes.txt) | 15.3 MB/s | 15.3 | 15.5 | 3 |
| [64 MB segments, 1 push at a time, archived after the load](evidence/phase-8/wal-pushes.txt) | 20.7 MB/s | 20.5 | 21 | 3 |
| [64 MB segments, 1 push at a time, the load took](evidence/phase-8/wal-pushes.txt) | 42.6 s | 42.1 | 42.7 | 3 |
| [64 MB segments, 1 push at a time, not in the bucket at most](evidence/phase-8/wal-pushes.txt) | 1476 MB | 1476 | 1476 | 3 |
| [64 MB segments, 1 push at a time, the oldest segment waited at most](evidence/phase-8/wal-pushes.txt) | 61.8 s | 60.3 | 62.8 | 3 |
| [64 MB segments, 1 push at a time, CPU used by all pushes](evidence/phase-8/wal-pushes.txt) | 40.8 s | 40.5 | 41.5 | 3 |
| [64 MB segments, 1 push at a time, CPU of the machine while catching up](evidence/phase-8/wal-pushes.txt) | 65 % | 64 | 65 | 3 |
| [64 MB segments, 1 push at a time, memory of the pushes at most](evidence/phase-8/wal-pushes.txt) | 98 MB | 98 | 118 | 3 |
| [64 MB segments, 1 push at a time, memory left in the machine at least](evidence/phase-8/wal-pushes.txt) | 622 MB | 621 | 625 | 3 |
| [64 MB segments, 1 push at a time, longest commit of the small client](evidence/phase-8/wal-pushes.txt) | 1179 ms | 1167 | 1265 | 3 |
| [quiet database, 16 MB segments, written to the machine's disks every 10 s](evidence/phase-8/wal-switch.txt) | 17.9 MB | 17.8 | 18 | 3 |
| [quiet database, 16 MB segments, written to the server's disk every 10 s](evidence/phase-8/wal-switch.txt) | 40 MB | 38.3 | 40 | 3 |
| [quiet database, 16 MB segments, CPU for each push](evidence/phase-8/wal-switch.txt) | 0.3 s | 0.2 | 0.3 | 3 |
| [quiet database, 16 MB segments, sent to the bucket for each](evidence/phase-8/wal-switch.txt) | 15 kB | 8 | 21 | 3 |
| [quiet database, 64 MB segments, written to the machine's disks every 10 s](evidence/phase-8/wal-switch.txt) | 68.2 MB | 68.1 | 68.5 | 3 |
| [quiet database, 64 MB segments, written to the server's disk every 10 s](evidence/phase-8/wal-switch.txt) | 140 MB | 140 | 140 | 3 |
| [quiet database, 64 MB segments, CPU for each push](evidence/phase-8/wal-switch.txt) | 0.4 s | 0.4 | 0.4 | 3 |
| [quiet database, 64 MB segments, sent to the bucket for each](evidence/phase-8/wal-switch.txt) | 21 kB | 14 | 26 | 3 |
| [the build before, 16 MB segments, 1 push at a time, archived over load and catching up](evidence/phase-9/load-before-after.txt) | 11.5 MB/s | 11 | 11.8 | 3 |
| [the build before, 16 MB segments, 1 push at a time, archived during the load](evidence/phase-9/load-before-after.txt) | 8.9 MB/s | 8.1 | 9.2 | 3 |
| [the build before, 16 MB segments, 1 push at a time, archived after the load](evidence/phase-9/load-before-after.txt) | 12.3 MB/s | 11.8 | 12.6 | 3 |
| [the build before, 16 MB segments, 1 push at a time, the load took](evidence/phase-9/load-before-after.txt) | 41.3 s | 41.1 | 41.7 | 3 |
| [the build before, 16 MB segments, 1 push at a time, not in the bucket at most](evidence/phase-9/load-before-after.txt) | 1711 MB | 1694 | 1745 | 3 |
| [the build before, 16 MB segments, 1 push at a time, the oldest segment waited at most](evidence/phase-9/load-before-after.txt) | 128 s | 125 | 136.7 | 3 |
| [the build before, 16 MB segments, 1 push at a time, CPU used by all pushes](evidence/phase-9/load-before-after.txt) | 45.3 s | 44.8 | 45.5 | 3 |
| [the build before, 16 MB segments, 1 push at a time, CPU of the machine while catching up](evidence/phase-9/load-before-after.txt) | 50 % | 47 | 50 | 3 |
| [the build before, 16 MB segments, 1 push at a time, memory of the pushes at most](evidence/phase-9/load-before-after.txt) | 62 MB | 62 | 62 | 3 |
| [the build before, 16 MB segments, 1 push at a time, memory left in the machine at least](evidence/phase-9/load-before-after.txt) | 621 MB | 610 | 624 | 3 |
| [the build before, 16 MB segments, 1 push at a time, longest commit of the small client](evidence/phase-9/load-before-after.txt) | 1222 ms | 1210 | 1318 | 3 |
| [16 MB segments, 1 push at a time, archived over load and catching up](evidence/phase-9/load-before-after.txt) | 15.7 MB/s | 15.5 | 16 | 3 |
| [16 MB segments, 1 push at a time, archived during the load](evidence/phase-9/load-before-after.txt) | 12.5 MB/s | 12 | 13.6 | 3 |
| [16 MB segments, 1 push at a time, archived after the load](evidence/phase-9/load-before-after.txt) | 17.1 MB/s | 16.7 | 17.7 | 3 |
| [16 MB segments, 1 push at a time, the load took](evidence/phase-9/load-before-after.txt) | 41.7 s | 41.4 | 41.9 | 3 |
| [16 MB segments, 1 push at a time, not in the bucket at most](evidence/phase-9/load-before-after.txt) | 1544 MB | 1510 | 1577 | 3 |
| [16 MB segments, 1 push at a time, the oldest segment waited at most](evidence/phase-9/load-before-after.txt) | 86 s | 84.2 | 87.6 | 3 |
| [16 MB segments, 1 push at a time, CPU used by all pushes](evidence/phase-9/load-before-after.txt) | 44.2 s | 43.9 | 46 | 3 |
| [16 MB segments, 1 push at a time, CPU of the machine while catching up](evidence/phase-9/load-before-after.txt) | 60 % | 60 | 62 | 3 |
| [16 MB segments, 1 push at a time, memory of the pushes at most](evidence/phase-9/load-before-after.txt) | 61 MB | 61 | 61 | 3 |
| [16 MB segments, 1 push at a time, memory left in the machine at least](evidence/phase-9/load-before-after.txt) | 638 MB | 629 | 658 | 3 |
| [16 MB segments, 1 push at a time, longest commit of the small client](evidence/phase-9/load-before-after.txt) | 1215 ms | 1009 | 1482 | 3 |
| [push, a new segment, the build before](evidence/phase-9/push.txt) | 1164 ms | 1018 | 1337 | 10 |
| [push, a new segment, this build](evidence/phase-9/push.txt) | 766.5 ms | 627 | 1179 | 10 |
| [push, already saved, the same, the build before](evidence/phase-9/push.txt) | 303.5 ms | 266 | 635 | 10 |
| [push, already saved, the same, this build](evidence/phase-9/push.txt) | 651 ms | 562 | 691 | 10 |
| [push, already saved, another one, the build before](evidence/phase-9/push.txt) | 238.5 ms | 213 | 372 | 10 |
| [push, already saved, another one, this build](evidence/phase-9/push.txt) | 638 ms | 584 | 770 | 10 |
| [push, no gateway, the build before](evidence/phase-9/push.txt) | 141 ms | 90 | 150 | 3 |
| [push, no gateway, this build](evidence/phase-9/push.txt) | 547 ms | 475 | 582 | 3 |
<!-- bench:end -->
