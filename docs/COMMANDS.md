# Commands

| Command | What it does |
| --- | --- |
| `akuda create NAME` | A new database, its recovery kit and its first backup. Goes on where it stopped if it was killed |
| `akuda status NAME` | PROTECTED, LAGGING or UNPROTECTED, how many seconds are at risk, and the times you can restore to |
| `akuda backup NAME` | A full backup now. The guest service also takes them on a schedule |
| `akuda fork NAME --name FORK` | A running copy with a password of its own and no access to the backups |
| `akuda drill NAME --kit FILE` | A test restore that checks the data and removes itself |
| `akuda watch NAME --kit FILE --alert COMMAND` | Runs until you stop it. Does a drill every day, and runs your command when the database is not PROTECTED, when a drill fails, and when it is well again |
| `akuda prune NAME --kit FILE --keep 7d` | Lists the backups that no restore within the last 7 days needs, and deletes them with `--yes` |
| `akuda mcp` | Tools for an AI agent, over MCP on standard input and output. `--allow-fork` and `--allow-restore` add those two. It has no tool that deletes, stops or shows a key |
| `akuda zero-loss on NAME --receiver ADDRESS` | Makes every commit wait until a second server has it too. `off` ends that and releases what waits. An option, see [the zero-loss mode](INSTALL.md#the-zero-loss-mode) |
| `akuda standby NAME --link FILE --kit FILE` | On the second server: receives every change, and keeps a sleeping copy of the database. `--remove` takes it away |
| `akuda takeover NAME` | On the second server: shuts the first one out, and makes the copy the database. `--auto on` lets the second server do it by itself once the first one is gone |
| `akuda lock-check` | Tries to delete a small new object among the backups, to show whether the bucket's lock works |
| `akuda restore NAME --latest` or `--at TIME` | The database again, on a new machine. `--replace` stops an original that still runs on this server. `--dry-run` only says what would be restored |

`create`, `fork` and `restore` want `--from CIDR` or `--public`, also for a port that exists already. `--json` prints the result for a script. `restore` and `drill` take `--from-copy`, to read from the second bucket. `restore --at` takes `--stored-before TIME`, to leave out what somebody added to the bucket later.

| Exit code | Meaning |
| --- | --- |
| 0, 1, 2 | Success, a failure without a code of its own, bad input |
| 3, 4, 7 | Not found, not possible now, the bucket does not answer or its answer is unclear |
| 10 | Restored, but the check found something wrong |
| 11 | The archive ends before the time that was asked for |

After a failed restore, Akuda reads the database's record again and says whether it is unchanged, has changed, or could not be read.

## How Cloudflare R2 is used

- **It is the only thing that has to survive.** Backups, WAL and the records of who owns what are all there, under `akuda/v1/`.
- **It holds nothing readable.** Backups and WAL are encrypted before they leave the database's machine. The key is in your kit and never in the bucket.
- **Nothing is written twice.** Every upload says "only if this does not exist yet", so a backup cannot be replaced, not even by its owner.
- **One key, in one place.** Use a key that is limited to one bucket. Only the gateway and the `akuda` command have it.
