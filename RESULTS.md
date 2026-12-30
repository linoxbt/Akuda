# Results

What backups, restores, archiving and forks cost, slow results included. Every number
comes from a recorded output that you can open, and every recorded run is in here.

**The setup:** virtax 0.1.23, Postgres 17.12 and WAL-G 3.0.10 on one Google Cloud
`n2-standard-4` server (4 CPUs, 16 GB, Ubuntu 26.04), and a real Cloudflare R2 bucket.
Each database had Akuda's default machine: **1 CPU and 1 GB of memory**. Measured on 27
and 28 December 2026, each benchmark alone on the server; only the port test ran beside
the storage one.

**An earlier build:** these runs used the build of commit `1f22b95`. Since then the role of
clients, the callers of a port and the checks around a restore have changed, and the
benchmarks were not run again. The port test was, see below. With today's build a
restore beside a running original first stops it.

## In short

| Question | Answer |
| --- | --- |
| How long does a restore take? | **55 s** for 1 GB and **2 min 30 s** for 5 GB, with every row compared afterwards. The target was under 5 minutes for 1 GB |
| What is lost when a server dies? | **1.5 to 7.6 s** of writes, in 11 runs with small rows. **76 s during a bulk load**, see below |
| What does archiving cost? | About **6%** of `pgbench` throughput, but the runs overlap |
| How long does a fork take? | **10 to 22 s**, by load |
| How long does its parent wait? | Its longest commit took **0.3 s** under light load, **0.5 s** (1.2 s at worst) under `pgbench`, and **6 s** (11 s at worst) during a bulk load, where it was already 5 s without a fork |
| What does it store? | About **80 MB of WAL an hour** at 50 `pgbench` transactions a second, and nothing for an idle database |

## The slow results

- **Archiving falls behind a bulk load.** 5 GB of random rows were loaded in 276 s. At
  that moment [188 segments](evidence/phase-5/bench-5gb.txt#L24), about 3 GB, were not in
  the bucket yet, and it took 268 s more until they were. Over the whole load, about 8 MB
  of WAL a second reached the bucket. `akuda status` shows how far behind a database is.
- **A server that dies during a bulk load loses more than a minute.** We
  [deleted one](evidence/phase-8/bulk-load.txt) in the middle of a 5 GB load, while a
  client committed small rows. 2,301 of its 6,196 rows were lost, the last 76.4 s, and
  2,740 of the 3,630 MB loaded so far. There were 0 holes. It was one run.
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

[The test](evidence/phase-7/port.txt), run again with the present build, used a second server in the same private network,
and no firewall rule was changed.

| The second server is | What it gets |
| --- | --- |
| On the list (`--from`) | A connection, and 96 rows confirmed in 5 s |
| On the list, with a wrong password | Refused by Postgres |
| Not on the list | No answer at all, in 4 of 4 tries on 2 ports, even with the right password |

"Not on the list" was tried by changing the list, with the same second server.

## Pushing WAL faster

Measurements only: Akuda still pushes one 16 MB segment at a time. The programs are those of
`55675f1`, in a machine of the default size, with 1 CPU and 1 GB.

**Where the time goes.** [One push](evidence/phase-8/wal-one.txt) of a segment that does not
compress takes 1,180 ms, the median of 10. The parts are medians too:

| Part of the push | Time |
| --- | --- |
| 8 questions to the bucket: does this object exist? | 390 ms |
| The bucket's answer, after everything was sent | 311 ms |
| Compress, encrypt and sign | 232 ms |
| Send, through the gateway | 211 ms |
| Start and end the programs | 33 ms |

Without the questions the same push takes 764 ms. They are WAL-G's own check that nothing is
overwritten, which the gateway already refuses.

**What the choices give.** The same [2 GB of random rows](evidence/phase-8/wal-pushes.txt), 3
runs each, medians. A small client committed 50 times a second meanwhile. The slowest of its
commits in any run is in brackets.

| | 1 push, as today | 2 at once | 4 at once | 8 at once | 64 MB segments, 1 push |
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
  ones in the bucket, and `akuda restore --latest` refuses such an archive today.
- 64 MB segments make a quiet database [write more](evidence/phase-8/wal-switch.txt): it still
  ends a segment every 10 s, and writes 68 MB to its disks each time instead of 18 MB, about
  435 GB a day more. Akuda does not support them: `akuda backup` fails, and the search for
  gaps counts 16 MB segments.

## Not measured

- Databases over 5 GB, and larger machines.
- Other clouds or server types.

## Run it yourself

On a server set up as in the [quick start](README.md#quick-start), with nothing else running:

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
<!-- bench:end -->
