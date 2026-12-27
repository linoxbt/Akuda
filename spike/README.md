# Phase 0: the day-one tests

Throwaway code. Results and output are in [evidence](../evidence/README.md).

`t1.sh` to `t6.sh` need `~/virtax-one/env.sh`, the gateway as a host service, and
for T3 and T4 the bucket's keys in `~/.config/akuda/r2.env`. `t2b.sh` needs the
machines that `t2.sh` leaves. `clean.sh` removes what they made on the server.

`service/` was the host service before the real gateway could ask virtax who
calls. The tests now go through the real gateway.

Learned on the way:

- `virtax-install` runs on the server itself, over SSH to its private address.
- `WhoIs` answers gRPC `NotFound` when no machine has the address.
- `WhoIs` uses the request's context: a caller that hangs up cancels it.
- virtax refuses an address that another net has, on a separate network too, and
  a request sent from another machine's address does not reach the service.
- A fork's log starts with its parent's lines, because the log is in memory.
- An oci machine has no `/dev/disk/by-id`. The name of a disk is in
  `/sys/block/vd*/serial`.
