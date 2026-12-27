# Evidence

What was run to show that each phase works. Each file holds the exact command,
the commit, the software versions, the start and end in UTC, all output and the
exit code. [record.sh](record.sh) writes them and leaves nothing out, except that
a known secret would become `[removed]`.

"Real" means a real virtax machine on the server, the real gateway and the real
R2 bucket, where the test needs one. All of it ran on one Google Cloud
`n2-standard-4` on 2026-12-27.

**Phase 4 is not complete: F10 has only been rehearsed.**

## Phase 0: the ground

| Test | What it proves | Result | Kind | Output |
| --- | --- | --- | --- | --- |
| T1 Server | The server can run virtax, and its nodes are alive | Pass | Real | [t1](phase-0/t1.txt) |
| T2 Fork identity | A fork has its own machine ID, also for a process that woke from its parent's memory | Pass | Real | [t2](phase-0/t2.txt) |
| T2b Borrowed address | A fork that uses its parent's address gets no answer, and virtax refuses to give that address to a second machine | Pass | Real | [t2b](phase-0/t2b.txt) |
| T3 Reach | A machine with egress `none` cannot reach the internet, but reads from R2 through the gateway | Pass | Real | [t3](phase-0/t3.txt) |
| T4 WAL-G | A 224 MB backup goes up in 11 parts and comes down identical. A machine that may only read cannot write | Pass | Real | [t4](phase-0/t4.txt) |
| T5 Data disk | Postgres has the same rows after a stop and start | Pass | Real | [t5](phase-0/t5.txt) |
| T6 Raw disk | A 10 GiB disk copied block by block is identical and boots | Pass | Real | [t6](phase-0/t6.txt) |

## Phase 1: data leaves

| Test | What it proves | Result | Kind | Output |
| --- | --- | --- | --- | --- |
| Boot disk | The Postgres disk that Phases 1 and 2 boot from is made from the commit | Pass | Real | [boot-disk](phase-1/boot-disk.txt) |
| Phase 1 | A database with no internet access sends an encrypted backup and 15 WAL segments to R2, with no gaps. It never holds the bucket keys, and another machine cannot write to its archive | Pass | Real | [phase1](phase-1/phase1.txt) |
| Gateway table | Each case of who may do what | Pass | Unit test | [gateway-policy](phase-1/gateway-policy.txt) |
| Unit tests | All packages, with vet and the race detector | Pass | Unit test | [unit-tests](phase-1/unit-tests.txt) |

## Phase 2: data returns

All in one run: [phase2](phase-2/phase2.txt). A writer commits rows, the machine is
ended without a shutdown, and everything that the database had on the server is
removed. Then it is restored from R2.

| Test | What it proves | Result | Kind |
| --- | --- | --- | --- |
| `akuda restore --latest` | The database comes back from the bucket alone | Pass | Real |
| `akuda restore --at` | It comes back as it was at a chosen time | Pass | Real |
| Refusals | A time outside the archive is refused before anything is made | Pass | Real |
| Failed restores | With a wrong key, with no commit after the target, or without room for the machine, the restore fails, says why and leaves the database's record alone | Pass | Real |

What the verifier found:

| | `--latest` | `--at` |
| --- | --- | --- |
| Rows confirmed before the loss, or before the target | 3080 | 1438 |
| Rows restored | 1939 | 1438 |
| Rows lost | 1141 | 0 |
| Seconds lost | 7.56 | 0.00 |
| Holes | **0** | **0** |
| Changed rows | 0 | 0 |
| Rows after the target | | 0 |
| Time for the restore | 23.7 s | 20.0 s |

Loss with `--latest` is expected: Postgres sends its WAL at least every 10
seconds, and what it had not sent is gone with the server.

**Not proven yet:** a restore on a clean second server. Here the gateway and the
boot disk were still on the server. That is test F8 in Phase 5. The lines that
begin with `$` in this file shorten the paths of the program, the kit and the log.

## Phase 3: ownership

All of it on the build of commit `848824b`. Each test makes its own database with
`akuda create` and removes it at the end.

| Test | What it proves | Result | Kind | Output |
| --- | --- | --- | --- | --- |
| Boot disk | The Postgres disk of Phase 3 is made from the commit | Pass | Real | [boot-disk](phase-3/boot-disk.txt) |
| create, kit, status | `akuda create` makes nothing before the kit is confirmed, goes on after two `kill -9`, and never overwrites a kit. A wrong password is refused. `akuda status` tells PROTECTED, UNPROTECTED and LAGGING apart | Pass | Real | [create](phase-3/create.txt) |
| F1 Uploader killed | Two uploads broke off half way and were sent again. No gap, 799 of 799 rows restored | Pass | Real | [f1](phase-3/f1.txt) |
| F4 WAL object deleted | Restore stops with exit code 4 and names the segment. A time before the gap can still be restored | Pass | Real | [f4](phase-3/f4.txt) |
| F5 WAL object corrupt | Flipped, cut, empty or swapped: the restore fails, and no port leads to it. The intact copy restores | Pass | Real | [f5](phase-3/f5.txt) |
| F6 Gateway away for 5 minutes | The database confirmed 13,681 rows meanwhile, the archive caught up, and 15,968 of 15,968 rows were restored | Pass | Real | [f6](phase-3/f6.txt) |
| F7 Gateway stops during a restore | Recovery aborts, and nothing is promoted. After an outage of 31 s the restore goes on and loses nothing | Pass | Real | [f7](phase-3/f7.txt) |
| F9 Time outside the window | Refused with exit code 2 and the window, and nothing is made | Pass | Real | [f9](phase-3/f9.txt) |
| Phase 1 again | Still passes with the new entrypoint | Pass | Real | [phase1-again](phase-3/phase1-again.txt) |
| Phase 2 again | Still passes. `--latest`: 7.30 s lost, 0 holes. `--at`: 0 rows lost, 0 holes | Pass | Real | [phase2-again](phase-3/phase2-again.txt) |
| Unit tests | All packages, with vet and the race detector | Pass | Unit test | [unit-tests](phase-3/unit-tests.txt) |

**Not proven yet:** a connection through the public port from another computer.
The port is allocated, routed and limited to one address, but virtax answers it
only from outside the server, and no firewall port was opened. The tests connect
to the machine's private address. In F1, the kill of `akuda-wal` itself did not
break an upload: WAL-G finished it.

**Superseded in Phase 4:** in F6 and F7 above, "the gateway was away ...: no"
means that it did not answer, and it was asked only once, at the end. The runs in
Phase 4 ask throughout.

**Correction:** these runs reported nothing left on the server, which was true,
but nobody had looked in the bucket. 111 objects of these tests were still there:
restored lineages of the create test, and one F7 run that was cut off. They were
traced to the tests and deleted.

## Phase 4: forks

The programs, the gateway and the boot disk are the build of commit `9201eb9`.
`create` and F5 were recorded one commit later, `ba37c55`, which changes only the
tests' cleanup and the spec.

| Test | What it proves | Result | Kind | Output |
| --- | --- | --- | --- | --- |
| F2 Fork under load | The gateway refuses the fork's writes with 403, also with the parent's identity file and key. Nothing in the parent's archive is gone or differs, and it restores with 0 rows lost. The fork's WAL folder stays at 48 files with none waiting | Pass | Real | [f2](phase-4/f2.txt) |
| F3 Fork without the guest service | Archiving stays on in the fork, and its own archiver gets 403. The parent's archive is as safe as in F2. WAL piles up in the fork until it is started again | Pass | Real | [f3](phase-4/f3.txt) |
| F10 Old server comes back | **Not run. It needs a second server** | Open | | |
| F10 rehearsal | On one server: the old machine comes back and writes to its old lineage only | OK | **Rehearsal** | [f10-rehearsal](phase-4/f10-rehearsal.txt) |
| Drill, backup | `akuda drill` restores, checks and removes itself, may read and not write, and leaves the database alone. It records passed and failed drills. `akuda backup` and backups by schedule work. After `kill -9` a second run cleans up | Pass | Real | [drill](phase-4/drill.txt) |
| F6 Gateway away for 5 minutes | Asked 654 times in 310 s at each of its two addresses, it never answered. The database confirmed 13,823 rows meanwhile, and 15,845 of 15,845 were restored | Pass | Real | [f6](phase-4/f6.txt) |
| F7 Gateway stops during a restore | Asked 137 times in 65 s, it never answered, and nothing was promoted. After an outage of 31 s the restore goes on and loses nothing | Pass | Real | [f7](phase-4/f7.txt) |
| create, kit, status, again | The guest service takes the first backup now, also when `akuda create` is killed | Pass | Real | [create-again](phase-4/create-again.txt) |
| Phase 1 again | | Pass | Real | [phase1-again](phase-4/phase1-again.txt) |
| Phase 2 again | `--latest`: 7.25 s lost, 0 holes. `--at`: 0 rows lost, 0 holes | Pass | Real | [phase2-again](phase-4/phase2-again.txt) |
| F1, F4, F5, F9 again | | Pass | Real | [f1](phase-4/f1-again.txt) [f4](phase-4/f4-again.txt) [f5](phase-4/f5-again.txt) [f9](phase-4/f9-again.txt) |
| Boot disk | Made from the commit, with the guest service in it | Pass | Real | [boot-disk](phase-4/boot-disk.txt) |
| Unit tests | All packages, with vet and the race detector | Pass | Unit test | [unit-tests](phase-4/unit-tests.txt) |

**A fork makes its parent wait.** virtax holds the machine while it copies its
memory. In F2 and F3, which ran at the same time and wrote heavily, a client of
the parent waited up to 5.9 s and 15.1 s for one commit. On a quiet server it was
0.3 to 0.4 s; that measurement was a trial and is not recorded here. Phase 5
measures it properly.

## Runs that failed, and what fixed them

Times are UTC on 2026-12-27. No run lost committed data that was in the bucket or
let a machine do what it may not. Three faults were in Akuda itself, two found in
Phase 3 and one in Phase 4. The others were in the tests and in one build script.

| Run | What went wrong | Fix |
| --- | --- | --- |
| T2b, 11:53, [output](phase-0/earlier/t2b-failed-control.txt) | The control failed: `nc` hung up at once, which cancelled the lookup. So "no answer" proved nothing | Keep the connection open until the answer |
| T5, 11:53, [output](phase-0/earlier/t5-failed.txt) | The script stopped, because virtax machines have no `/dev/disk/by-id` | Read the disk's name from `/sys/block/vd*/serial` |
| T5, 11:57, [output](phase-0/earlier/t5.txt) | **Reported as a pass at the time, but it never printed `T5 PASS`.** The rows were the same. The script stopped while it read Postgres's log, which `vx machine logs` writes to stderr | Found at 14:23 by the exit code, see the next row |
| T5, 14:23, [output](phase-0/earlier/t5-failed-before-verdict.txt) | The same fault, now recorded as exit code 1 | Read stderr too, and check the rows, the restart and the clean shutdown one by one |
| T3, 14:22, [output](phase-0/earlier/t3-failed-control.txt) | A new control failed: plain HTTP to 1.1.1.1 is redirected to HTTPS, which the `wget` of busybox cannot do | Test a TCP connection |
| Boot disk, 14:00, no output kept | `deploy/postgres-disk.sh` read a wrong download address from the Dockerfile | Match the address up to the next space |
| Phase 1, 14:02, [output](phase-1/earlier/phase1-weak-checks.txt) | It passed, but three checks were weak: the machine's log was not searched for keys, nothing showed that the search works, and the foreign machine was stopped at a read and not at a write | Search the log, search a place where the keys must be, and send a direct write |
| Create, before 15:01, [output](phase-3/earlier/create-failed-password-check.txt) | A wrong password was let in, because the check ran inside the machine, where Postgres trusts everyone. So the check of the right password proved nothing either | Connect over the network. A wrong password is refused there |
| Create, 15:06, [log](phase-3/earlier/postgres-as-process-1.txt) | **A fault in Akuda, since Phase 1.** Postgres was process 1 of the machine. When `akuda create` was killed, the orphaned WAL-G ended too, Postgres took that for a crash and restarted, and archiving waited up to 60 s | The entrypoint's shell stays process 1 |
| Create, before 15:11, [output](phase-3/earlier/create-failed-exit-code-check.txt) | The test wanted an exit code, but virtax keeps none for a machine stopped on request | Check the state, and the clean shutdown in the log |
| F7, before 15:16, [output](phase-3/earlier/f7-failed-long-restart.txt) | **A fault in Akuda.** virtax took 30.8 s to restart the gateway, and the restore gave up after 30 s. It failed safely: nothing was promoted, and the record did not change | Five retries over 63 s instead of 30 s. The recorded run survives the same outage |
| F2, 16:16, [output](phase-4/earlier/f2-failed-inherited-upload.txt) | **A fault in Akuda.** The fork woke in the middle of an upload of its parent. That upload hung on a connection the fork never had, so Postgres did not look at the new `archive_command`, and 47 segments waited. The gateway let nothing through. Also, the test's client had only 1 s to connect to a busy disk | The guest service ends inherited uploads. The client gets 4 s |
| Create, 16:22, [output](phase-4/earlier/create-failed-port-counted.txt) | The test counted the port that `create` adds at the end as a surprise | Expect exactly the port |
| Phase 2 again, 16:35, [output](phase-4/earlier/phase2-failed-beside-f5.txt) | A check counts the log followers of the whole server, and F5 ran beside it with its own | Record it alone |
| Create and F5, 16:32 and 16:35, [create](phase-4/earlier/create-left-a-record.txt), [f5](phase-4/earlier/f5-left-copies.txt) | They passed, but said "Left in the bucket: 0" while 81 objects were left: archives that F5 had copied, and the record of a machine that was gone. The first create run above left one more | The cleanup finds both. After the last run the whole bucket had 0 objects |

Trial runs of Phase 4 before 16:16 are not kept. They found that the guest service
sees virtax's init as process 1, and four mistakes in the new tests.

## Earlier runs

The `earlier/` folders keep what was recorded before this folder existed, and the
failed runs. Those from before 14:20 do not name their exit code, commit or
versions, so they are not proof, and every test was run again.
[T4 against a stand-in for R2](phase-0/earlier/t4-rehearsal.txt) and F10 on one
server are the only **rehearsals** here. The T2 and T3 runs of the morning used the throwaway service
in `spike/service`; now they go through the real gateway.

In Phases 0 to 2 the recorded commits differ only in test scripts. The programs,
the gateway on the server and the boot disk were all built from commit `1f397f7`.
Phase 3 uses commit `848824b` for everything, and Phase 4 is described above.

## Check for secrets

[check.py](check.py) searches the files and the whole history for the bucket's
keys, the R2 account ID, the virtax keys, private words such as an email address,
and for anything shaped like a key, token or password. It prints only names and
counts.

## At the end of each phase

1. Commit, run `make build`, and put that gateway and a new boot disk on the server.
2. Record each test with `evidence/record.sh phase-N/NAME.txt "WHAT" 'COMMAND'`. It
   refuses to run if the tree differs from the commit.
3. Add the tests and every failed run to this file.
4. Run `evidence/check.py`. If a secret is in the history, stop.
5. Push.
