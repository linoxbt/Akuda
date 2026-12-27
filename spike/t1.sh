#!/usr/bin/env bash
# T1: the server can run virtax: KVM, a new enough kernel, and all nodes alive.
set -euo pipefail
. "$(dirname "$0")/lib.sh"
ls -l /dev/kvm; uname -r; vx version; vx node list
check "/dev/kvm is there" yes "$([[ -c /dev/kvm ]] && echo yes || echo no)"
check "kernel is 6.17 or later" yes "$(printf '6.17\n%s\n' "$(uname -r)" | sort -V -C && echo yes || echo no)"
check "worker and ingress nodes that are not alive" 0 "$(vx node list | awk '$2 == "worker" || $2 == "ingress"' | grep -vc ' alive ' || true)"
check "worker and ingress nodes" 2 "$(vx node list | awk '$2 == "worker" || $2 == "ingress"' | wc -l)"
verdict T1
