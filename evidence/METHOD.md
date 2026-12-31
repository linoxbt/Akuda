# How the evidence is made

[record.sh](record.sh) runs a test and writes one file: the exact command, the
commit, the software versions, the start and end in UTC, all output and the exit
code. It leaves nothing out, except that a known secret becomes `[removed]`. It
refuses to run if the tree differs from the commit.

## Which build was tested

The commit IDs of Phases 0 to 4, here and in the outputs, are from before the history
was rewritten.
[commits.md](commits.md) gives the ID of each on `main`.

| Phase | Programs, gateway and boot disk | Note |
| --- | --- | --- |
| 0 to 2 | `1f397f7` | Later recorded commits differ only in test scripts |
| 3 | `848824b` | |
| 4 | `9201eb9` | `create` and F5 were recorded at `ba37c55`, which changes only the tests' cleanup and the spec |
| 4, F10 | `316ed45` | Both servers ran this build |
| 5, F8 | `38a896b`, then `837b570` | IDs of `main`. The lost server had the first, the new one the second. They differ only in the test script and in `evidence/` |
| 5, benchmarks and port | `1f22b95` | Recorded at `6f828aa`, which differs only in the fork benchmark |
| 6, all tests | `99fd704` | On both servers. The benchmarks were not run again |
| 8, all measurements | `55675f1` | Recorded at `a748826`, `a26b704` and `6af38f9`, which add only benchmarks and tests. The server that was deleted ran `4ccd2f3`, which differs only in documents and evidence |
| 9, all tests | `143d071` | On both servers. The uploads were recorded at `a639456`, which changes only that test |
| 9, before and after | `610d18a` | Recorded at `6224320`, which changes only a test. `143d071` differs from it only in documents and tests |
| 10, all tests | `3c13981` | On both servers, with virtax 0.1.27. The two servers were installed from this branch by its own `install.sh` or by the steps of the guide. The agent tools and two of the three runs of F3 alone were recorded at `5ed81f9`, which changes only tests. `install-stopped.txt` was recorded at `aa1e3ea`, and `install.sh` did not change after it |
| 11, all tests | `198e1dd` | On both servers, with virtax 0.1.27. The first tries by hand, the sleeps and the first killed takeovers ran on earlier commits, which each recording names |

A recording names the server that the test ran on. With virtax 0.1.27 the tests ran on `akuda-2` and `akuda-3`, and `akuda-1`, which stays on 0.1.23, only drove some of them. Until F8, `akuda-2` had a 500 GB `pd-standard` disk, which is slower, because of the project's quota. It ran the interrupted install and the lock, copy, TLS, port and by-hand tests and was the second server of F10. All others had 100 GB `pd-balanced`.

In Phase 11 the servers were deleted and made again many times. Google's quota leaves room for one 100 GB `pd-balanced` disk beside `akuda-1`, so one of the two always had a 500 GB `pd-standard` one, which is slower. That was `akuda-2` in the fork tests, the price, the deletions and the tests without the mode, and `akuda-3` in the power cuts, the false alarms, the outages, the killed takeovers and F20. The two take turns as first and second server, so half of the power cuts had the slow disk on the second one. In F8 both had the faster disk. `akuda-1` was only the client. A power cut is a reset of the server through its own kernel, without a shutdown and without writing anything out.

The unit test `TestAutoMakesTheStandbyReady` was corrected after `198e1dd`, together with
documents and demo scripts. No program changed, so the recordings on servers stay those of
`198e1dd`. The test of commits while the copy falls asleep was added then. It ran the
programs of `198e1dd` too, with the slower disk on the first server. In F10 of Phase 11 the old server was started again by hand, with `gcloud`. One
recording of power cuts was stopped by hand before its first result, and is not kept.

Before that last group, both servers got all updates of Ubuntu and were restarted, see [the failed runs](README.md#runs-that-failed).

## Older runs

The `earlier/` folders keep failed runs and what was recorded before this folder
existed. Runs from before 14:20 do not name their exit code, commit or versions,
so they are not proof, and every one of those tests was run again. The T2 and T3
runs of that morning used the throwaway service in `spike/service`; now they go
through the real gateway. [T4 against a stand-in for R2](phase-0/earlier/t4-rehearsal.txt)
was a rehearsal.

Trial runs of Phase 4 before 16:16 are not kept. They found that the guest service
sees virtax's init as process 1, and four mistakes in the new tests.

Before F10, two trials reset the second server instead of leaving it off. The first
one stopped at its last step, because the script could not read the zero bytes that
the loss of power had left in a log. The second one passed. Neither is kept.

In Phase 6, most tests ran two to four at a time, F5, F6, F7, F10 and F8 alone. The port
test ran beside Phase 2, F1 and F4. A script
started the old server of F10 again, with `gcloud`, when the test asked for it. The client
test was also run on the build before the fixes, in a second working tree of `1f22b95` with
that build's programs and boot disk, and the gateway of `724c49f`: the programs in that
file's header are not the ones it tested, its first lines name those. Three recordings
at `724c49f` were stopped or replaced because the build changed after them. Before all
this there was a round of trials, which are not kept.

In Phase 9 the groups were: F9, F1 and F4; F2 and F3; create, drill and client; and the
rest alone on `akuda-1`. The second copy and the locks ran on `akuda-3` at the same time, so
the header of [the lock test](phase-9/lock.txt), which describes `akuda-1`, has no gateway:
F7 had stopped it there at that moment. The gateway under test was the one on `akuda-3`.

In F10, the old server's own kernel switches the power off at once, without a
shutdown and without writing anything out. Somebody starts it again by hand.

In F8, [readme.py](../test/failure/readme.py) takes the command blocks out of the
README and pastes them into a terminal on the new server. Two things are not from the
README: on the server to be lost, one line loads the settings, and the example time
after `--at` is replaced. "gateway" in the header is the one on the server that ran the
test, which F8 does not use. Google Cloud shuts a server down when it deletes it, so
the writer could still commit for about 30 s after the order. F10 covers a sudden loss
of power.

The benchmarks had one round of short trials, which are not kept. The port and fork
trials passed. The storage one stopped, because its script takes whole minutes only and
was given half a minute. The fork benchmark then got its third load, the bulk one.

In Phase 2, the output lines that begin with `$` shorten the paths of the program,
the kit and the log.

## Check for secrets

[check.py](check.py) searches the files and the whole history for the bucket's
keys, the R2 account ID, the virtax keys, private words such as an email address,
and for anything shaped like a key, token or password. It prints only names and
counts.

## At the end of each phase

1. Commit, run `make build`, and put that gateway and a new boot disk on the server.
2. Record each test with `evidence/record.sh phase-N/NAME.txt "WHAT" 'COMMAND'`.
   Do not change any commit while tests are being recorded.
3. Add the tests and every failed run to the [scorecard](README.md).
4. Run `scripts/evidence.py --write-readme`, which checks the outputs and puts the counts
   into the main README. Then run `evidence/check.py`. If a secret is in the history, stop.
5. Push `main`.
