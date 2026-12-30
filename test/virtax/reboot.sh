#!/usr/bin/env bash
# The server is started again while a database runs on it: reboot.sh SERVER DATABASE
# Shows from which file the gateway runs, before and after, and that the database comes
# back by itself and goes on archiving. Runs on another computer, with ssh to SERVER.
set -euo pipefail
SERVER=$1 DB=$2 failed=0
there() { ssh -n -o BatchMode=yes -o ConnectTimeout=5 "$SERVER" ". ~/akuda-env.sh; $1"; }
check() { if [[ "$3" == "$2" ]]; then echo "ok    $1: $3"; else echo "FAIL  $1: got '$3', want '$2'"; failed=1; fi; }
gateway() {
  echo "      virtax $(there 'vx version'), up since $(there 'uptime -s') UTC"
  check "the gateway's program" /opt/akuda/akuda-gateway "$(there 'sudo readlink /proc/$(pgrep -x akuda-gateway)/exe')"
  check "it is the one of this build" yes "$(there 'cmp -s /opt/akuda/akuda-gateway ~/akuda/bin/akuda-gateway && echo yes || echo no')"
  echo "      it runs as $(there 'ps -o user:40= -C akuda-gateway'), and /opt/akuda is $(there 'stat -c "%U %a" /opt/akuda /opt/akuda/akuda-gateway | xargs')"
  check "it answers" yes "$(there 'curl -s -m 5 -o /dev/null http://10.64.255.200:9000/ && echo yes || echo no')"
}
sql() { there "vx machine exec $M -- psql -h /var/run/postgresql -U postgres -d app -XAtc \"$1\""; }
state() { there "akuda status $DB --json" 2>/dev/null | jq -r .state 2>/dev/null || echo none; }
M=$(there "akuda status $DB --json" | jq -r .machine)
gateway; check "$DB" PROTECTED "$(state)"
sql "create table if not exists reboots(at timestamptz)" >/dev/null; sql "insert into reboots values (now())" >/dev/null
rows=$(sql "select count(*) from reboots"); boot=$(there 'cat /proc/sys/kernel/random/boot_id')
echo "--- sudo reboot"; start=$SECONDS
there 'sudo systemctl reboot' || true
until [[ "$(there 'cat /proc/sys/kernel/random/boot_id' 2>/dev/null || echo "$boot")" != "$boot" ]]; do ((SECONDS - start < 240)) || { echo "FAIL  it did not come back"; exit 1; }; sleep 2; done
echo "      it answers over ssh again after $((SECONDS - start)) s"
until [[ "$(state)" == PROTECTED ]]; do ((SECONDS - start < 300)) || break; sleep 2; done
echo "      $DB is $(state) $((SECONDS - start)) s after the order"
gateway; check "$DB" PROTECTED "$(state)"
check "the same machine" "$M running" "$M $(there "vx machine get $M --json" | jq -r .phase)"
check "its rows" "$rows" "$(sql "select count(*) from reboots")"
last=$(sql "select last_archived_wal from pg_stat_archiver"); sql "insert into reboots values (now())" >/dev/null; sleep 16
now=$(sql "select last_archived_wal from pg_stat_archiver"); check "a new write is archived within 16 s" yes "$([[ -n "$now" && "$now" != "$last" ]] && echo yes || echo no)"
there "akuda status $DB" | sed 's/^/      /'
[[ $failed == 0 ]] && echo "REBOOT PASS" || { echo "REBOOT FAILED"; exit 1; }
