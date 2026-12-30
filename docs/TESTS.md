# Run the tests yourself

On a server that is set up as [INSTALL.md](INSTALL.md) says, after `. ~/akuda-env.sh`. The tests make their own databases and remove them. They use your real bucket and need `sudo`. F6 and F7 stop the gateway for every database, so run those alone.

| Test | What we break | Result | Command |
| --- | --- | --- | --- |
| Restore | The database is destroyed, then restored both ways | [Pass](../evidence/phase-9/phase2.txt) | `make virtax-phase2` |
| F1 | The uploader is killed half way | [Pass](../evidence/phase-9/f1.txt) | `test/failure/f1.sh` |
| F2 | A database is forked under load | [Pass](../evidence/phase-9/f2.txt) | `test/failure/f2.sh` |
| F3 | The same, without the guest service | [Pass](../evidence/phase-9/f3.txt) | `test/failure/f3.sh` |
| F4 | A WAL segment is missing from the bucket | [Pass](../evidence/phase-9/f4.txt): the restore stops and names it | `test/failure/f4.sh` |
| F5 | A WAL segment is corrupted | [Pass](../evidence/phase-9/f5.txt): the restore fails, and no port leads to it | `test/failure/f5.sh` |
| F6 | The gateway is away for 5 minutes | [Pass](../evidence/phase-9/f6.txt): 15,580 of 15,580 rows restored | `test/failure/f6.sh` |
| F7 | The gateway stops during a restore | [Pass](../evidence/phase-9/f7.txt): nothing is promoted early | `test/failure/f7.sh` |
| F8 | The server is deleted, and a clean one takes over | Pass: [the loss](../evidence/phase-9/f8-part-1.txt), [the recovery](../evidence/phase-9/f8-part-2.txt) | `test/failure/f8.sh`, `lose` and then `recover` |
| F9 | A time outside the window is asked for | [Pass](../evidence/phase-9/f9.txt): refused, with the window | `test/failure/f9.sh` |
| F10 | A server loses its power, and comes back after the restore | [Pass](../evidence/phase-9/f10.txt): it writes only to its old archive | `F10_SERVER=HOST test/failure/f10.sh` |
| Stolen bucket key | With the real key: delete and overwrite locked backups, and add false records and backups | [Pass](../evidence/phase-9/lock.txt), and [fails on the build before](../evidence/phase-7/lock-before.txt) | `test/virtax/lock.sh` |
| Second copy | Everything of a database is deleted from the first bucket. Also alerts and `prune` | [Pass](../evidence/phase-9/copy.txt), and [fails on the build before](../evidence/phase-7/copy-before.txt) | `test/virtax/copy.sh` |
| TLS | From a second server: no TLS, a wrong certificate, a wrong name, and a recording of the network packets | [Pass](../evidence/phase-9/tls.txt), and [fails on the build before](../evidence/phase-7/tls-before.txt) | `make virtax-tls SERVER=HOST` |
| Internet | A client on another server connects to the public address, through one firewall rule for its address and that port | [Pass](../evidence/phase-7/internet.txt) | `test/virtax/internet.sh` |
| WAL upload | A segment that is saved already, with the same and with other content, answers that get lost, a fork, and the gateway away | [Pass](../evidence/phase-9/push.txt): nothing is overwritten | `BEFORE=PROGRAM test/virtax/push.sh` |
| Drill | A test restore that removes itself | [Pass](../evidence/phase-9/drill.txt) | `make virtax-drill` |

F8 deletes a Google Cloud server and makes a new one. F10 needs a second server and somebody to start it again. The first lines of both scripts say what they expect. [How the evidence is recorded](../evidence/METHOD.md) is written down too.
