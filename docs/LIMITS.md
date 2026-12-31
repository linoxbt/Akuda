# Limits and safety

Everything we know that Akuda does not do, does badly, or has not been tested for. The [README](../README.md#limits) has the eight that matter most.

- **The last seconds are lost.** Writes that were not archived when the server died are gone: 8.1 seconds at most in 19 recorded runs, with small rows, and 10.7 and 10.9 seconds in two rehearsals of the [demo](../demo).
- **During a bulk load it is more than a minute.** A server deleted in the middle of a 5 GB load lost [69 s of writes](../evidence/phase-9/bulk-load.txt), 2,330 of the 3,500 MB loaded so far among them, with 0 holes. It was [76 s](../evidence/phase-8/bulk-load.txt) before uploads became [about a third faster](../RESULTS.md#pushing-wal-faster). The later it dies the more is lost: after 5 GB in 276 s, about 3 GB was not in the bucket yet and needed [268 s more](../evidence/phase-5/bench-5gb.txt#L24), measured with the slower uploads. `akuda status` shows how far behind it is, but it still says PROTECTED until that is 60 s.
- **When virtax's storage pool is full, Postgres stands still with no error.** All databases on a server share one pool. When it has almost no room left, their writes wait, without a message from Postgres: in [one of our tests](../evidence/phase-8/earlier/wal-pushes-pool-full.txt) for over an hour. They go on when a disk you no longer need is removed. Akuda does not watch the pool, so look yourself, before a big load and from time to time. `worker-0` is the server's name in `vx node list`:

  ```console
  $ vx node get worker-0 | grep Pool
                  Pool: 100 GiB
             Pool free: 97.1 GiB
  ```

- **A port never answers the server that it is on.** That is how virtax works. A program that runs on the same server as the database cannot use the connection line that Akuda prints. `--from` has to name another computer.
- **A server holds only as many databases as fit in its memory.** virtax 0.1.27 promises the server's memory once, and 0.1.23 promised it twice. A fork, a drill and a restore each need room for a machine of the same size, so leave some free. When there is none, Akuda [says so and makes nothing](../evidence/phase-10/memory.txt).
- **The one-line install is for an empty server.** It stops if virtax is there already, and it has no way to update or remove Akuda. It was tried on Ubuntu 26.04 only.
- **An AI agent with `--allow-fork` can read the data.** The fork's connection line is in a private file on the server and not in the answer, but an agent that may also read files there can use it. The tools run with the rights of the SSH user, so [no tool deletes anything](../evidence/phase-10/agent.txt), but an agent with a shell on the server needs no tool.
- **Ubuntu's automatic updates restart virtax's worker.** On a new server they did it 8 times within minutes. The database went on, and its archive too, but `akuda` commands [failed for about a minute](../evidence/phase-11/earlier/auto-falling-system-updates.txt). Run `sudo unattended-upgrade` once before you create a database, and run a command that failed again.
- **It is recovery, not high availability.** The database is down until the restore ends. The [zero-loss mode](#the-zero-loss-mode) shortens that to seconds, at a price.
- **Lose the kit and the server, and the backups are unreadable.** Nobody can make the key again, so keep a copy off the server.
- **Akuda sees only its own server.** It refuses to restore beside an original that runs there, and cannot see one on another server. An old server that comes back runs its old database. Its backups are kept apart, but a client that still connects there writes to the old copy, and `akuda status` there says LAGGING. Two servers can also each create a database with the same name at the same moment. Commands that take only a name then refuse to work.
- **TLS certificates cannot be renewed.** Every connection from the network is encrypted, clients check that they reached the right database, and anything else is [refused](../evidence/phase-7/tls.txt). A certificate lasts 10 years, and only a restore makes a new one. Whoever has the recovery kit can sign for the database. The passwords are as safe as the place where you keep the connection line.
- **A fork can read everything that its parent held at that moment**, including the encryption key, the private key of its TLS certificate, the passwords of other roles and data in memory. It gets a certificate of its own, but somebody who takes over a fork and can redirect your clients' traffic could pose as the parent. Its programs also share the original's random state, so restart anything that makes keys or tokens.
- **A fork makes its parent wait**: [0.4 to 1.6 s](../evidence/phase-10/f3-alone-1.txt#L37) for the longest commit with one fork at a time, and [4.0 to 5.1 s](../evidence/phase-10/f2.txt#L34) with two at once. With virtax 0.1.23, on a server with a larger disk, two at once took 2.5 s at most. We do not know which of the two makes the difference. It was up to [40.6 s](../evidence/phase-7/earlier/f3-40-seconds.txt#L37) before, because Postgres [wrote everything twice](../evidence/phase-7/walwrites-before.txt) to a disk that was already busy saving the fork's memory. A slower disk, more memory or a bulk load, which was [up to 11 s](../RESULTS.md#forks) on an earlier build and was not measured again, makes it longer. Akuda does not warn before it forks a busy database.
- **Databases made before 28 December 2026 have no role `app`.** Their superuser had been given to clients, and is now kept off the network. Make such a database again, or add the role by hand. **Databases made before 29 December 2026 have no TLS**: a restore with `--replace` gives them one, and until then `akuda fork` cannot fork them.
- **Whoever runs the server can do everything.** The `akuda` command and the gateway have the bucket's keys. Without a lock on the bucket, those keys can delete every backup, and Akuda does not set the lock for you.
- **With a lock, a stolen bucket key can still do harm.** It could not delete or overwrite any of [the stored backups](../evidence/phase-7/lock.txt), and a deleted or false database record was noticed and not believed. But it can add false objects, which you then pass over with `--stored-before`, and it can stop new backups, which `akuda watch` reports. When an object's lock ends, the key can delete it. Whoever can administer your Cloudflare account can remove the lock. A database made by an earlier version has no signed records until its next restore.
- **The second copy is a little behind**, normally seconds. It is made by the gateway on the same server, so what had not been copied when the server died is only in the first bucket. The gateway never deletes there: `akuda prune --copy` does. Someone who takes over the server has the keys of both buckets, so lock both.
- **`akuda watch` cannot report the death of its own server.** Run it on another one, or let something else watch that server.
- **The gateway sets no limits.** One machine can fill the bucket, or slow down the archiving of the others.
- **The bucket grows until you prune it, and commands get slower with it.** Every backup is a full one, every 6 hours. `akuda prune` deletes old ones, but only when you run it, and not what a new restore may still read. `status`, `create` and `restore` read the whole list of archived WAL. For a database that writes all the time that is, calculated and not measured, 14 requests after a day, 381 after 30 days and about 4,600 after a year. An idle database costs about 23,000 reads a day, also calculated.
- **A restore that fails or is killed leaves its machine behind**, with the encryption key on it, and cannot go on. If it was killed after `--replace` had stopped the original, that stays stopped until you start it. Akuda prints the command for it first.
- **If only the last step of a restore fails**, the port, no command can open the port later. Akuda says so, and the data is safe.
- **`create` can get stuck for good** if its machine stops at a bad moment. The database's name is then taken.
- **Some waits have no end**: for a recovery, for a first backup, and in the guest service for a scheduled backup that hangs, which holds up all later ones.
- **Postgres has fixed settings.** `shared_buffers` stays at 128 MB, whatever `--memory` says. The WAL interval of 10 seconds and the backup interval of 6 hours have no option. `akuda status` shows some problems of the guest service only with `--json`.
- **The unit tests cover the commands and the rules, and little of the rest.** The gateway program and the guest service have none, and GitHub's checks run no test on virtax. Most of what this page claims rests on the recorded runs.

## The zero-loss mode

It is off unless you switch it on, and then these come with it:

- **Writes are slower.** Each commit waits until a second server has it on its disk too: 2.8 ms in place of 0.7 for one commit, and 380 in place of 496 `pgbench` transactions a second, see [the price](../RESULTS.md#what-the-zero-loss-mode-costs).
- **Writes stop when the second server or its receiver is down**, or its disk is full. Nothing is confirmed falsely, and `akuda status` says why. `akuda zero-loss off` releases them.
- **A cancelled commit can be saved on the first server without being on the second one.** Postgres then answers with a warning. Such a commit is not confirmed, and a takeover can lose it.
- **A client can leave the mode for itself**, with `synchronous_commit`. Its commits are then not covered.
- **After a restart, the old server can show writes that were never confirmed.** After a takeover it accepts no new ones from clients.
- **The second server can read the data.** It holds the received changes, the copy and the recovery kit's key. Protect it like the first.
- **If both servers are lost at once, the bucket is left**, with seconds lost: [4.18 s](../evidence/phase-11/deleted-both.txt) in our test.
- **After a takeover the mode is off** until you give the database another second server. Until the first new backup is done, some seconds, it cannot be restored from the bucket either.
- **The automatic takeover sees only whether the server answers.** If Postgres hangs on a server that still answers, it does nothing: use `akuda takeover`. A server that shuts down slowly also answers for a while. In [one deletion](../evidence/phase-11/deleted-load.txt) clients waited 98.8 s because of that.
- **A slow disk on the second server makes a takeover slower.** With a 500 GB `pd-standard` disk there, the first new write came up to [14.7 s](../evidence/phase-11/earlier/auto-cuts-1-f3141e5.txt) after the cut by itself, and up to [12.7 s](../evidence/phase-11/earlier/cuts-1-f3141e5.txt) after the command. Give it an SSD.
- **After a false alarm the copy stays awake** for up to 4 hours, and takes its memory meanwhile. A copy that is stopped while it falls asleep reads the log again from its last checkpoint. How long that takes after very heavy writes was not measured.
- **It can guess wrong.** If only the network between the two servers is away for 6 seconds, it takes over although the first one lives. That costs a switch, and no confirmed write. Switch it off before you restart the first server.
- **It needs the bucket to decide.** If the second server cannot reach the bucket, no takeover begins.
- **Whoever has the bucket's key can mislead a takeover.** The note that commits wait is in the database's record there. A false one is refused or warned about, but it can hold up a takeover.
- **A sleeping copy costs storage.** Each sleep keeps about 0.26 GiB of virtax's pool until the copy is removed. It sleeps at most 6 times a day, and stays awake once less than 35% of the pool is free.
- **Tried only with two servers in one Google Cloud zone**, and databases of 1 CPU and 1 GB of memory. Farther apart, every commit takes longer.

**Not proven yet:** databases over 5 GB, a disk that runs full, and servers other than Google Cloud `n2-standard-4`.

**Not built yet:** commands to list or delete a database or a fork, to check a server (`doctor`), and to change a port or a password. Pruning on a schedule. Resuming a restore. Incremental backups and parallel uploads of WAL. Public container images, and base images that are pinned by digest and not only by tag.
