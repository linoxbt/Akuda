# How the evidence is made

[record.sh](record.sh) runs a test and writes one file: the exact command, the
commit, the software versions, the start and end in UTC, all output and the exit
code. It leaves nothing out, except that a known secret becomes `[removed]`. It
refuses to run if the tree differs from the commit.

## Which build was tested

Up to `ba37c55`, the commit IDs in the outputs are the old ones. [commits.md](commits.md) gives the
ID of each on `develop`.

| Phase | Programs, gateway and boot disk | Note |
| --- | --- | --- |
| 0 to 2 | `1f397f7` | Later recorded commits differ only in test scripts |
| 3 | `848824b` | |
| 4 | `9201eb9` | `create` and F5 were recorded at `ba37c55`, which changes only the tests' cleanup and the spec |
| 4, F10 | `316ed45` | An ID of `develop`. Both servers ran this build |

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

In F10, the old server's own kernel switches the power off at once, without a
shutdown and without writing anything out. Somebody starts it again by hand.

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
4. Run `evidence/check.py`. If a secret is in the history, stop.
5. Push `develop`.
