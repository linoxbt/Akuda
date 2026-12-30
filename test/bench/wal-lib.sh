# Shared by the WAL benchmarks: databases for bin/walbench, with WAL segments of 16 or
# 64 MB. Nothing here changes Akuda: a database is made by akuda create, and what
# differs is set in it afterwards.
. "$(dirname "${BASH_SOURCE[0]}")/lib.sh"
in_shop() { in_machine "$M" -- bash -c "$1"; }
# base SIZE: a database with segments of SIZE MB, stopped after that. ID[SIZE] and so on keep it.
# "before" is one with segments of 16 MB and the akuda-wal that $BEFORE names.
declare -A ID LINEAGE PASS
base() {
  local size=$1 first=$NAME
  NAME=$NAME-$size; KIT=$TMP/$NAME.json; shop_up; NAME=$first
  ID[$size]=$M LINEAGE[$size]=$LIN PASS[$size]=$PASSWORD
  vx machine fs write "$M" /usr/local/bin/walbench <bin/walbench >/dev/null; in_shop "chmod 755 /usr/local/bin/walbench"
  if [[ $size == before ]]; then
    vx machine fs write "$M" /usr/local/bin/akuda-wal <"$BEFORE" >/dev/null; in_shop "chmod 755 /usr/local/bin/akuda-wal"
    echo "      its akuda-wal is now that of $(go version -m "$BEFORE" | sed -n 's/.*vcs.revision=//p' | cut -c1-12)"
  elif [[ $size != 16 ]]; then
    # Postgres fixes the size when a database is made, and akuda create has no option for
    # it. pg_resetwal changes it while Postgres is stopped, so it runs in the next start.
    # The WAL goes on at 1/0, because the names of 64 MB segments begin again at 0 and
    # the archive has those of the first 16 MB ones.
    sql "alter system set min_wal_size = '320MB'" >/dev/null # at least twice the segment
    in_shop "sed -i '1a if [ ! -e /var/lib/postgresql/data/resized ]; then gosu postgres pg_resetwal --wal-segsize=$size -l 000000010000000100000000 /var/lib/postgresql/data/pgdata >\&2 \&\& touch /var/lib/postgresql/data/resized; fi' /usr/local/bin/docker-entrypoint.sh; sync"
    use $size; drained "$M" || true
  fi
  echo "      WAL segments: $(sql "show wal_segment_size"), max_wal_size $(sql "show max_wal_size"), shared_buffers $(sql "show shared_buffers"), $(vx machine get "$M" --json | jq -r '.shape | "\(.cpus // .vcpus) CPU"'), $(in_shop "free -m" | awk '/Mem/ {print $2}') MB of memory"
}
answers_sql() { [[ "$(sql "select not pg_is_in_recovery()")" == t ]]; }
# use SIZE: only that database runs, freshly started, with nothing in memory.
use() {
  local size
  for size in "${!ID[@]}"; do vx machine stop "${ID[$size]}" --wait >/dev/null 2>&1 || true; done
  M=${ID[$1]} LIN=${LINEAGE[$1]} PASSWORD=${PASS[$1]}
  vx machine start "$M" --wait >/dev/null 2>&1
  within 60 answers_sql || { vx machine logs "$M" | tail -20 | show; check "the database starts" yes no; exit 1; }
  target "$M" "$PASSWORD"
}
# pushes N: how many at once. 1 is Akuda's own archive_command, untouched.
pushes() {
  in_shop "rm -rf /tmp/walbench"
  if [[ $1 == 1 ]]; then sql "alter system reset archive_command" >/dev/null
  else sql "alter system set archive_command = '/usr/local/bin/walbench push $1 \"%p\"'" >/dev/null; fi
  sql "select pg_reload_conf()" >/dev/null
}
gateway_cpu() { awk '{print ($14 + $15) / 100}' "/proc/$(gateway_pid)/stat"; }
wal_bytes() { sql "select pg_current_wal_insert_lsn() - '0/0'::pg_lsn"; }
calc() { awk "BEGIN {printf \"$1\", $2}"; }
