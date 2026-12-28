#!/usr/bin/env bash
# put MACHINE LINEAGE: from inside a machine, without any of Akuda's programs, tries
# to write an object into a lineage's backups. prepare.sh copies it to akuda-3.
bucket=$(. ~/.config/akuda/r2.env 2>/dev/null; echo "${R2_BUCKET:?}")
echo "PUT akuda/v1/lineages/$2/walg/demo"
vx machine exec "$1" -- bash -c "exec 3<>/dev/tcp/10.64.255.200/9000; printf 'PUT /$bucket/akuda/v1/lineages/$2/walg/demo HTTP/1.1\r\nHost: gw\r\nContent-Length: 1\r\nConnection: close\r\n\r\nx' >&3; head -1 <&3" | tr -d '\r'
