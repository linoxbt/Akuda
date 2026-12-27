#!/usr/bin/env bash
# F5: corrupt one WAL object, in several ways. The restore must abort, and no
# port may be routed. A rehearsal, not a final result: see lib.sh.
. "$(dirname "$0")/lib.sh"

shop_up
for i in 1 2 3; do segment 2 >/dev/null; done
BAD=$(segment 2)
NEXT=$(segment 2)
within 60 archived "$(segment 2)"
get() { operator GET /akuda/v1/lineages/$LIN_A/walg/wal_005/$1.zst; }
get $BAD >"$TMP/good"; get $NEXT >"$TMP/swapped"
SIZE=$(stat -c %s "$TMP/good")
cp "$TMP/good" "$TMP/flipped"
byte=$(dd if="$TMP/good" bs=1 skip=$((SIZE / 2)) count=1 2>/dev/null | od -An -tu1)
printf "\\x$(printf %02x $((byte ^ 1)))" | dd of="$TMP/flipped" bs=1 seek=$((SIZE / 2)) conv=notrunc 2>/dev/null
head -c $((SIZE / 2)) "$TMP/good" >"$TMP/cut"
: >"$TMP/empty"

# Each way gets a copy of the archive and a database record of its own, so that
# all can run at the same time.
ways="intact flipped cut empty swapped"
declare -A job
for way in $ways; do
  lin=$(lineage)
  put_machine copy-$way $lin
  put_lineage $lin copy-$way
  for key in $(keys akuda/v1/lineages/$LIN_A/walg/); do
    operator PUT "/${key/$LIN_A/$lin}" -H "x-amz-copy-source: /$BUCKET/$key" >/dev/null
  done
  [[ $way == intact ]] || operator PUT /akuda/v1/lineages/$lin/walg/wal_005/$BAD.zst --data-binary @"$TMP/$way"
  put_database $lin "2026-01-01T00:00:00Z" $DB$way
  echo "{\"id\":\"$DB$way\",\"name\":\"shop\",\"key\":\"$KEY\"}" >"$TMP/$way.json"
  echo $lin >"$TMP/$way.lineage"
  KIT=$TMP/$way.json restore $way --latest >"$TMP/$way.code" & job[$way]=$!
done
wait ${job[@]}

echo "--- $BAD, $SIZE bytes, is"
for way in $ways; do
  lin=$(cat "$TMP/$way.lineage")
  if [[ $way == intact ]]; then
    check "intact: restore" 0 "$(cat "$TMP/$way.code")"
    continue
  fi
  want=1
  # Every byte is genuine, only of another segment. Postgres takes that for the
  # end of the WAL and starts, so Akuda has to notice.
  [[ $way != swapped ]] || want=10
  check "$way: restore" $want "$(cat "$TMP/$way.code")"
  grep -v '^lin_\|^using\|^machine\|^The record\|^recovery has' "$TMP/$way.err" | tail -3 | cut -c1-230 | sed 's/^/      /' || true
  check "$way: database record unchanged" $lin "$(current $DB$way)"
  if [[ $way != swapped ]]; then
    check "$way: promoted" 0 "$(docker logs $P-$way 2>&1 | grep -c 'selected new timeline\|archive recovery complete' || true)"
    check "$way: Postgres runs" false "$(docker inspect -f '{{.State.Running}}' $P-$way)"
  fi
done
finish
