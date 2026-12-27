# Evidence

What was run to show that each phase works. Each file holds the exact command,
the commit, the software versions, the start and end in UTC, all output and the
exit code. [record.sh](record.sh) writes them and leaves nothing out, except that
a known secret would become `[removed]`.

"Real" means a real virtax machine on the server, the real gateway and the real
R2 bucket, where the test needs one. All of it ran on one Google Cloud
`n2-standard-4` on 2026-12-27.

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

## Runs that failed, and what fixed them

Times are UTC on 2026-12-27. No run lost data or let a machine do what it may
not. The faults were in the tests and in one build script.

| Run | What went wrong | Fix |
| --- | --- | --- |
| T2b, 11:53, [output](phase-0/earlier/t2b-failed-control.txt) | The control failed: `nc` hung up at once, which cancelled the lookup. So "no answer" proved nothing | Keep the connection open until the answer |
| T5, 11:53, [output](phase-0/earlier/t5-failed.txt) | The script stopped, because virtax machines have no `/dev/disk/by-id` | Read the disk's name from `/sys/block/vd*/serial` |
| T5, 11:57, [output](phase-0/earlier/t5.txt) | **Reported as a pass at the time, but it never printed `T5 PASS`.** The rows were the same. The script stopped while it read Postgres's log, which `vx machine logs` writes to stderr | Found at 14:23 by the exit code, see the next row |
| T5, 14:23, [output](phase-0/earlier/t5-failed-before-verdict.txt) | The same fault, now recorded as exit code 1 | Read stderr too, and check the rows, the restart and the clean shutdown one by one |
| T3, 14:22, [output](phase-0/earlier/t3-failed-control.txt) | A new control failed: plain HTTP to 1.1.1.1 is redirected to HTTPS, which the `wget` of busybox cannot do | Test a TCP connection |
| Boot disk, 14:00, no output kept | `deploy/postgres-disk.sh` read a wrong download address from the Dockerfile | Match the address up to the next space |
| Phase 1, 14:02, [output](phase-1/earlier/phase1-weak-checks.txt) | It passed, but three checks were weak: the machine's log was not searched for keys, nothing showed that the search works, and the foreign machine was stopped at a read and not at a write | Search the log, search a place where the keys must be, and send a direct write |

No Phase 2 run failed.

## Earlier runs

The `earlier/` folders keep what was recorded before this folder existed, and the
failed runs. Those from before 14:20 do not name their exit code, commit or
versions, so they are not proof, and every test was run again.
[T4 against a stand-in for R2](phase-0/earlier/t4-rehearsal.txt) is the only
**rehearsal** here. The T2 and T3 runs of the morning used the throwaway service
in `spike/service`; now they go through the real gateway.

The recorded commits differ only in test scripts. The programs, the gateway on
the server and the boot disk are all built from commit `1f397f7`.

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
