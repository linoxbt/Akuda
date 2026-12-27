#!/usr/bin/env bash
# F2: fork a database under load. The fork's writes to the archive get 403, the
# parent's archive is unchanged, and the fork's WAL folder stops growing.
GUEST=on
. "$(dirname "$0")/forktest.sh"
