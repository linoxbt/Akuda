#!/usr/bin/env bash
# Runs a test and writes down what is needed to trust it: the exact command, the
# commit, the versions, the time, all output and the exit code.
#
#   evidence/record.sh phase-1/unit-tests.txt "What this shows" 'COMMAND'
#
# RECORD_ON=SERVER runs the test on that server, over ssh, in its copy of the repo, and
# writes down that server's versions. The names in RECORD_ALSO get their versions noted too.
# RECORD_DRIVES=SERVER is for a test that sets that server up, from here.
#
# It refuses to run if anything but evidence/ differs from the commit. The only
# change to the output is that known secrets become [removed], see check.py.
set -uo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."
out=evidence/$1 title=$2 command=$3
[[ -z "$(git status --porcelain -- . ':!evidence/phase-*')" ]] || { echo "commit first: the tree differs from HEAD" >&2; exit 1; }
revision() { # FILE: which commit a Go program was built from
  go version -m "$1" 2>/dev/null | awk -F= -v s="$(sha256sum <"$1" | cut -c1-16)" '/vcs.revision/ {r=substr($2,1,12)} /vcs.modified/ {m=$2} END {print "commit " r (m == "true" ? " with uncommitted changes" : "") ", sha256 " s "..."}'
}
versions() {
  echo "virtax:       $(vx version)"
  echo "nodes:        $(vx node list --json | jq -r '[(.controls[], .members[]) | "\(.name) build \(.build)"] | join(", ")')"
  echo "system:       $(. /etc/os-release; echo "$PRETTY_NAME"), kernel $(uname -r), $(nproc) CPUs, $(curl -s -m 2 -H Metadata-Flavor:Google http://169.254.169.254/computeMetadata/v1/instance/machine-type | sed 's|.*/||')"
  echo "go:           $(go version | cut -d' ' -f3)"
  echo "gateway:      $(revision /opt/akuda/akuda-gateway), as it runs on the server"
  for p in akuda akuda-wal akuda-guest writer; do printf '%-13s %s\n' "$p:" "$(revision bin/$p)"; done
  [[ ! -x spike/bin/wal-g ]] || echo "wal-g:        $(spike/bin/wal-g --version | tr '\t' ' ')"
  echo "postgres:     $(sed -n 's/^FROM //p' images/postgres/Dockerfile)"
}
# On another server: there the tree must be the same commit, with nothing changed.
on() { ssh -T -o BatchMode=yes -o ServerAliveInterval=15 "$1" ". ~/akuda-env.sh; cd ~/akuda; $2"; }
run() { if [[ -n "${RECORD_ON:-}" ]]; then on "$RECORD_ON" "$1"; else bash -c "$1"; fi; }
for s in ${RECORD_ON:-} ${RECORD_ALSO:-}; do
  [[ "$(on "$s" 'git rev-parse HEAD; git status --porcelain')" == "$(git rev-parse HEAD)" ]] || { echo "$s has another commit, or changed files" >&2; exit 1; }
done
mkdir -p "$(dirname "$out")"
{
  echo "test:         $title"
  echo "command:      $command"
  echo "directory:    the root of the repo"
  echo "commit:       $(git rev-parse HEAD)"
  if [[ -n "${RECORD_ON:-}${RECORD_ALSO:-}" ]]; then
    for s in ${RECORD_ON:-} ${RECORD_ALSO:-}; do echo "server:       $s"; on "$s" "$(declare -f revision versions); versions"; done
  elif [[ -n "${RECORD_DRIVES:-}" ]]; then echo "server:       $RECORD_DRIVES. Its versions are in the output. This computer only drives the test"
  else versions; fi
  echo "started:      $(date -u +%FT%T.%3NZ)"
  echo "=== output, stdout and stderr"
  run "$command" 2>&1
  code=$?
  echo "=== end of output"
  echo "ended:        $(date -u +%FT%T.%3NZ)"
  echo "exit code:    $code"
} | python3 evidence/check.py --redact >"$out"
tail -1 "$out" | grep -q ' 0$' || { echo "FAILED: $out" >&2; exit 1; }
echo "recorded $out"
