#!/usr/bin/env bash
# Steps 1 to 4 of docs/INSTALL.md on a clean server, pasted block by block into a real
# terminal: by-hand.sh SERVER. README_BRANCH clones another branch than main. Needs R2_*.
set -euo pipefail
cd "$(dirname "$0")/../.."; T=$(mktemp -d); trap 'rm -rf "$T"' EXIT
export README_BEFORE_KIT=true
python3 test/failure/readme.py "$T/log" step:1 step:2 step:3 step:4 "type:vx version; vx node list; vx disk list; sudo readlink /proc/\$(pgrep -x akuda-gateway)/exe; git log -1 --format=%H" -- "$1"
