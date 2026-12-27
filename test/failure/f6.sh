#!/usr/bin/env bash
# F6: stop the gateway for 5 minutes under load. The database must go on
# accepting writes, and the archive must catch up.
. "$(dirname "$0")/lib.sh"

OUTAGE=${OUTAGE:-300} # seconds
wal_size() { sql "select pg_size_pretty(sum(size)) || ', waiting: ' || (select count(*) from pg_ls_archive_statusdir() where name like '%.ready') from pg_ls_waldir()"; }
brief() { status | jq -r '"\(.state), \(.seconds_at_risk | floor) s at risk"'; }

shop_up
start_writer 20ms
reach 200
echo "      WAL on disk: $(wal_size); status: $(brief)"

echo "--- the gateway is away for $OUTAGE s"
gateway_stop; start=$SECONDS
before=$(rows)
for i in 1 2 3 4 5; do
  sleep $((start + OUTAGE / 5 * i - SECONDS))
  echo "      $((SECONDS - start)) s: $(rows) rows confirmed, WAL on disk: $(wal_size); status: $(brief)"
done
during=$(($(rows) - before))
check "the gateway was away all the time" no "$(yes_no gateway_up)"
check "rows confirmed meanwhile, at least 10 a second" yes "$([[ $during -ge $((OUTAGE * 10)) ]] && echo yes || echo "no, $during")"
echo "      $during rows"
check "times that the writer was held up" 0 "$(grep -c 'not confirmed' "$TMP/writer.out" || true)"
check "failed attempts were counted" t "$(sql "select failed_count > 0 from pg_stat_archiver")"
check "state" LAGGING "$(status | jq -r .state)"

echo "--- it is back"
last=$(sql "select pg_walfile_name(pg_current_wal_lsn())")
start=$SECONDS
gateway_start
check "the archive caught up" yes "$(yes_no within 180 archived "$last")"
echo "      after $((SECONDS - start)) s, WAL on disk: $(wal_size); status: $(brief)"
check "state" PROTECTED "$(status | jq -r .state)"

stop_writer
last=$(segment 1)
check "last segment archived" yes "$(yes_no within 90 archived "$last")"
lose_shop
check "akuda restore --latest" 0 "$(restore latest --latest)"; show "$TMP/latest.err"
whole latest
finish
