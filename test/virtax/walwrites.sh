#!/usr/bin/env bash
# How much a new database writes to its disks for 40 WAL segments of 16 MB: about
# that much, and not twice. Needs what test/failure/lib.sh needs.
. "$(dirname "$0")/../failure/lib.sh"
written() { in_machine "$M" -- sh -c 'cat /sys/block/vd*/stat' | awk '{s += $7} END {printf "%d", s * 512 / 1e6}'; }
shop_up
echo "      wal_init_zero = $(sql "show wal_init_zero")"
sql "create procedure fill(n int) language plpgsql as \$\$ begin for i in 1..n loop
  insert into bulk select gen_random_bytes(1024) from generate_series(1, 1000); commit; perform pg_switch_wal(); commit; end loop; end \$\$" >/dev/null
sql checkpoint >/dev/null; before=$(written); start=$(date +%s%N)
sql "call fill(40)" >/dev/null
mb=$(($(written) - before))
echo "      40 segments are 671 MB. The database wrote $mb MB to its disks in $((($(date +%s%N) - start) / 1000000)) ms"
check "that is less than 1000 MB" yes "$([[ $mb -lt 1000 ]] && echo yes || echo no)"
finish
