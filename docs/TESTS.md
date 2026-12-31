# Run the tests yourself

On a server that is set up as [INSTALL.md](INSTALL.md) says, after `. ~/akuda-env.sh`. The tests make their own databases and remove them. They use your real bucket and need `sudo`. F6 and F7 stop the gateway for every database, so run those alone.

| Test | What we break | Result | Command |
| --- | --- | --- | --- |
| Restore | The database is destroyed, then restored both ways | [Pass](../evidence/phase-11/phase2.txt) | `make virtax-phase2` |
| F1 | The uploader is killed half way | [Pass](../evidence/phase-11/f1.txt) | `test/failure/f1.sh` |
| F2 | A database is forked under load | [Pass](../evidence/phase-11/f2.txt) | `test/failure/f2.sh` |
| F3 | The same, without the guest service | [Pass](../evidence/phase-11/f3.txt) | `test/failure/f3.sh` |
| F4 | A WAL segment is missing from the bucket | [Pass](../evidence/phase-11/f4.txt): the restore stops and names it | `test/failure/f4.sh` |
| F5 | A WAL segment is corrupted | [Pass](../evidence/phase-11/f5.txt): the restore fails, and no port leads to it | `test/failure/f5.sh` |
| F6 | The gateway is away for 5 minutes | [Pass](../evidence/phase-11/f6.txt): 15,633 of 15,633 rows restored | `test/failure/f6.sh` |
| F7 | The gateway stops during a restore | [Pass](../evidence/phase-11/f7.txt): nothing is promoted early | `test/failure/f7.sh` |
| F8 | The server is deleted, and a clean one takes over | Pass: [the loss](../evidence/phase-11/f8-part-1.txt), [the recovery](../evidence/phase-11/f8-part-2.txt) | `test/failure/f8.sh`, `lose` and then `recover` |
| F9 | A time outside the window is asked for | [Pass](../evidence/phase-11/f9.txt): refused, with the window | `test/failure/f9.sh` |
| F10 | A server loses its power, and comes back after the restore | [Pass](../evidence/phase-11/f10.txt): it writes only to its old archive | `F10_SERVER=HOST test/failure/f10.sh` |
| F11 | The first server's power is cut 50 times under a writing client, 25 times with the automatic takeover and 25 with the command | Pass, by itself [1](../evidence/phase-11/auto-cuts-1.txt) and [2](../evidence/phase-11/auto-cuts-2.txt), by command [1](../evidence/phase-11/cuts-1.txt) and [2](../evidence/phase-11/cuts-2.txt). 8 more at the worst moments: [asleep](../evidence/phase-11/auto-slept.txt), [falling asleep](../evidence/phase-11/auto-falling.txt) | `test/zero-loss/cuts.sh FIRST SECOND 13 auto`, or without `auto` |
| F12 | A zero-loss database is forked 20 times with the guest service and 20 times without | Pass, [with](../evidence/phase-11/forks-on.txt) and [without](../evidence/phase-11/forks-off.txt) | `test/zero-loss/forks.sh FIRST SECOND on 20`, or `off` |
| F13 | The receiver dies and comes back, and the mode is switched off while commits wait | [Pass](../evidence/phase-11/receiver.txt) | `test/zero-loss/outages.sh FIRST SECOND receiver` |
| F14 | The network between the servers is cut while both run, then a takeover by command or by itself | Pass, [by command](../evidence/phase-11/network.txt) and [by itself](../evidence/phase-11/wrong-guess.txt) | `test/zero-loss/outages.sh FIRST SECOND network`, or `wrong` |
| F15 | The disk for the received WAL is full | [Pass](../evidence/phase-11/disk.txt) | `test/zero-loss/outages.sh FIRST SECOND disk` |
| F16 | A takeover is killed at every step, or its server is reset there, and it is run again | Pass, [by command](../evidence/phase-11/kills.txt) and [by itself](../evidence/phase-11/auto-kills.txt) | `test/zero-loss/kills.sh FIRST SECOND STEP...` |
| F17 | The first server is deleted under a writing client, twice, and once in the middle of a 5 GB load | Pass, [1](../evidence/phase-11/deleted-rows.txt), [2](../evidence/phase-11/deleted-rows-command.txt), [load](../evidence/phase-11/deleted-load.txt) | `test/zero-loss/deletions.sh FIRST SECOND rows`, or `load` |
| F18 | Both servers are deleted, and the bucket is all that is left | [Pass](../evidence/phase-11/deleted-both.txt): 4.18 s lost, 0 holes | `test/zero-loss/deletions.sh FIRST SECOND both` |
| F19 | A restart of Postgres, a short network break and a busy server, 10 times each. None may start a takeover | [Pass](../evidence/phase-11/alarms.txt) | `test/zero-loss/alarms.sh FIRST SECOND 10` |
| F20 | After a takeover the old server becomes the second one, and the database moves back | [Pass](../evidence/phase-11/again.txt) | `test/zero-loss/again.sh FIRST SECOND` |
| Falling asleep | What a client notices while the second server's copy falls asleep | [Measured](../evidence/phase-11/asleep.txt) | `test/zero-loss/asleep.sh FIRST SECOND` |
| Broken rules | Ten safety rules are broken on purpose, one at a time | [Pass](../evidence/phase-11/broken-rules.txt) | `test/zero-loss/broken.py` |
| Stolen bucket key | With the real key: delete and overwrite locked backups, and add false records and backups | [Pass](../evidence/phase-11/lock.txt), and [fails on the build before](../evidence/phase-7/lock-before.txt) | `test/virtax/lock.sh` |
| Second copy | Everything of a database is deleted from the first bucket. Also alerts and `prune` | [Pass](../evidence/phase-11/copy.txt), and [fails on the build before](../evidence/phase-7/copy-before.txt) | `test/virtax/copy.sh` |
| TLS | From a second server: no TLS, a wrong certificate, a wrong name, and a recording of the network packets | [Pass](../evidence/phase-11/tls.txt), and [fails on the build before](../evidence/phase-7/tls-before.txt) | `make virtax-tls SERVER=HOST` |
| Internet | A client on another server connects to the public address, through one firewall rule for its address and that port | [Pass](../evidence/phase-7/internet.txt) | `test/virtax/internet.sh` |
| WAL upload | A segment that is saved already, with the same and with other content, answers that get lost, a fork, and the gateway away | [Pass](../evidence/phase-10/push.txt): nothing is overwritten | `BEFORE=PROGRAM test/virtax/push.sh` |
| One-line install | A wrong key, five interruptions, and the line again when all is done | [Pass](../evidence/phase-10/install.txt), and [stopped half way](../evidence/phase-10/install-stopped.txt) | `test/virtax/install.py SERVER clean`, then `stops` on another one |
| Install by hand | The steps of the guide on a new server | [Pass](../evidence/phase-10/install-by-hand.txt) | `test/virtax/by-hand.sh SERVER` |
| Reboot | The server restarts | [Pass](../evidence/phase-10/reboot.txt): everything comes back by itself | `test/virtax/reboot.sh SERVER DATABASE` |
| Memory | A program takes more than its machine has, and a database is larger than what is free | [Pass](../evidence/phase-10/memory.txt) | `test/virtax/memory.sh` |
| Agent tools | A real MCP client calls every tool, tries to delete, stop and replace, and is cut off during a restore | [Pass](../evidence/phase-10/agent.txt) | `test/virtax/agent.py SERVER` |
| An AI agent | It gets one sentence and the tools | [Pass](../evidence/phase-10/agent-claude.txt) | `test/virtax/agent-claude.sh SERVER DATABASE` |
| Drill | A test restore that removes itself | [Pass](../evidence/phase-11/drill.txt) | `make virtax-drill` |

The install, reboot and agent tests run on another computer than SERVER, and the first two change it. F8 deletes a Google Cloud server and makes a new one. F10 needs a second server and somebody to start it again. The first lines of both scripts say what they expect. [How the evidence is recorded](../evidence/METHOD.md) is written down too.

F11 to F20 need two servers with virtax and the same build of Akuda, and run on a third computer that can reach both over SSH and over the private network. They cut the power of a server or, in F17 and F18, delete a Google Cloud server, so use servers that hold nothing else. `test/zero-loss/lib.sh` says what they expect.

**On any computer with Go:** `make verify` runs the unit tests, which need no network. `test/any-network.sh` runs them in three networks of their own: one without a way out, one where every address refuses, and one where nothing answers. [All pass](../evidence/phase-11/any-network.txt). It needs Linux and `sudo`.

**On GitHub, without any server:** the workflow [fork test](../.github/workflows/) installs virtax on GitHub's own runner and runs F3 there. A runner has no R2 bucket, so a local S3 server stands in for it. That is weaker than the recorded runs, which all used real R2.
