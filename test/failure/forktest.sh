# The body of F2 and F3. GUEST is on or off.
. "$(dirname "$0")/lib.sh"
. test/failure/timeline.sh

ready() { on "$1" "select count(*) from pg_ls_archive_statusdir() where name like '%.ready'"; }
# fill MACHINE SEGMENTS: writes that many WAL segments, with 1 MB in each.
fill() { on "$1" "call fill($2)" >/dev/null; }
wal() { on "$1" "checkpoint" >/dev/null; on "$1" "select count(*) from pg_ls_waldir() where name ~ '^[0-9A-F]{24}\$'"; }
# objects: key and ETag of everything in the parent's archive.
objects() {
  operator GET "?list-type=2&prefix=akuda%2Fv1%2Flineages%2F$LIN%2F" | sed 's/<Contents>/\n/g' | awk '
    match($0, /<Key>[^<]*/) {k = substr($0, RSTART + 5, RLENGTH - 5); e = match($0, /<ETag>[^<]*/) ? substr($0, RSTART + 6, RLENGTH - 6) : "none"; print k, e}' | sort
}
asks_guest() { echo '{}' | vx machine call "$1" akuda-guest /akuda.v1.Guest/Status; }
no_guest() { local said; said=$(asks_guest "$1" 2>&1) || true; [[ "$said" == *"no such guest service"* ]]; }
# held FROM TO: the longest time between two confirmed rows in between, in seconds.
held() { awk -v b="$1" -v e="$2" '{split($2, t, /[:TZ]/); s = t[2] * 3600 + t[3] * 60 + t[4]; if (p && $2 > b && $2 < e && s - p > m) m = s - p; p = s} END {printf "%.2f", m}' "$LOG"; }

shop_up
sql "create procedure fill(n int) language plpgsql as \$\$ begin for i in 1..n loop
  insert into bulk select gen_random_bytes(1024) from generate_series(1, 1000); commit; perform pg_switch_wal(); commit; end loop; end \$\$" >/dev/null
if [[ $GUEST == off ]]; then
  echo "--- the guest service is taken off the database, so the fork has none"
  echo "\$ vx machine services $M"; vx machine services "$M" | show
  check "the guest service is gone" yes "$(yes_no within 20 no_guest "$M")"
fi
start_writer 5ms
reach 300

echo "--- the fork, while a client commits rows and WAL segments wait for the archive"
loaded=$(utc); fill "$M" 40 & filler=$!
sleep 4
objects >"$TMP/before"
check "objects are listed, with their ETags" yes "$([[ -s "$TMP/before" ]] && ! grep -q ' none$' "$TMP/before" && echo yes || echo no)"
echo "      objects in the parent's archive: $(wc -l <"$TMP/before"), segments waiting: $(ready "$M")"
echo "\$ akuda fork $NAME --name $RUN-fork --from $ONLY_ME --json"
timeline_start; sleep 1
began=$(utc); code=0
PATH=$TMP/traced:$PATH bin/akuda fork "$NAME" --name "$RUN-fork" --from $ONLY_ME --cert "$TMP/fork.crt" --json >"$TMP/fork.out" 2>"$TMP/fork.err" || code=$?
ended=$(utc)
check "akuda fork" 0 $code; show "$TMP/fork.err"
[[ $code == 0 ]] || exit 1
jq -c 'del(.password, .url)' "$TMP/fork.out" | show
F=$(jq -r .machine "$TMP/fork.out"); NEWPASSWORD=$(jq -r .password "$TMP/fork.out")
if [[ $GUEST == on ]]; then
  check "the guest service switched archiving off" true "$(jq .archiving_off "$TMP/fork.out")"
  asks_guest "$F" | jq -r '.hooks[] | "\(.moment): \(.result), \(.ms) ms"' | show
  check "the fork's archive_command" /bin/true "$(on "$F" "show archive_command")"
  caught_up() { [[ $(ready "$F") == 0 ]]; }
  check "no segment waits in the fork, within 15 s" yes "$(yes_no within 15 caught_up)"
else
  check "archiving was switched off" false "$(jq .archiving_off "$TMP/fork.out")"
  check "the fork has no guest service" yes "$(yes_no no_guest "$F")"
  check "the fork's archive_command is still the parent's" "$(sql "show archive_command")" "$(on "$F" "show archive_command")"
fi
echo "      longest wait of the parent's client for a commit: $(held "$loaded" "$began") s in the 4 s before, $(held "$began" "$ended") s during the fork"
timeline_print "$began" "$ended"

echo "--- the fork is a database of its own"
n=$(on "$F" "select count(*) from akuda_writer")
check "it has the rows from before the fork, 300 or more" yes "$([[ $n -ge 300 ]] && echo yes || echo "no, $n")"
check "rows written to it with the parent's password" 0 "$(login "$F" "$PASSWORD")"
check "refused because of the password" yes "$(yes_no grep -q 'password authentication failed' "$TMP/login")"
on "$F" "drop table akuda_writer" >/dev/null
check "its table is dropped, and the parent's is still there" "f t" "$(on "$F" "select to_regclass('akuda_writer') is not null") $(sql "select to_regclass('akuda_writer') is not null")"
check "rows can be written to it with its own password" yes "$([[ $(login "$F" "$NEWPASSWORD") -gt 0 ]] && echo yes || echo no)"
check "its port leads to it, and lets in" "$F $ONLY_ME" "$(port_of "$(jq -r .fork "$TMP/fork.out")" | jq -r '"\(.to.machine) \(.from | join(" "))"')"

echo "--- the fork tries to write to the parent's archive"
if [[ $GUEST == off ]]; then
  refused() { [[ $(gateway_log "\"$F\"" | grep -c '"decision":"refuse"') -gt 0 ]]; }
  # An upload that was under way in the parent hangs in the fork, for up to 10 minutes in each of its two tries,
  # because its connection stayed with the parent. The guest service would end it.
  if ! within 20 refused && in_machine "$F" -- pgrep -f 'akuda-wal push' >/dev/null; then
    echo "      the fork woke with an upload under way, which hangs. It is ended, so that the archiver tries again"
    in_machine "$F" -- pkill -f 'wal-g wal-push|akuda-wal push' || true
  fi
  check "its own archiver is refused by the gateway" yes "$(yes_no within 60 refused)"
  # A push tries twice, so Postgres hears of it only after the second refusal.
  counted() { [[ $(on "$F" "select failed_count > 0 from pg_stat_archiver") == t ]]; }
  check "Postgres in the fork counts failures" yes "$(yes_no within 20 counted)"
fi
# With the parent's identity, as it had it when it woke, and its archive command.
fill "$F" 1; S=$(on "$F" "select max(name) from pg_ls_waldir() where name ~ '^[0-9A-F]{24}\$' and name < pg_walfile_name(pg_current_wal_lsn())")
vx machine exec "$M" -- cat /run/akuda/identity.json | vx machine exec "$F" --input -- bash -c 'cat >/run/akuda/identity.json'
echo "\$ akuda-wal push pg_wal/$S, in the fork, with the parent's identity file"
code=0; vx machine exec "$F" -- bash -c "export \$(tr '\\0' '\\n' </proc/1/environ | grep ^WALG_LIBSODIUM_KEY=); cd \$PGDATA && gosu postgres akuda-wal push pg_wal/$S" >"$TMP/push" 2>&1 || code=$?
check "exit code" 1 $code; tail -2 "$TMP/push" | cut -c1-220 | show
check "a direct PUT of a new object" "HTTP/1.1 403 Forbidden" "$(put_from "$F" "akuda/v1/lineages/$LIN/walg/wal_005/0000000100000000000000EE.zst")"
check "a direct PUT over an existing object" "HTTP/1.1 403 Forbidden" "$(put_from "$F" "$(grep wal_005 "$TMP/before" | head -1 | cut -d' ' -f1)")"
echo "      what the gateway logged for the fork:"
gateway_log "\"$F\"" | jq -r '[.action, .role, .decision, .status, .reason] | map(tostring) | join(", ")' | sort | uniq -c | show
check "writes from the fork that the gateway let through" 0 "$(let_through "$F")"
check "its refusals all have status 403" 403 "$(gateway_log "\"$F\"" | jq 'select(.decision == "refuse") | .status' | sort -u | xargs)"

echo "--- the fork's WAL folder"
fill "$F" 12; r1=$(ready "$F") w1=$(wal "$F"); fill "$F" 12; r2=$(ready "$F") w2=$(wal "$F")
echo "      after 12 more segments: $w1 files, $r1 waiting. After another 12: $w2 files, $r2 waiting"
if [[ $GUEST == on ]]; then
  check "segments that wait for the archive" 0 $r2
  check "the folder has stopped growing" yes "$([[ $w2 -le $((w1 + 1)) ]] && echo yes || echo no)"
else
  check "WAL piles up in the fork, because the gateway refuses it" yes "$([[ $r2 -ge $((r1 + 10)) ]] && echo yes || echo no)"
fi

echo "--- the fork is stopped and started again"
vx machine stop "$F" --wait >/dev/null 2>&1; vx machine start "$F" --wait >/dev/null 2>&1
answers() { [[ "$(on "$F" "show archive_command")" == /bin/true ]]; }
check "Postgres is back, and archiving is off" yes "$(yes_no within 60 answers)"
none_wait() { [[ $(ready "$F") == 0 ]]; }
check "no segment waits any more" yes "$(yes_no within 90 none_wait)"
check "it holds the encryption key or the first password" 0 "$(vx machine exec "$F" -- bash -c 'cat /proc/1/environ | tr "\0" "\n"' | grep -c '^WALG_LIBSODIUM_KEY=\|^AKUDA_CLIENT_PASSWORD=' || true)"

echo "--- the parent's archive"
wait $filler
stop_writer
last=$(segment 1)
check "the parent's last segment is archived" yes "$(yes_no within 120 archived "$last")"
objects >"$TMP/after"
check "objects from before the fork that are gone or differ" 0 "$(comm -23 "$TMP/before" "$TMP/after" | wc -l)"
echo "      objects now: $(wc -l <"$TMP/after")"
check "machines that wrote to it, by the gateway's log" "$M" "$(gateway_log "$LIN" | jq -r 'select(.decision == "allow" and (.action | test("put|multipart|part"))) | .machine' | sort -u | xargs)"
check "state of the parent" PROTECTED "$(status | jq -r .state)"
check "writes from the fork that the gateway let through, in all" 0 "$(let_through "$F")"
lose_shop
check "akuda restore --latest, of the parent" 0 "$(restore latest --latest)"; show "$TMP/latest.err"
whole latest
check "the fork still runs" yes "$(yes_no running "$F")"
finish
