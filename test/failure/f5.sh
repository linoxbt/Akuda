#!/usr/bin/env bash
# F5: corrupt one WAL object, in several ways. The restore must abort, and no
# port may be routed.
. "$(dirname "$0")/lib.sh"

shop_up
for i in 1 2 3; do segment 2 >/dev/null; done
BAD=$(segment 2)
NEXT=$(segment 2)
last=$(segment 2)
check "last segment archived" yes "$(yes_no within 60 archived "$last")"
get() { operator GET "/akuda/v1/lineages/$LIN/walg/wal_005/$1.zst"; }
get "$BAD" >"$TMP/good"; get "$NEXT" >"$TMP/swapped"
SIZE=$(stat -c %s "$TMP/good")
cp "$TMP/good" "$TMP/flipped"
byte=$(dd if="$TMP/good" bs=1 skip=$((SIZE / 2)) count=1 2>/dev/null | od -An -tu1)
printf "\\x$(printf %02x $((byte ^ 1)))" | dd of="$TMP/flipped" bs=1 seek=$((SIZE / 2)) conv=notrunc 2>/dev/null
head -c $((SIZE / 2)) "$TMP/good" >"$TMP/cut"
: >"$TMP/empty"

# Each way gets a copy of the archive, a database record and a public port that
# leads nowhere yet, so that all can run at the same time. The real owner is not
# needed any more.
remove_machines "$M"
ways="intact flipped cut empty swapped"
keys "akuda/v1/lineages/$LIN/walg/" >"$TMP/keys"
export -f operator
declare -A db lin job
for way in $ways; do
  db[$way]=db_01$(rand); lin[$way]=lin_01$(rand); DBS+=("${db[$way]}"); LINS+=("${lin[$way]}")
  sed "s/.*/& &/; s/ \(.*\)$LIN/ \1${lin[$way]}/" "$TMP/keys" |
    xargs -P 8 -L 1 bash -c 'operator PUT "/$1" -H "x-amz-copy-source: /$R2_BUCKET/$0" >/dev/null'
  [[ $way == intact ]] || operator PUT "/akuda/v1/lineages/${lin[$way]}/walg/wal_005/$BAD.zst" --data-binary @"$TMP/$way"
  operator GET "/akuda/v1/databases/$DB.json" | sed "s/$DB/${db[$way]}/g; s/$LIN/${lin[$way]}/g; s/$NAME/$NAME-$way/" >"$TMP/$way.record"
  operator PUT "/akuda/v1/databases/${db[$way]}.json" --data-binary @"$TMP/$way.record"
  jq --arg id "${db[$way]}" --arg name "$NAME-$way" '.id = $id | .name = $name' "$KIT" >"$TMP/$way.json"
  vx port allocate ports tcp --name "$RUN-$way" --label "akuda-db=${db[$way]}" --from $ONLY_ME --json >/dev/null
done
check "copies of the archive" "5 with $(wc -l <"$TMP/keys") objects" "$(for way in $ways; do keys "akuda/v1/lineages/${lin[$way]}/walg/" | wc -l; done | sort | uniq -c | sed 's/^ *\([0-9]*\) /\1 with /') objects"
for way in $ways; do
  OF=$NAME-$way KIT=$TMP/$way.json restore $way --latest >"$TMP/$way.code" & job[$way]=$!
done
wait "${job[@]}"

echo "--- $BAD, $SIZE bytes, is"
for way in $ways; do
  id=$(machine $way)
  if [[ $way == intact ]]; then
    check "intact: restore" 0 "$(cat "$TMP/$way.code")"; show "$TMP/$way.err"
    check "intact: the port leads to the new machine" "$id" "$(port_to "${db[$way]}")"
    continue
  fi
  want=1
  # Every byte is genuine, only of another segment. Postgres takes that for the
  # end of the WAL and starts, so Akuda has to notice.
  [[ $way != swapped ]] || want=10
  check "$way: restore" $want "$(cat "$TMP/$way.code")"; cut -c1-260 "$TMP/$way.err" | show
  check "$way: the record names" "${lin[$way]}" "$(current "${db[$way]}")"
  check "$way: the port leads" nowhere "$(port_to "${db[$way]}")"
  check "$way: ports that lead to its machine" 0 "$(vx port list --json | grep -c "$id" || true)"
  if [[ $way != swapped ]]; then
    check "$way: promoted" no "$(promoted $way)"
    check "$way: Postgres runs" no "$(yes_no running "$id")"
  fi
done
finish
