# The demo

A database's server is deleted while a client writes to it, and the database comes
back on another server. Two scripts show it on real servers, in about 2 and a half
minutes, with captions instead of speech.

| | |
| --- | --- |
| `prepare.sh` | Makes or starts the server `akuda-3`, installs a new one by the README's quick start, and creates the database `demo-shop` on it. `--clean` removes what the demo left |
| `run.sh` | The demo itself. **It deletes `akuda-3` and its disk**, and only the one that `prepare.sh` set up |

Both run on the server that does the restore, which has virtax and Akuda installed
already. They are written for this project's own two servers: to use them elsewhere,
change the names and the address at the top of `lib.sh`.

```bash
demo/prepare.sh   # about 30 seconds, or 5 minutes if akuda-3 is gone
demo/run.sh
```

Every command in it is real, and so is its output. Long lines are cut and passwords
are hidden. The results differ from run to run, because the last seconds
of writes are what a crash costs: three rehearsals on 28 December 2026 lost 4.10 s, 10.68 s
and, with the present build, 8.46 s, all with 0 holes. The recorded tests are in [`evidence/`](../evidence/).
