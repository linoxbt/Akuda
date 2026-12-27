#!/usr/bin/env bash
# T6: a helper reads and writes disks attached without a mount path, and a
# machine boots from a disk that the helper rebuilt block by block.
set -euo pipefail
. "$(dirname "$0")/lib.sh"
NET=$(vx network create --name t6 --json | id); N="--net eth0=$NET --egress eth0=none"
IMG=$(cat ~/virtax-one/disk-busybox)
disk() { local d; d=$(vx disk copy "$IMG" --name "$1" --json | id); vx disk wait "$d" >/dev/null 2>&1; echo "$d"; }
SRC=$(disk t6-source); HB=$(disk t6-helper-boot)
MARK=$(head -c 8 /dev/urandom | od -An -tx1 | tr -d ' \n')
echo "--- a source machine writes a marker, then stops"
S=$(vx machine create "$SRC" --name t6-source $N --wait --json -- sleep 600 | id)
vx machine exec "$S" -- sh -c "echo $MARK > /marker; sync"; vx machine stop "$S" --wait
SIZE=$(vx disk get "$SRC" --json | jq -r .size); echo "source disk $SRC, size $SIZE"
NEW=$(vx disk create 10G --name t6-rebuilt --json | id); vx disk wait "$NEW" 2>/dev/null
for i in 1 2 3 4 5 6 7 8; do vx machine remove "$S" >/dev/null 2>&1 && break; sleep 1; done
echo "--- helper with both disks and no mount path"
for i in 1 2 3 4 5 6 7 8; do H=$(vx machine create "$HB" --name t6-helper --memory 2G $N --block "src=$SRC" --block "dst=$NEW" --wait --json -- sleep 3600 2>$TMP/err | id) && [[ -n $H && $H != null ]] && break; cat $TMP/err; sleep 2; done
x() { vx machine exec "$H" -- sh -c "$1"; }
x 'ls -l /dev/disk/by-id/ /dev/vd* 2>&1; for b in /sys/block/vd*; do echo "$b serial=$(cat $b/serial)"; done; cat /proc/partitions; mount | grep -E "/dev/vd|by-id"'
DEV='s=/dev/disk/by-id/virtio-src; d=/dev/disk/by-id/virtio-dst; [ -e $s ] || { s=/dev/vdb; d=/dev/vdc; }'
echo "--- copy every 4 MiB block, zeros too"
time x "$DEV; dd if=\$s of=\$d bs=4M conv=fsync 2>&1; echo 3 > /proc/sys/vm/drop_caches"
echo "--- compare byte for byte"
time x "$DEV; cmp \$s \$d && echo identical"
vx machine stop "$H" --wait
for i in 1 2 3 4 5 6 7 8; do vx machine remove "$H" >/dev/null 2>&1 && break; sleep 1; done
echo "--- boot from the rebuilt disk"
R=$(vx machine create "$NEW" --name t6-rebuilt $N --wait --json --command sleep -- 600 | id); echo "machine $R"
GOT=$(vx machine exec "$R" -- cat /marker); echo "marker written $MARK, read $GOT"
[[ $GOT == "$MARK" ]] && echo "T6 PASS" || { echo "T6 FAIL"; exit 1; }
