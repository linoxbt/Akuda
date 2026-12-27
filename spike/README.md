# Phase 0: the day-one tests

Throwaway code. Server: Google Cloud n2-standard-4, Ubuntu 26.04, kernel
7.0.0-1022-gcp, virtax 0.1.23, one node, 2026-12-27. Output is in `out/`.

| Test | Result | Output |
| --- | --- | --- |
| T1 Server | pass | `t1.txt` |
| T2 Fork identity | pass | `t2.txt`, `t2b.txt`, `t2-nosuchcaller.txt` |
| T3 Reach | pass | `t3a.txt`, `t4.txt` |
| T4 WAL-G through the gateway | pass, on real R2 | `t4.txt` |
| T5 Data disk | pass | `t5.txt` |
| T6 Raw disk | pass | `t6.txt` |

The service is started by a stock busybox image and runs a binary from
`/opt/akuda-spike` on the server, so nothing had to be published. The real gateway has replaced
it since, so T2 and T4 need it back in `cluster.toml` to run again.

Learned on the way:

- `virtax-install` runs on the server itself, over SSH to its private address.
- `WhoIs` answers gRPC `NotFound` when no machine has the address.
- `WhoIs` uses the request's context: a caller that hangs up cancels it.
- virtax refuses an address that another net has, on a separate network too, and
  a request sent from another machine's address does not reach the service.
- A fork's log starts with its parent's lines, because the log is in memory.
- An oci machine has no `/dev/disk/by-id`. The name of a disk is in
  `/sys/block/vd*/serial`.
- Copying a 10 GiB raw disk in 4 MiB blocks took 116 s (89 MB/s).
