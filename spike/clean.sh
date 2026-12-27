#!/usr/bin/env bash
# Removes only what the scripts here made: names that start with t2, t4, t5 or t6.
. ~/virtax-one/env.sh
mine() { vx $1 list --json | jq -r ".$2[] | select((.name // \"\") | test(\"^t[2456]b?-|^t[2456]\$\")) | .id"; }
for m in $(mine machine machines); do (vx machine stop $m --wait >/dev/null 2>&1; for i in 1 2 3 4 5 6; do vx machine remove $m --disks all >/dev/null 2>&1 && break; sleep 1; done) & done; wait
for p in $(mine point points); do vx point remove $p >/dev/null; done
for d in $(vx disk list --unused --json | jq -r '.disks[]|select((.name//"")|test("^t[2456]b?-"))|.id'); do for i in 1 2 3 4 5; do vx disk remove $d >/dev/null 2>&1 && break; sleep 1; done; done
for n in $(mine network networks); do vx network remove $n >/dev/null; done
echo "left:"; vx machine list; vx disk list; vx point list; vx network list
