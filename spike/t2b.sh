#!/usr/bin/env bash
# T2b: can a fork be taken for its parent by using the parent's address?
set -uo pipefail
. ~/virtax-one/env.sh; . ~/akuda/spike/out/t2.env
addr() { vx machine get "$1" | grep -oE '10\.64\.[0-9.]+' | head -1; }
PA=$(addr $P); FA=$(addr $F); echo "parent $P at $PA, fork $F at $FA"
ask='(printf "GET /who?tag=TAG HTTP/1.0\r\n\r\n"; sleep 3) | timeout 6 nc -s ADDR 10.64.255.200 9000 | tail -1'
echo "--- control: the fork asks with nc from its own address"
vx machine exec $F -- sh -c "$(sed "s/ADDR/$FA/;s/TAG/control2/" <<<"$ask")"
echo "--- the fork takes the parent's address inside itself and asks from it"
vx machine exec $F -- sh -c "ip addr add $PA/32 dev eth0; ip -4 addr show eth0 | grep inet; $(sed "s/ADDR/$PA/;s/TAG/spoof2/" <<<"$ask")"
vx machine exec $F -- ip addr del $PA/32 dev eth0
echo "--- what the service saw from the spoof attempts"
sudo grep '"tag":"\(control2\|spoof2\)"' /var/lib/virtax/services/host/akuda-spike/log | cut -c1-260
echo "--- does the parent still get its own id?"
vx machine exec $P -- wget -qO- "http://10.64.255.200:9000/who?tag=after"
echo "--- every distinct answer the fork's inherited loop ever got, with counts"
vx machine logs $F | grep -o '{.*}\|wget:.*' | sort | uniq -c
echo "--- the parent's log holds the same first lines, so those 4 were copied with the memory"
vx machine logs $P | head -4 | sort | uniq -c
