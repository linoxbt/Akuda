# Akuda

Can a Postgres database on virtax lose its server and come back from the bucket
alone? This page shows what has been tested, how it went and what is still open.

| | Score |
| --- | --- |
| Failure tests | **20 of 20 passed** |
| Confirmed writes lost with the zero-loss mode | **0 of 49,824**, in 58 power cuts, and 0 in 3 deletions of a server |
| From the power cut to the next confirmed write, and nobody types anything | **9.8 s** in the middle, **12.2 s** at worst, in 25 cuts |
| Holes in restored data | **0**, in every restore that was verified |
| Writes lost with `--latest` when a database is destroyed under load | **8.1 s** at most, in 23 recorded runs, and ⚠️ **69 s** during a bulk load |
| From a deleted server to a verified database on a brand-new one | **281**, **249**, **288**, **289**, **321** and **276 s**, installation included |
| Rows lost when restoring to a chosen time | **0**, `--at` |
| Time to restore a small test database | **20.6 s** `--latest`, **18.3 s** `--at` |
| Time to restore 1 GB and 5 GB | **54.5 s** and **149.8 s**, medians of 3. The target for 1 GB was 5 minutes |
| Throughput with archiving on, against off | **553** against **591** transactions/s, about 6% less |
| Writes by a fork that reached its parent's archive | **0** |
| Secrets in the files or the history | **0** |

All passes are from real virtax machines, the real gateway and a real R2 bucket, on
Google Cloud `n2-standard-4` servers, from 2026-12-27 to 31. Everything that links to `phase-11` ran on the last build, `198e1dd`, unless [METHOD.md](METHOD.md) says otherwise, and what links to `phase-10` on `3c13981`, all on virtax 0.1.27. Everything before that ran on virtax 0.1.23. F8 used new servers, F10 and the port
test two, and the other tests one. Unit tests and rehearsals are marked. The times are from
[the last run](phase-11/phase2.txt), alone on the server, and were 26.3 and 24.5 s in [the run of Phase 7](phase-7/phase2.txt). With two other tests beside it they were
36.8 and 24.3 s [before](phase-6/phase2.txt). The loss was 7.56 s in [Phase 2](phase-2/phase2.txt),
7.30 s in [Phase 3](phase-3/phase2-again.txt), 7.25 s in [Phase 4](phase-4/phase2-again.txt),
2.97 s in [F10](phase-4/f10.txt) and 1.45 s in [F8](phase-5/f8-part-2.txt). In Phase 6 it was 7.25 s in [Phase 2](phase-6/phase2.txt), 3.72 s in [F10](phase-6/f10.txt) and 2.79 s in [F8](phase-6/f8-part-2.txt).
In Phase 7 it was 7.29 s in [Phase 2](phase-7/phase2.txt), 2.54 s in [F10](phase-7/f10.txt)
and 2.86 s in [F8](phase-7/f8-part-2.txt). In Phase 9 it was 5.74 s in [Phase 2](phase-9/phase2.txt),
2.93 s in [F10](phase-9/f10.txt) and 0.60 s in [F8](phase-9/f8-part-2.txt). In Phase 10 it was 5.29 s in
[Phase 2](phase-10/phase2.txt), 2.61 s in [F10](phase-10/f10.txt), 6.26 s in [F8](phase-10/f8-part-2.txt), and 8.07
and 0.05 s in two runs of the agent test, [here](phase-10/earlier/agent-unclear-wording.txt#L158) and [here](phase-10/agent.txt#L158).
With the last build it was 5.58 s in [Phase 2](phase-11/phase2.txt), 2.23 s in [F10](phase-11/f10.txt), 6.55 s in
[F8](phase-11/f8-part-2.txt) and 4.18 s when [both servers were deleted](phase-11/deleted-both.txt).

## Progress

| Phase | Goal | Status |
| --- | --- | --- |
| 0 | The ground: virtax does what the design needs | ✅ Complete |
| 1 | Data leaves the server | ✅ Complete |
| 2 | Data comes back | ✅ Complete |
| 3 | Ownership: create, recovery kit, status | ✅ Complete |
| 4 | Forks and drills | ✅ Complete |
| 5 | Clean server, benchmarks | ✅ Complete |
| 6 | Fixes after an audit, and every test again on the fixed build | ✅ Complete |
| 7 | Fewer limits: TLS, bucket locks, a second copy, alerts, `prune` and shorter waits during a fork are done | 🚧 In progress |
| 8 | What a bulk load costs, and what would make archiving faster. Measured only, nothing was built | ✅ Complete |
| 9 | WAL is uploaded without asking first whether it is there. Archiving is 36% faster, and every test was run again | ✅ Complete |
| 10 | An install with one line, tools for AI agents, and virtax 0.1.27. Every test was run again | ✅ Complete |
| 11 | The zero-loss mode, an option: a second server confirms every commit, and takes over by itself. Every failure test was run again without it | ✅ Complete |

## Failure tests

| Test | What we break | Result | What happened | Proof |
| --- | --- | --- | --- | --- |
| F1 | The uploader is killed half way | ✅ Pass | The segments are sent again. 521 of 521 rows restored | [output](phase-11/f1.txt) |
| F2 | A database is forked under load | ✅ Pass | The fork's writes get 403. The parent restores with 0 rows lost | [output](phase-11/f2.txt) |
| F3 | The same, with the guest service off | ✅ Pass | The parent is just as safe. WAL piles up in the fork until it restarts. One commit of the parent waited 1.60, 1.19 and 0.39 s in three runs alone, and 4.31, 4.26, 4.74 and 3.35 s beside F2. It was [**40.6 s**](phase-7/earlier/f3-40-seconds.txt) before a fix, see [RESULTS.md](../RESULTS.md#forks) | [output](phase-11/f3.txt), alone: [1](phase-7/f3-alone-1.txt), [2](phase-7/f3-alone-2.txt), [3](phase-7/f3-alone-3.txt) |
| F4 | A WAL segment is deleted from the bucket | ✅ Pass | The restore stops and names the segment. Times before the gap still work | [output](phase-11/f4.txt) |
| F5 | A WAL segment is corrupted | ✅ Pass | The restore fails, and no port leads to the result | [output](phase-11/f5.txt) |
| F6 | The gateway is away for 5 minutes | ✅ Pass | The database confirms 14,179 rows meanwhile. 15,633 of 15,633 restored | [output](phase-11/f6.txt) |
| F7 | The gateway stops during a restore | ✅ Pass | Nothing is promoted, and the original is started again. After a 31 s outage the restore goes on, 0 rows lost | [output](phase-11/f7.txt) |
| F8 | The server is deleted, and a clean one takes over | ✅ Pass | Google Cloud deletes the server and its disk under a writer. On a new server from the stock image, the one line of the README is pasted: ready after 208 s, restored in 32 s, 6.55 s lost, 0 holes. `--at` loses 0 rows | [loss](phase-11/f8-part-1.txt), [recovery](phase-11/f8-part-2.txt) |
| F9 | A time outside the window is asked for | ✅ Pass | Refused with the window, and nothing is made | [output](phase-11/f9.txt) |
| F10 | A server loses its power under load, and comes back after the restore | ✅ Pass | Restored on a second server in 21.3 s, with 2.23 s lost and 0 holes. The old server was started again after that and wrote only to its old lineage. Its writes to the new one got 403 | [output](phase-11/f10.txt) |
| F11 | The first server's power is cut under a writing client, 58 times | ✅ Pass | The second server takes over. 0 of 49,824 confirmed writes lost, 0 holes. By itself: 9.8 s from the cut to the next confirmed write, 12.2 s at worst. By command: 5.7 s from the command, 10.7 s at worst | by itself [1](phase-11/auto-cuts-1.txt), [2](phase-11/auto-cuts-2.txt), asleep [3](phase-11/auto-slept.txt), falling asleep [4](phase-11/auto-falling.txt), by command [1](phase-11/cuts-1.txt), [2](phase-11/cuts-2.txt) |
| F12 | A zero-loss database is forked, 20 times with the guest service and 20 without | ✅ Pass | The receiver got nothing from a fork. With the guest service the fork works normally. Without it each commit waits, and none is called saved. The original confirmed 66,485 rows, and waited 1.4 s at most | [with](phase-11/forks-on.txt), [without](phase-11/forks-off.txt) |
| F13 | The receiver dies, comes back, and the mode is switched off | ✅ Pass | Writes stop and `akuda status` says why. They go on by themselves with the receiver, or without the mode | [output](phase-11/receiver.txt) |
| F14 | The network between the servers is cut while both run | ✅ Pass | The second one takes over, by command and by itself. The first one confirmed no write after that | [by command](phase-11/network.txt), [by itself](phase-11/wrong-guess.txt) |
| F15 | The disk for the received WAL is full | ✅ Pass | Writes stop, `akuda status` names the disk, and they go on once there is room | [output](phase-11/disk.txt) |
| F16 | A takeover is killed at every step, or its server is reset there | ✅ Pass | 17 times by command and 7 by itself. It finished each time, with 0 rows lost | [by command](phase-11/kills.txt), [by itself](phase-11/auto-kills.txt) |
| F17 | Google Cloud deletes the first server, twice under small rows and once in the middle of a 5 GB load | ✅ Pass | 0 confirmed writes lost. In the load, clients waited ⚠️ **98.8 s**, because the server still answered after its database had stopped | [by itself](phase-11/deleted-rows.txt), [by command](phase-11/deleted-rows-command.txt), [the load](phase-11/deleted-load.txt) |
| F18 | Both servers are deleted at once | ✅ Pass | A new one restores from the bucket. 4.18 s lost, 0 holes | [output](phase-11/deleted-both.txt) |
| F19 | Postgres restarts, the network is away for 4 s, the server is busy, 10 times each | ✅ Pass | No takeover in 30 tries. After them a real power cut still starts one | [output](phase-11/alarms.txt) |
| F20 | The old server becomes the second one after a takeover | ✅ Pass | The database moves back with a second takeover. 0 rows lost over both | [output](phase-11/again.txt) |

## Features

| Feature | What is shown | Result | Proof |
| --- | --- | --- | --- |
| Backup without keys | A machine with no internet access archives to R2 and never holds the bucket keys | ✅ Pass | [output](phase-4/phase1-again.txt) |
| A client's role | The user `app` owns its database and is no superuser: it cannot run programs, read the encryption key or write archive files, also in a fork and after a restore. On the build before the fixes [the same test fails](phase-6/earlier/client-before-the-fixes.txt) | ✅ Pass | [output](phase-11/client.txt) |
| TLS | From a second server: the printed line connects with TLS 1.3. No TLS, somebody else's certificate, a wrong name and the fork's port are refused. A recording of 27 packets holds none of the text. The same root certificate works after a restart and a restore. On the build before [the same test fails](phase-7/tls-before.txt) | ✅ Pass | [output](phase-11/tls.txt) |
| A stolen bucket key | With the real key, every locked object of a database refuses to be deleted or overwritten. With its record deleted or false, it restores with 0 rows lost. False backups are passed over with `--stored-before`. On the build before [the same test fails](phase-7/lock-before.txt) | ✅ Pass | [output](phase-11/lock.txt) |
| A second bucket, alerts, `prune` | Everything is deleted from the first bucket, and the database restores from the second with 0 holes. A failed drill and a stopped archive each raise an alert. After `prune` the start of the window and the latest state still restore. On the build before [the same test fails](phase-7/copy-before.txt) | ✅ Pass | [output](phase-11/copy.txt) |
| WAL uploads | A segment that is saved already succeeds if it is the same. With other content it fails, and the object is unchanged. An upload whose answer was lost succeeds on the second try. A fork gets 403, and without a gateway Postgres tries again | ✅ Pass | [output](phase-10/push.txt) |
| WAL is written once | 671 MB of WAL cost 684 MB of writes, and [1,304 MB before the fix](phase-7/walwrites-before.txt) | ✅ Pass | [output](phase-7/walwrites.txt) |
| One-line install | On a server from the stock image, in 173 s. A wrong key is refused, and nothing is kept of it. When all is done, the line says so and changes nothing. `create`, `status`, `fork` and `drill` work after it | ✅ Pass | [output](phase-10/install.txt) |
| The install, interrupted | Stopped with Ctrl-C three times and by a cut connection twice, in each of its parts. The same line then goes on to the end. Before two fixes [it did not](phase-10/earlier/install-stopped-1.txt) | ✅ Pass | [output](phase-10/install-stopped.txt) |
| The install by hand | The steps of the guide, pasted into a new server. Steps 1 to 4 took 208 s | ✅ Pass | [output](phase-10/install-by-hand.txt) |
| A reboot | The gateway runs from `/opt/akuda` before and after, the same database runs again, and archiving goes on | ✅ Pass | [output](phase-10/reboot.txt) |
| Memory | A database and its fork each stay within their 1 GiB. One that is larger than what is free is refused, and nothing is made | ✅ Pass | [output](phase-10/memory.txt) |
| Tools for AI agents | From another computer, over SSH, with the official Python client. `fork` and `restore` exist only with their flags. A restore never replaces a running database, in 4 tries. Nothing that was there before was gone afterwards. No key or password was in any answer. A restore finished after its client had been killed | ✅ Pass | [output](phase-10/agent.txt) |
| One sentence to an AI agent | It checked the database, backed it up and rehearsed a restore, in 29 s, with nothing but the tools | ✅ Pass | [output](phase-10/agent-claude.txt) |
| Broken rules | Ten safety rules of the zero-loss mode are broken on purpose, one at a time. A unit test noticed each | ✅ Pass (unit test) | [output](phase-11/broken-rules.txt) |
| The fork test on GitHub | F3 on a free runner with virtax and an S3 server in place of R2, so a rehearsal. 5 times in a row | ✅ Pass (rehearsal) | [workflow](../.github/workflows/f3.yml) |
| `akuda restore` | `--latest` and `--at` both work. A wrong key or a wrong time fails and changes nothing. Beside a running original it refuses, unless `--replace` is given | ✅ Pass | [output](phase-11/phase2.txt) |
| `akuda create`, kit, `status` | Goes on after two `kill -9`, never overwrites a kit, tells PROTECTED, LAGGING and UNPROTECTED apart. `--from` or `--public` must be given, and `--replace` under a writing client lost 0 rows | ✅ Pass | [output](phase-11/create.txt) |
| `akuda drill`, `backup` | A drill restores, checks and removes itself, and can only read. Scheduled backups work | ✅ Pass | [output](phase-11/drill.txt) |
| The port over the internet | From `akuda-3` to `akuda-1`'s public address, through one firewall rule for that address and port. TLS 1.3 works, no TLS is refused, and an address that is not on Akuda's list gets no answer. The rule existed for 127 s, and the rules are as before. On virtax 0.1.23, not repeated | ✅ Pass | [output](phase-7/internet.txt) |
| The database's port | A second server connects over the private network. When it is not on the list it gets no answer. No firewall rule was changed | ✅ Pass | [output](phase-11/port.txt) |
| Unit tests | All packages, with vet and the race detector | ✅ Pass (unit test) | [output](phase-11/make-verify.txt) |
| Unit tests on any network | All of them in a network without a way out, in one that refuses every connection and in one that never answers. The test of the standby that is made ready early, 20 times in each | ✅ Pass (unit test) | [all](phase-11/any-network.txt), [20 times](phase-11/standby-ready-20.txt) |
| The fixes | 16 new tests of the commands, with a virtax and a bucket that are fakes, `make evidence` given bad results, and a search for known vulnerabilities: each fails before the fixes and passes after | ✅ Pass (unit test) | [output](phase-6/before-fixes.txt) |

## Benchmarks

[RESULTS.md](../RESULTS.md) explains them and has every measurement. The first seven used the build of
`1f22b95`, from before the fixes, and were not run again. The next four are from Phase 8 and used `55675f1`, the last three from Phase 9 and `143d071` or its program for uploads, see [METHOD.md](METHOD.md). All ran on virtax 0.1.23.

| Benchmark | Result | Proof |
| --- | --- | --- |
| Restore, 1 GB | 54.5 s, slowest 55.0 s. Every row is back | [output](phase-5/bench-1gb.txt) |
| Restore, 5 GB | 149.8 s, slowest 164.7 s. Every row is back | [output](phase-5/bench-5gb.txt) |
| Archiving during a 5 GB bulk load | ⚠️ **Slow:** 188 segments behind at the end, and 268 s to catch up | [output](phase-5/bench-5gb.txt) |
| `pgbench`, archiving on and off | 553 and 591 transactions/s. The runs overlap | [output](phase-5/bench-pgbench.txt) |
| Fork | 9.6 s under light load, 16.1 s under `pgbench`, 21.5 s during a bulk load | [output](phase-5/bench-fork.txt) |
| Longest commit of the parent during a fork | 0.3 s, 0.5 s, and ⚠️ **6.2 s** during a bulk load, where it was 4.9 s before the fork | [output](phase-5/bench-fork.txt) |
| WAL stored per hour | 0 MB idle, 1.0 MB at 1 row/s, 83.5 MB at 50 transactions/s | [output](phase-5/bench-storage.txt) |
| A server deleted during a 5 GB load | ⚠️ **76.4 s lost**, 2,301 of 6,196 small rows and 2,740 of 3,630 MB, 0 holes. Restored in 79.4 s | [output](phase-8/bulk-load.txt) |
| One push of a 16 MB segment | 1,180 ms, 390 of them for 8 questions whether the object exists | [output](phase-8/wal-one.txt) |
| 1, 2, 4 and 8 pushes at once, and 64 MB segments | 11.7, 16.7, 19.5 and 20.3 MB/s, and 18.7 MB/s. More pushes also slow the load | [output](phase-8/wal-pushes.txt) |
| 64 MB segments on a quiet database | ⚠️ 68 MB written every 10 s instead of 18 MB, and `akuda backup` fails | [output](phase-8/wal-switch.txt) |
| Archiving 2 GB, before and after the faster uploads | 11.5 and **15.7 MB/s**, 3 runs each | [output](phase-9/load-before-after.txt) |
| One push, before and after | 1,164 and **767 ms**. One that is refused at first takes 0.35 to 0.4 s longer than before | [output](phase-9/push.txt) |
| A server deleted during a 5 GB load, again | ⚠️ **68.6 s lost**, 2,149 of 6,306 small rows and 2,330 of 3,500 MB, 0 holes. Restored in 95.1 s | [output](phase-9/bulk-load.txt) |
| The zero-loss mode, one commit | ⚠️ **2.83 ms** with it and 0.68 without. 99% are under 4.74 and 1.51 ms | [output](phase-11/price.txt) |
| The zero-loss mode, `pgbench` with 8 clients | ⚠️ **380** and 496 transactions/s, 23% less | [output](phase-11/price.txt) |
| The same commit in the 5 s in which the second server's copy falls asleep | ⚠️ 99% are under **209 to 440 ms**, the longest took 680 ms. Before and after it, 99% are under 3.6 to 7.5 ms | [output](phase-11/asleep.txt) |
| 100 sleeps of a standby | About 0.26 GiB of virtax's pool each, until the copy is removed | [output](phase-11/pool.txt) |
| 1,000 sleeps of a machine that writes nothing | No failure | [output](phase-11/wakes.txt) |

## Platform checks

| Test | What is shown | Result | Proof |
| --- | --- | --- | --- |
| T1 | The server runs virtax, and its nodes are alive | ✅ Pass | [output](phase-0/t1.txt) |
| T2 | A fork gets its own machine ID | ✅ Pass | [output](phase-0/t2.txt) |
| T2b | A fork cannot pass as its parent by using its address | ✅ Pass | [output](phase-0/t2b.txt) |
| T3 | A machine without internet access reaches R2 only through the gateway | ✅ Pass | [output](phase-0/t3.txt) |
| T4 | A 224 MB backup goes up and comes down identical | ✅ Pass | [output](phase-0/t4.txt) |
| T5 | Postgres keeps its rows over a stop and start | ✅ Pass | [output](phase-0/t5.txt) |
| T6 | A 10 GiB disk copied block by block is identical and boots | ✅ Pass | [output](phase-0/t6.txt) |

## Not proven yet

- **Other clouds and systems.** All servers were Google Cloud `n2-standard-4`
  with Ubuntu 26.04. A script pasted the commands, not a person new to Akuda.
- **Databases over 5 GB**, and a database disk that runs full.
- **The zero-loss mode outside one Google Cloud zone**, with larger machines, or with more than one database at once.
- **`akuda status` on a server that came back.** It says LAGGING for a database that
  is safe on another server, because it sees only its own machines.

Losing a few seconds with `--latest` is expected: Postgres hands over WAL at least every
10 seconds, and what had not reached the bucket is gone with the server.

## Runs that failed

Every failed run that was recorded is kept. None lost committed data that was in
the bucket or let a machine do what it may not. Times are UTC.

**Eight were faults in Akuda, and all eight are fixed:**

| Run | What went wrong | Fix |
| --- | --- | --- |
| Create, 15:06, [log](phase-3/earlier/postgres-as-process-1.txt) | Postgres was process 1. When `akuda create` was killed it restarted, and archiving waited up to 60 s | A shell stays process 1 |
| F7, before 15:16, [output](phase-3/earlier/f7-failed-long-restart.txt) | The gateway was back after 30.8 s, but the restore gave up after 30 s. Nothing was promoted | Retries over 63 s |
| F2, 16:16, [output](phase-4/earlier/f2-failed-inherited-upload.txt) | A fork inherited an upload that hung, and 47 segments waited in it. The gateway let nothing through. The test's client also had too little time to connect | The guest service ends such uploads. The client gets 4 s |
| Phase 7, copy, [126 s](phase-7/earlier/copy-failed-short-wait.txt) and [187 s](phase-7/earlier/copy-failed-hidden-write.txt) | A false object had the name of the next segment. `akuda status` took that segment for saved and said PROTECTED, while Postgres still held it. The alert came minutes late, and an idle database might never have been reported | Every segment that Postgres still holds counts as not saved. The test wants the alert within 90 s |
| Phase 10, install stopped half way, [output](phase-10/earlier/install-stopped-1.txt) | The installer of virtax had been stopped while it had taken the server out of service, and it stayed that way. The next run of the line ended with "no worker can take machines now" | `install.sh` puts the server back into service |
| The same run | It also left a half-made second Postgres disk, and a network | `install.sh` removes both before it goes on |
| Phase 11, after 23:00 on 30 December, a takeover after [a long run](phase-11/earlier/alarms-64-segments.txt) | **It passed, but too slowly:** 19.3 s from the cut to the next confirmed write. The standby woke only once 64 segments waited, and about 30 had to be replayed | It wakes at 8, and every power cut test fails at 15 s |
| Phase 11, power cut while the standby falls asleep, [output](phase-11/earlier/auto-falling-18-seconds.txt) | 18.3 s. Falling asleep took 15 s on a slow disk, and the takeover waited for it | It is stopped at once and started, and made ready after 2 s of silence |

**The others were in the tests and in one build script:**

| Run | What went wrong | Fix |
| --- | --- | --- |
| T2b, 11:53, [output](phase-0/earlier/t2b-failed-control.txt) | The control hung up too early, so "no answer" proved nothing | Wait for the answer |
| T5, 11:53, [output](phase-0/earlier/t5-failed.txt) | virtax machines have no `/dev/disk/by-id` | Read `/sys/block/vd*/serial` |
| T5, 11:57, [output](phase-0/earlier/t5.txt) | **Reported as a pass, but it never printed `T5 PASS`.** The rows were right; the script stopped before its verdict | Found by recording exit codes |
| T5, 14:23, [output](phase-0/earlier/t5-failed-before-verdict.txt) | The same fault, now seen as exit code 1 | Read the log from stderr too |
| T3, 14:22, [output](phase-0/earlier/t3-failed-control.txt) | The control needed HTTPS, which busybox cannot do | Test a TCP connection |
| Boot disk, 14:00, no output kept | The build script read a wrong download address | Read the address correctly |
| Phase 1, 14:02, [output](phase-1/earlier/phase1-weak-checks.txt) | It passed, but three checks were weak | Stronger checks for keys and for foreign writes |
| Create, before 15:01, [output](phase-3/earlier/create-failed-password-check.txt) | The password was checked from inside the machine, where Postgres trusts everyone | Connect over the network |
| Create, before 15:11, [output](phase-3/earlier/create-failed-exit-code-check.txt) | virtax keeps no exit code for a machine stopped on request | Check the state and the log |
| F6 and F7 in Phase 3, [F6](phase-3/f6.txt), [F7](phase-3/f7.txt) | They passed, but "the gateway was away ...: no" reads like a failure, and it was asked only once | Ask during the whole outage, with clear wording |
| Create, 16:22, [output](phase-4/earlier/create-failed-port-counted.txt) | The test did not expect the port that `create` adds | Expect exactly that port |
| Phase 2, 16:35, [output](phase-4/earlier/phase2-failed-beside-f5.txt) | It counted the processes of F5, which ran beside it | Record it alone |
| Create and F5, 16:32 and 16:35, [create](phase-4/earlier/create-left-a-record.txt), [F5](phase-4/earlier/f5-left-copies.txt) | They passed, but said that nothing was left in the bucket while 81 objects were. The Create run of 16:22 had left one more | The cleanup finds them, and they are deleted |
| F8, 20:42, [output](phase-5/earlier/f8-part-1-exit-code.txt) | All checks passed, but the exit code was 1: the script's end tried to stop a tunnel that had died with the server | Ignore a tunnel that is gone. All of F8 was run again |
| F8, 20:47, [output](phase-5/earlier/f8-left-an-object.txt) | The recovery worked, with 2.72 s lost and 0 holes, but one object was left in the bucket: the record of a fork that had died with the server | Note every machine before the loss. All of F8 was run again |
| F8, 20:55, [output](phase-5/earlier/f8-unbound-variable.txt) | A missing quote in the notes of part 1 stopped part 2 before it made anything | Quote them. Part 2 was run again on the same loss |
| Phase 3, all runs | They checked the server for leftovers but not the bucket, where 111 of their objects were | Check both. The objects are deleted |

In Phase 6, on 28 December:

| Run | What went wrong | Fix |
| --- | --- | --- |
| Client, 09:16, [output](phase-6/earlier/client-before-the-fixes.txt) | **Meant to fail.** It is the new test on the build before the fixes, where a client was a superuser and could run programs and put a junk file into the archive | The role `app` |
| `make verify`, 09:12, [output](phase-6/earlier/make-verify-failed-race-in-a-test.txt) | The race detector found that new tests changed their fake bucket while it was in use. Akuda itself was not involved | The tests take the lock |
| Before and after, 09:17, [output](phase-6/earlier/before-fixes-failed-unfinished-recordings.txt) | The test of `make evidence` also read recordings that were not finished | It reads only committed ones |
| F8, 09:51, [part 1](phase-6/earlier/f8-part-1-failed-objects-of-stopped-tests.txt), [part 2](phase-6/earlier/f8-part-2-of-the-failed-part-1.txt) | The bucket was not empty before the test: two tests that had been stopped by hand at 09:16 had left 14 objects. The recovery itself worked, with 3.80 s lost and 0 holes | The objects are deleted. All of F8 was run again |
| Phase 7, create, [output](phase-7/earlier/create.txt) | The test wanted a recovery kit without the new key for certificates | The test wants it now |
| Phase 7, Phase 2 restore, [output](phase-7/earlier/phase2.txt) | It counts the `vx` log followers on the whole server, and three other tests ran beside it | It runs alone, and none was left |
| Phase 7, copy, [output](phase-7/earlier/copy-failed-owner-remembered.txt) | The test deleted a machine's record to stop its archiving, but the gateway remembers owners until it restarts | The test blocks the archive with a forged object |
| Phase 7, F3, [output](phase-7/earlier/f3-alone-failed-inherited-upload.txt) | The fork woke with an upload under way that hung, so its archiver did not try again within the test's 60 s. Nothing was let through | The test ends such an upload first, as the guest service would |
| Phase 7, internet, [first](phase-7/earlier/internet-failed-unknown-option.txt), [second](phase-7/earlier/internet-failed-no-permission.txt) | An option that `create` does not have, then a Google account that may not make firewall rules | The project's owner makes the rule |
| Phase 7, F2 and F3 on the build before the fix, 9 runs linked in [RESULTS.md](../RESULTS.md#forks) | They end with exit code 1, because the programs were newer than the boot disk under test. In one, F3 alone run 2, the upload above hung too | They are kept for their times |
| Phase 8, several pushes, [output](phase-8/earlier/wal-pushes-pool-full.txt) | In its 15th run, after about 14 loads of 2 GB into the same two databases, virtax's storage pool of 100 GiB was full. Writes to existing disks then wait, with no error, and Postgres stood still for over an hour until the test was ended by hand. The space came back when the disks were removed | New databases for every round, and the free space is printed before each run |
| Phase 8, 64 MB segments, [output](phase-8/earlier/wal-switch-wrong-kit.txt) | **It ended as a pass, but two steps proved nothing:** `restore` and `drill` were given a recovery kit that did not exist. The measurements were right | The test uses the right file |
| Phase 9, uploads, [output](phase-9/earlier/push-failed-short-outage.txt) | The second outage of the gateway ended before the test had asked it three times. Everything about the uploads passed | The test waits for five questions |
| Phase 9, uploads, [output](phase-9/earlier/push-failed-exit-code.txt) | Every check passed, but the exit code was 1: the test kept the last push's exit code under a name that the shared cleanup reads as the test's own | Another name. It was run again with the same programs |
| Phase 10, install, [output](phase-10/earlier/install-1.txt) | The install itself worked, in 201 s. The test expected a word from `akuda drill` that it does not print | The test expects the right one |
| Phase 10, F3 alone, [first](phase-10/earlier/f3-alone-1-failed-asked-too-early.txt), [second](phase-10/earlier/f3-alone-2-failed-asked-too-early.txt) | Everything of the fork was refused, and 0 rows were lost. The test asked Postgres for its count of failed uploads after the first refusal, and Postgres counts only after the second try | The test waits up to 20 s for the count |
| Phase 10, port, [output](phase-10/earlier/port-failed-gcloud-without-account.txt) | The stock image has `gcloud` without an account, and the script stopped there before it made anything | It then leaves the firewall rules to whoever runs it. They were compared from `akuda-1` before and after, and were the same |
| Phase 10, agent tools, [output](phase-10/earlier/agent-unclear-wording.txt) | It passed, but `drill works: False` reads like a failure. It meant "was it refused?" | Clear wording, and recorded again |
| Phase 11, forks, [first](phase-11/earlier/forks-on-text-not-found.txt), [second](phase-11/earlier/forks-on-renamed-file.txt) | The test did not find the original's text at the receiver. In the second run a WAL file got its final name while the test read it. The cause of the first is not proven. No confirmed row was missing in either | The test reads again, and also looks in the restored database |
| Phase 11, power cuts, [output](phase-11/earlier/auto-cuts-1-leftover.txt) | A run that had been stopped by hand had left its database behind | It was removed, and the test run again |
| Phase 11, [TLS](phase-11/earlier/tls-no-ssh.txt), [port](phase-11/earlier/port-no-ssh.txt), [F10](phase-11/earlier/f10-no-ssh.txt) | The new server that ran them had no ssh to the other one | It got a key |
| Phase 11, F8, [part 1](phase-11/earlier/f8-part-1-object-left.txt) | One object was in the bucket before the test. **The test that deletes both servers had left it**, the record of the standby's machine, although it had reported that nothing was left | It was removed. F8 was run again on new servers |
| Phase 11, power cuts, [first](phase-11/earlier/auto-falling-system-updates.txt), [second](phase-11/earlier/auto-cuts-1-system-updates.txt) | Ubuntu's automatic updates began on the new server and restarted virtax's worker 8 times, so a command of `akuda` got no answer. The database went on. The second run failed because of what the first had left | The updates were finished first. It is in the [limits](../docs/LIMITS.md) |
| Phase 11, a unit test, [output](phase-11/earlier/standby-ready-refused.txt) | `TestAutoMakesTheStandbyReady` failed on two other computers. It counted on an address that never answers, and their networks refused for it, which counts as an answer. The recording repeats that on a network that refuses. Akuda itself was not involved | The test has a listener of its own that never answers |

In Phase 10 one recording of the interrupted install was stopped by hand and not kept: it was
downloading the installer from before the fixes, because the fixes had not been pushed yet.
Trials of the agent and memory tests while they were being written are not kept either. The
memory test also ran once on virtax 0.1.23, unrecorded, with the same behaviour but a less
clear message.

The runs of F3 alone, the pairs of F2 and F3, and the WAL writes in Phase 7 used the build of
`645ff52`. `55675f1`, the last build of Phase 7, differs from it in one query of `akuda status`.

One pair of F2 and F3 on the new build, with 2.59 s in each, was recorded and then overwritten
by mistake. It was run again.

## All outputs

- **Phase 0:** [T1](phase-0/t1.txt), [T2](phase-0/t2.txt), [T2b](phase-0/t2b.txt), [T3](phase-0/t3.txt), [T4](phase-0/t4.txt), [T5](phase-0/t5.txt), [T6](phase-0/t6.txt)
- **Phase 1:** [Phase 1](phase-1/phase1.txt), [boot disk](phase-1/boot-disk.txt), [gateway rules](phase-1/gateway-policy.txt), [unit tests](phase-1/unit-tests.txt)
- **Phase 2:** [Phase 2](phase-2/phase2.txt), which lost 7.56 s with `--latest` and 0 rows with `--at`, with 0 holes in both
- **Phase 3:** [create](phase-3/create.txt), [F1](phase-3/f1.txt), [F4](phase-3/f4.txt), [F5](phase-3/f5.txt), [F6](phase-3/f6.txt), [F7](phase-3/f7.txt), [F9](phase-3/f9.txt), [Phase 1 again](phase-3/phase1-again.txt), [Phase 2 again](phase-3/phase2-again.txt), [boot disk](phase-3/boot-disk.txt), [unit tests](phase-3/unit-tests.txt)
- **Phase 4:** the outputs linked above, the [boot disk](phase-4/boot-disk.txt), and the [rehearsal of F10 on one server](phase-4/f10-rehearsal.txt), which does not count
- **Phase 5:** F8, [part 1](phase-5/f8-part-1.txt) and [part 2](phase-5/f8-part-2.txt), the benchmarks and the port test linked above, and the [boot disk](phase-5/boot-disk.txt)
- **Phase 6:** the outputs linked above, and the [boot disk](phase-6/boot-disk.txt). The older passes of Phases 3 to 5 are kept
- **Phase 7, TLS:** [TLS](phase-7/earlier/tls-tls-build.txt), [before it](phase-7/tls-before.txt), [client](phase-7/earlier/client-tls-build.txt), [create](phase-7/earlier/create-tls-build.txt), [drill](phase-7/earlier/drill-tls-build.txt), [restore](phase-7/earlier/phase2-tls-build.txt), [port](phase-7/earlier/port-tls-build.txt), [F2](phase-7/earlier/f2-before-the-fix.txt), [F3](phase-7/earlier/f3-40-seconds.txt), [make verify](phase-7/earlier/make-verify-tls.txt)
- **Phase 7, backups you can rely on:** [stolen key](phase-7/earlier/lock-e7599c2.txt), [the same on `645ff52`](phase-7/earlier/lock-first-pass.txt), [before it](phase-7/lock-before.txt), [second copy, alerts and prune](phase-7/earlier/copy-e7599c2.txt), [before it](phase-7/copy-before.txt), [create](phase-7/earlier/create-e7599c2.txt) and [drill](phase-7/earlier/drill-e7599c2.txt) on the same build, [make verify](phase-7/earlier/make-verify-e7599c2.txt)
- **Phase 7, forks:** F3 alone [1](phase-7/f3-alone-1.txt), [2](phase-7/f3-alone-2.txt), [3](phase-7/f3-alone-3.txt); F2 and F3 at once [1](phase-7/f2-with-f3-1.txt) and [1](phase-7/f3-with-f2-1.txt), [2](phase-7/f2-with-f3-2.txt) and [2](phase-7/f3-with-f2-2.txt), [3](phase-7/f2-with-f3-3.txt) and [3](phase-7/f3-with-f2-3.txt); [WAL writes](phase-7/walwrites.txt), [before the fix](phase-7/walwrites-before.txt)
- **Phase 7, everything again on the last build, `55675f1`:** [F1](phase-7/f1.txt), [F2](phase-7/f2.txt), [F3](phase-7/f3.txt), [F4](phase-7/f4.txt), [F5](phase-7/f5.txt), [F6](phase-7/f6.txt), [F7](phase-7/f7.txt), [F8 part 1](phase-7/f8-part-1.txt), [part 2](phase-7/f8-part-2.txt), [F9](phase-7/f9.txt), [F10](phase-7/f10.txt), [create](phase-7/create.txt), [drill](phase-7/drill.txt), [client](phase-7/client.txt), [restore](phase-7/phase2.txt), [TLS](phase-7/tls.txt), [port](phase-7/port.txt), [stolen key](phase-7/lock.txt), [second copy, alerts and prune](phase-7/copy.txt), [make verify](phase-7/make-verify.txt). None of these runs failed. [The port over the internet](phase-7/internet.txt) was tested on the build of `645ff52`
- **Phase 8, bulk loads:** [a server deleted during a load](phase-8/bulk-load.txt), [one push](phase-8/wal-one.txt), [several pushes](phase-8/wal-pushes.txt), [64 MB segments](phase-8/wal-switch.txt)
- **Phase 9, faster uploads, and everything again on `143d071`:** [uploads](phase-9/push.txt), [2 GB before and after](phase-9/load-before-after.txt), [a server deleted during a load](phase-9/bulk-load.txt), [F1](phase-9/f1.txt), [F2](phase-9/f2.txt), [F3](phase-9/f3.txt), [F4](phase-9/f4.txt), [F5](phase-9/f5.txt), [F6](phase-9/f6.txt), [F7](phase-9/f7.txt), F8 [part 1](phase-9/f8-part-1.txt) and [part 2](phase-9/f8-part-2.txt), [F9](phase-9/f9.txt), [F10](phase-9/f10.txt), [Phase 2](phase-9/phase2.txt), [create](phase-9/create.txt), [drill](phase-9/drill.txt), [client](phase-9/client.txt), [TLS](phase-9/tls.txt), [port](phase-9/port.txt), [stolen key](phase-9/lock.txt), [second copy](phase-9/copy.txt), [unit tests](phase-9/make-verify.txt)
- **Phase 10, on virtax 0.1.27, everything on `3c13981`:** [one-line install](phase-10/install.txt), [interrupted](phase-10/install-stopped.txt), [by hand](phase-10/install-by-hand.txt), [reboot](phase-10/reboot.txt), [memory](phase-10/memory.txt), [agent tools](phase-10/agent.txt), [one sentence to an agent](phase-10/agent-claude.txt), [F1](phase-10/f1.txt), [F2](phase-10/f2.txt), [F3](phase-10/f3.txt), [F4](phase-10/f4.txt), [F5](phase-10/f5.txt), [F6](phase-10/f6.txt), [F7](phase-10/f7.txt), F8 [part 1](phase-10/f8-part-1.txt) and [part 2](phase-10/f8-part-2.txt), [F9](phase-10/f9.txt), [F10](phase-10/f10.txt), [Phase 2](phase-10/phase2.txt), [create](phase-10/create.txt), [drill](phase-10/drill.txt), [client](phase-10/client.txt), [TLS](phase-10/tls.txt), [port](phase-10/port.txt), [stolen key](phase-10/lock.txt), [second copy](phase-10/copy.txt), [uploads](phase-10/push.txt), [unit tests](phase-10/make-verify.txt). F3 alone [1](phase-10/f3-alone-1.txt), [2](phase-10/f3-alone-2.txt), [3](phase-10/f3-alone-3.txt), and F2 and F3 at once again, [2](phase-10/f2-with-f3-2.txt) and [2](phase-10/f3-with-f2-2.txt), [3](phase-10/f2-with-f3-3.txt) and [3](phase-10/f3-with-f2-3.txt)
- **Phase 11, the zero-loss mode, on `198e1dd`:** [cuts, by itself 1](phase-11/auto-cuts-1.txt), [2](phase-11/auto-cuts-2.txt), [asleep](phase-11/auto-slept.txt), [falling asleep](phase-11/auto-falling.txt), [by command 1](phase-11/cuts-1.txt), [2](phase-11/cuts-2.txt), [forks](phase-11/forks-on.txt), [without the guest service](phase-11/forks-off.txt), [receiver](phase-11/receiver.txt), [network](phase-11/network.txt), [wrong guess](phase-11/wrong-guess.txt), [full disk](phase-11/disk.txt), [killed](phase-11/kills.txt), [killed, by itself](phase-11/auto-kills.txt), [deletion 1](phase-11/deleted-rows.txt), [2](phase-11/deleted-rows-command.txt), [in a load](phase-11/deleted-load.txt), [both servers](phase-11/deleted-both.txt), [false alarms](phase-11/alarms.txt), [there and back](phase-11/again.txt), [price](phase-11/price.txt), [broken rules](phase-11/broken-rules.txt)
- **Phase 11, without the mode, on `198e1dd`:** [F1](phase-11/f1.txt), [F2](phase-11/f2.txt), [F3](phase-11/f3.txt), [F4](phase-11/f4.txt), [F5](phase-11/f5.txt), [F6](phase-11/f6.txt), [F7](phase-11/f7.txt), [F8 part 1](phase-11/f8-part-1.txt), [part 2](phase-11/f8-part-2.txt), [F9](phase-11/f9.txt), [F10](phase-11/f10.txt), [restore](phase-11/phase2.txt), [create](phase-11/create.txt), [drill](phase-11/drill.txt), [client](phase-11/client.txt), [TLS](phase-11/tls.txt), [port](phase-11/port.txt), [stolen key](phase-11/lock.txt), [second copy](phase-11/copy.txt)
- **Phase 11, on earlier builds:** [by hand, before the mode was built](phase-11/by-hand.txt), [100 sleeps](phase-11/pool.txt), [1,000 sleeps](phase-11/wakes.txt), [killed 1](phase-11/kills-1.txt), [2](phase-11/kills-2.txt), [with a reset](phase-11/kills-reset.txt). Older passes that were run again: on `f3141e5`, [again](phase-11/earlier/again-f3141e5.txt), [alarms](phase-11/earlier/alarms-f3141e5.txt), [auto-cuts-1](phase-11/earlier/auto-cuts-1-f3141e5.txt), [auto-cuts-2](phase-11/earlier/auto-cuts-2-f3141e5.txt), [auto-falling](phase-11/earlier/auto-falling-f3141e5.txt), [auto-kills](phase-11/earlier/auto-kills-f3141e5.txt), [auto-slept](phase-11/earlier/auto-slept-f3141e5.txt), [cuts-1](phase-11/earlier/cuts-1-f3141e5.txt), [cuts-2](phase-11/earlier/cuts-2-f3141e5.txt), [disk](phase-11/earlier/disk-f3141e5.txt), [kills](phase-11/earlier/kills-f3141e5.txt), [network](phase-11/earlier/network-f3141e5.txt), [receiver](phase-11/earlier/receiver-f3141e5.txt), [wrong-guess](phase-11/earlier/wrong-guess-f3141e5.txt); before the standby was made ready early, [again](phase-11/earlier/again-before-early-wake.txt), [alarms](phase-11/earlier/alarms-before-early-wake.txt), [auto-cuts-1](phase-11/earlier/auto-cuts-1-before-early-wake.txt), [auto-cuts-2](phase-11/earlier/auto-cuts-2-before-early-wake.txt), [auto-kills](phase-11/earlier/auto-kills-before-early-wake.txt), [auto-slept](phase-11/earlier/auto-slept-before-early-wake.txt), [cuts-1](phase-11/earlier/cuts-1-before-early-wake.txt), [cuts-2](phase-11/earlier/cuts-2-before-early-wake.txt), [disk](phase-11/earlier/disk-before-early-wake.txt), [kills](phase-11/earlier/kills-before-early-wake.txt), [network](phase-11/earlier/network-before-early-wake.txt), [receiver](phase-11/earlier/receiver-before-early-wake.txt), [wrong-guess](phase-11/earlier/wrong-guess-before-early-wake.txt); when it still slept through 64 segments, [alarms](phase-11/earlier/alarms-64-segments.txt), [auto-cuts-1](phase-11/earlier/auto-cuts-1-64-segments.txt), [auto-cuts-2](phase-11/earlier/auto-cuts-2-64-segments.txt), [auto-kills](phase-11/earlier/auto-kills-64-segments.txt), [wrong-guess](phase-11/earlier/wrong-guess-64-segments.txt)

[commits.md](commits.md) connects the commit IDs in the outputs to those on
`main`; the code is the same. [METHOD.md](METHOD.md) explains how each file is
recorded and checked for secrets.
