#!/usr/bin/env bash
# F3: fork a database without the guest service. Still 403: the gateway alone
# keeps the archive safe.
GUEST=off
. "$(dirname "$0")/forktest.sh"
