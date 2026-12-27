#!/usr/bin/env bash
# Runs the failure tests that need no virtax at the same time, and prints each
# one's output when it ends. Not final results: see lib.sh.
set -uo pipefail
cd "$(dirname "$0")"
OUT=$(mktemp -d)
trap 'rm -rf "$OUT"' EXIT
code=0
for t in ${TESTS:-f9 f4 f1 f5 f7 f6}; do
  { ./$t.sh >"$OUT/$t" 2>&1; echo $? >"$OUT/$t.code"; } &
done
wait
for t in ${TESTS:-f9 f4 f1 f5 f7 f6}; do
  echo "=== ${t^^}: exit $(cat "$OUT/$t.code")"
  cat "$OUT/$t"
  [[ $(cat "$OUT/$t.code") == 0 ]] || code=1
done
exit $code
