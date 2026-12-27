#!/usr/bin/env bash
# Runs the failure tests and prints each one's output when it ends. F6 and F7
# stop the gateway for all databases, so they run alone.
# F8 and F10 need a second server and are not here.
set -uo pipefail
cd "$(dirname "$0")"
out=$(mktemp -d); trap 'rm -rf "$out"' EXIT
run() { ./"$1".sh >"$out/$1" 2>&1; echo $? >"$out/$1.code"; echo "=== ${1^^}: exit $(cat "$out/$1.code")"; cat "$out/$1"; }
for t in f9 f1 f4; do run $t >"$out/$t.all" & done
wait
cat "$out"/f{9,1,4}.all
for t in f2 f3; do run $t >"$out/$t.all" & done
wait
cat "$out"/f{2,3}.all
for t in f5 f7 f6; do run $t; done
! cat "$out"/*.code | grep -qv '^0$'
