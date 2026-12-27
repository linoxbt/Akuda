#!/usr/bin/env bash
# F6: stop the gateway for 5 minutes under load. The database must go on
# accepting writes, and the archive must catch up. A rehearsal, not a final
# result: see lib.sh.
. "$(dirname "$0")/lib.sh"

OUTAGE=${OUTAGE:-300} # seconds
wal_size() { sql "select pg_size_pretty(sum(size)) || ', waiting: ' || (select count(*) from pg_ls_archive_statusdir() where name like '%.ready') from pg_ls_waldir()"; }

shop_up
start_writer 20ms
reach 200
echo "      WAL on disk: $(wal_size)"

echo "--- the gateway is away for $OUTAGE s"
docker stop -t 1 $P-gw >/dev/null
before=$(rows)
for i in 1 2 3 4 5; do
  sleep $((OUTAGE / 5))
  echo "      $((OUTAGE / 5 * i)) s: $(rows) rows confirmed, WAL on disk: $(wal_size)"
done
during=$(($(rows) - before))
check "rows confirmed meanwhile, at least 10 a second" yes "$([[ $during -ge $((OUTAGE * 10)) ]] && echo yes || echo "no, $during")"
check "times that the writer was held up" 0 "$(grep -c 'not confirmed' "$TMP/writer.out" || true)"
check "failed attempts" yes "$([[ $(sql "select failed_count from pg_stat_archiver") -gt 0 ]] && echo yes || echo no)"

echo "--- it is back"
last=$(sql "select pg_walfile_name(pg_current_wal_lsn())")
docker start $P-gw >/dev/null
start=$SECONDS
check "archive caught up" yes "$(within 180 archived $last && echo yes || echo no)"
echo "      after $((SECONDS - start)) s, WAL on disk: $(wal_size)"

stop_writer
within 90 archived "$(segment 1)" || true
docker kill $P-owner >/dev/null
check "restore --latest" 0 "$(restore latest --latest)"
check "verify" 0 "$(verify latest)"
check "rows lost" 0 "$(value 'rows lost')"
check "holes" 0 "$(value holes)"
finish
