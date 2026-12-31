#!/usr/bin/env bash
# The unit tests must not depend on the network of the computer they run on. This runs them
# in networks of their own, which end with the test and change nothing on this computer.
# usage: any-network.sh [go test arguments], by default -race ./...
#   none     only the computer itself, and no way to anywhere else
#   refuses  every address refuses each connection, as some routers and firewalls do
#   silent   every address is reachable, and nothing ever answers
# Needs Linux, sudo, ip and the Go modules on the disk: run make test once before.
set -uo pipefail
cd "$(dirname "$0")/.."
(($#)) || set -- -race ./...
failed=0
for network in none refuses silent; do
  case $network in
  none) make=: ;;
  refuses) make='ip route add local default dev lo' ;; # all addresses are this computer, with no listener
  silent) make='ip link add void type dummy; ip link set void up; ip route add default dev void; ip neigh add 192.0.2.1 lladdr 02:00:00:00:00:01 dev void' ;;
  esac
  echo "=== network: $network"
  # Only root may make a network. The tests run as the user, because root could read every file.
  sudo -n unshare --net bash -c "ip link set lo up; $make
    curl -s -o /dev/null --noproxy '*' --connect-timeout 1 http://192.0.2.1:1; echo \"a connection to 192.0.2.1 ends with curl's code \$? (7 is refused or no way there, 28 no answer)\"
    exec setpriv --reuid $(id -u) --regid $(id -g) --init-groups env HOME='$HOME' PATH='$PATH' GOPROXY=off go test -count=1 \"\$@\"" - "$@" || failed=1
done
((failed == 0)) && echo "ANY NETWORK PASS" || echo "ANY NETWORK FAIL"
exit $failed
