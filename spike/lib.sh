# Shared by the day-one tests.
cd "$(dirname "${BASH_SOURCE[0]}")"
. ~/virtax-one/env.sh
GW=http://10.64.255.200:9000
GWLOG=/var/lib/virtax/services/host/akuda-gateway/log
TMP=$(mktemp -d); failed=0
id() { jq -r .id; }
check() { if [[ "$3" == "$2" ]]; then echo "ok    $1: $3"; else echo "FAIL  $1: got '$3', want '$2'"; failed=1; fi; }
verdict() { if [[ $failed == 0 ]]; then echo "$1 PASS"; else echo "$1 FAIL"; exit 1; fi; }
# For the tests that use the bucket. The keys stay off command lines.
r2() { set -a; . ~/.config/akuda/r2.env; set +a; }
operator() { local m=$1 p=$2; shift 2; curl -sS --fail-with-body --retry 3 -X "$m" --aws-sigv4 aws:amz:auto:s3 -K <(printf 'user = "%s:%s"\n' "$R2_KEY_ID" "$R2_SECRET") "$@" "$R2_ENDPOINT/$R2_BUCKET$p"; }
put() { operator PUT "$1" --data-binary "$2" >/dev/null; }
keys() { operator GET "?list-type=2&prefix=${1//\//%2F}" | grep -o '<Key>[^<]*' | sed 's/<Key>//' || true; }
lineage() { echo "lin_01$(head -c 400 /dev/urandom | tr -dc 0-9A-HJKMNP-TV-Z | head -c 24)"; }
remove_objects() { local n=0 k p; for p in "$@"; do for k in $(keys "$p"); do operator DELETE "/$k" >/dev/null && n=$((n+1)); done; done; echo "removed the $n objects of this run from the bucket"; }
