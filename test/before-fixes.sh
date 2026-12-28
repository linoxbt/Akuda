#!/usr/bin/env bash
# Shows that the tests of the audit's fixes can fail: runs them on the last commit
# before the fixes, where every one must fail, and then on this one, where all must
# pass. Needs Go, a C compiler, Python 3, git and the internet, but no server.
set -euo pipefail
cd "$(dirname "$0")/.."
BEFORE=${BEFORE:-98f47b3adef11edd24b4d407770245b52eac1884}
HERE=$PWD OLD=$(mktemp -d)/repo wrong=0
trap 'git worktree remove --force "$OLD"; rmdir "$(dirname "$OLD")"' EXIT
git worktree add -q --detach "$OLD" "$BEFORE"
cp cmd/akuda/cli_test.go cmd/akuda/fakes_test.go "$OLD/cmd/akuda/"
cp scripts/evidence_test.py "$OLD/scripts/"
says() { if [[ "$3" == "$2" ]]; then echo "ok    $1: $3"; else echo "WRONG $1: $3, and not $2"; wrong=1; fi; }
commands() { (cd "$1" && go test -count=1 -v ./cmd/akuda 2>&1 || true) >"$2"; } # DIRECTORY FILE
result() { sed -n "s/^--- \(PASS\|FAIL\): $1 .*/\1/p" "$2"; }

commands "$OLD" "$OLD.before" & commands "$HERE" "$OLD.after" & wait
echo "--- the commands, with a virtax and a bucket that are fakes: before the fixes, $(git rev-parse --short "$BEFORE"), and now, $(git rev-parse --short HEAD)"
for t in $(sed -n 's/^func \(Test[A-Za-z]*\)(.*/\1/p' cmd/akuda/cli_test.go | grep -v '^TestMain$'); do
  says "$t" "FAIL, then PASS" "$(result "$t" "$OLD.before"), then $(result "$t" "$OLD.after")"
done
echo "--- why each failed before"
grep -E '^ +[a-z_]+_test\.go:[0-9]+:' "$OLD.before" | cut -c1-230

echo "--- make evidence, given bad recordings"
for d in "$OLD" "$HERE"; do
  echo "      $([[ $d == "$OLD" ]] && echo before || echo now):"
  (cd "$d" && python3 scripts/evidence_test.py) >"$OLD.evidence" && code=0 || code=$?
  grep -E '^(ok|FAIL)  ' "$OLD.evidence" | sed 's/^FAIL  /not noticed: /; s/^ok    /as wanted:   /; s/^/      /'
  says "exit code" "$([[ $d == "$OLD" ]] && echo 1 || echo 0)" $code
done

echo "--- known vulnerabilities, by govulncheck"
for d in "$OLD" "$HERE"; do
  (cd "$d" && go run golang.org/x/vuln/cmd/govulncheck@v1.11.0 ./...) >"$OLD.vuln" 2>&1 || true
  echo "      golang.org/x/net $(cd "$d" && go list -m -f '{{.Version}}' golang.org/x/net)"
  found=$(sed -n 's/^Vulnerability #[0-9]*: //p' "$OLD.vuln" | xargs)
  says "found" "$([[ $d == "$OLD" ]] && echo GO-2026-7051 || echo none)" "${found:-$(grep -q 'No vulnerabilities found' "$OLD.vuln" && echo none || tail -1 "$OLD.vuln")}"
done
rm -f "$OLD".*
[[ $wrong == 0 ]] && echo "BEFORE AND AFTER OK" || echo "BEFORE AND AFTER WRONG"
exit $wrong
