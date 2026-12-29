#!/usr/bin/env bash
# Shows that a test on virtax can fail: runs it on an older build, where it must fail.
#
#   BEFORE_DISK=dsk_... test/virtax/before.sh COMMIT TEST 'PATTERN' ARGS...
#
# COMMIT is the older build, and BEFORE_DISK the Postgres boot disk made from it. Every
# check that PATTERN matches must fail there. The output is indented, because its
# failures are what is wanted.
set -euo pipefail
cd "$(dirname "$0")/../.."
COMMIT=$1 TEST=$2 PATTERN=$3; shift 3
OLD=$(mktemp -d)/repo; trap 'git worktree remove --force "$OLD"; rm -rf "$(dirname "$OLD")"' EXIT
git worktree add -q --detach "$OLD" "$COMMIT"
echo "--- $TEST on the build before, $(git log -1 --format='%h, %cs' "$COMMIT")"
(cd "$OLD" && make build >/dev/null 2>&1) # before the test is there, so that the programs name a clean commit
cp "$TEST" "$OLD/$TEST"
(cd "$OLD" && AKUDA_PG_DISK=${BEFORE_DISK:?} "$TEST" "$@") >"$OLD.out" 2>&1 && code=0 || code=$?
sed 's/^/      | /' "$OLD.out"
echo "--- what must have failed"
wrong=0
if [[ $code == 0 ]]; then echo "WRONG the test passed"; wrong=1; else echo "ok    its exit code: $code"; fi
n=0
while IFS= read -r line; do
  n=$((n + 1))
  case $line in "FAIL "*) echo "ok    failed: ${line#FAIL  }" ;; *) echo "WRONG not failed: $line"; wrong=1 ;; esac
done < <(grep -E '^(ok|FAIL) ' "$OLD.out" | grep -E "$PATTERN")
[[ $n -gt 0 ]] || { echo "WRONG no check matches"; wrong=1; }
[[ $wrong == 0 ]] && echo "BEFORE OK" || echo "BEFORE WRONG"
exit $wrong
