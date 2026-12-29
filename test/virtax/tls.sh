#!/usr/bin/env bash
# TLS from another computer, on virtax with the real bucket: tls.sh SERVER
# SERVER is a Google Cloud server in the same network, with ssh, psql and tcpdump. It
# uses the connection line that akuda prints, word for word, and records its own
# network packets. Needs what test/failure/lib.sh needs.
. "$(dirname "$0")/../failure/lib.sh"
SERVER=$1 AKUDA=$PWD/bin/akuda
there() { ssh -o BatchMode=yes "$SERVER" "cd $DIR && $1"; }
DIR=/; DIR=$(there 'mktemp -d')
OTHER=$(there "ip route get ${ONLY_ME%/32} | grep -oP 'src \K\S+'")
echo "      the client: $SERVER, $OTHER, $(there 'psql --version')"
[[ "$OTHER" != "${ONLY_ME%/32}" ]] || exit 1
ONLY_ME=$OTHER/32 # who create and restore let in

# connection FILE: sets LINE, ADDRESS, PORT and SECRET from akuda's JSON.
connection() { LINE=$(jq -r .url "$1") ADDRESS=$(jq -r .port.address "$1") PORT=$(jq -r .port.port "$1"); [[ "$LINE" =~ ^postgres://[^:]+:([^@]+)@ ]] && SECRET=${BASH_REMATCH[1]}; }
hide() { sed "s/$SECRET/[removed]/g"; }
# psql_there CONNECTION STATEMENT: psql on SERVER. The connection goes through stdin.
psql_there() { local c=0; printf '%s\n' "$1" | there "read -r l; PGCONNECT_TIMEOUT=8 psql \"\$l\" -v ON_ERROR_STOP=1 -XAtqc \"$2\" 2>&1" >"$TMP/said" || c=$?; return $c; }
connects() { local c=0; psql_there "$2" "${3:-select 1}" || c=$?; check "$1" 0 $c; hide <"$TMP/said" | cut -c1-200 | show; }
# refused WHAT WHY CONNECTION
refused() {
  if psql_there "$3" "select 1"; then check "$1" refused "it connects"
  elif grep -qE "$2" "$TMP/said"; then check "$1" refused refused; grep -m1 -E "$2" "$TMP/said" | hide | cut -c1-230 | show
  else check "$1" "refused: $2" "$(hide <"$TMP/said" | head -1)"; fi
}
TLS="select 'TLS is ' || coalesce(version, 'off') || ' with ' || coalesce(cipher, 'no cipher') from pg_stat_ssl where pid = pg_backend_pid()"
encrypted() { connects "$1" "$2" "$TLS"; check "it is encrypted" yes "$(grep -q 'TLS is TLSv1.[23]' "$TMP/said" && echo yes || echo no)"; }
send() { [[ -e "$1" ]] && ssh -o BatchMode=yes "$SERVER" "cat >$DIR/$(basename "$1")" <"$1" || echo "      there is no $(basename "$1")"; }

shop_up; connection "$TMP/create.out"; SHOP=$LINE SHOP_SECRET=$SECRET
echo "      the connection line: $(hide <<<"$LINE")"
send "$TMP/$NAME.crt"

echo "--- the line that akuda create printed"
encrypted "psql \"LINE\" on $SERVER" "$LINE"

echo "--- what must be refused, each with the right password"
PLAIN="${LINE%%\?*}?sslmode"
refused "a client without TLS" "no pg_hba.conf entry|rejects connection" "$PLAIN=disable"
there "openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -keyout /dev/null -out other.crt -days 1 -subj '/CN=Akuda $DB' 2>/dev/null"
refused "the root certificate of somebody else, with the same name in it" "certificate verify failed" "$PLAIN=verify-full&sslrootcert=other.crt"
refused "the right root certificate, but a name that is not in the server's certificate" "does not match host name" \
  "host=db.example hostaddr=$ADDRESS port=$PORT user=app password=$SECRET dbname=app sslmode=verify-full sslrootcert=$NAME.crt"

echo "--- what somebody sees who records the packets on the way"
MARK=akudaplaintext$(rand)
psql_there "$LINE" "create table seen (t text)" || true
# In a session that stays open: sudo ends what it leaves in the background.
there "sudo -n timeout 60 tcpdump -i any -U -s 0 -w packets.pcap host $ADDRESS and port $PORT 2>tcpdump.log" & capture=$!
within 10 there "grep -q 'listening on' tcpdump.log"
# On the build before, the line alone does not ask for TLS.
connects "rows written and read during the capture" "$LINE" "insert into seen select '$MARK' from generate_series(1, 1000); select count(*) from seen where t = '$MARK'; select t from seen limit 1"
sleep 2; there "sudo -n pkill -INT -x -f 'tcpdump .* port $PORT'"; wait $capture || true
there "sudo -n chmod 644 packets.pcap"
found() { there "grep -aoiE '$1' packets.pcap | wc -l"; }
echo "      $(there "tcpdump -r packets.pcap 2>/dev/null | wc -l") packets, $(there "stat -c %s packets.pcap") bytes"
check "it recorded this connection: packets to and from port $PORT, more than 10" yes "$([[ $(there "tcpdump -r packets.pcap 2>/dev/null | grep -c '$PORT'") -gt 10 ]] && echo yes || echo no)"
check "the text of the rows in the packets" 0 "$(found "$MARK")"
check "words of the statements" 0 "$(found 'generate_series|insert into|count\(')"
check "the login: its method or its user and database" 0 "$(there "grep -aoP 'SCRAM-SHA-256|user\x00app|database\x00app' packets.pcap | wc -l")"

echo "--- a fork has a key, a certificate and an authority of its own"
(cd "$TMP" && "$AKUDA" fork "$NAME" --name "$RUN-fork" --from "$ONLY_ME" --json) >"$TMP/fork.out" 2>"$TMP/fork.err" || { show "$TMP/fork.err"; check "akuda fork" 0 1; finish; }
OWNERS+=("$(jq -r .machine "$TMP/fork.out")"); FM=$(jq -r .machine "$TMP/fork.out")
connection "$TMP/fork.out"; send "$TMP/$RUN-fork.crt"
encrypted "the fork's own line" "$LINE"
refused "the fork, by a client that has the database's root certificate" "certificate verify failed" "${LINE%%\?*}?sslmode=verify-full&sslrootcert=$NAME.crt"
SECRET=$SHOP_SECRET; refused "the database, by a client that has the fork's root certificate" "certificate verify failed" "${SHOP%%\?*}?sslmode=verify-full&sslrootcert=$RUN-fork.crt"
key() { in_machine "$1" -- sh -c 'openssl pkey -in /var/lib/postgresql/data/tls/server.pem -pubout 2>/dev/null || sed -n "/PRIVATE/,/END PRIVATE/p" /var/lib/postgresql/data/tls/server.pem' 2>/dev/null | sha256sum | cut -c1-16 || true; }
a=$(key "$M") b=$(key "$FM"); echo "      hash of the key of the database: $a, of the fork: $b"
check "the keys differ" yes "$([[ -n "$a" && "$a" != "$b" ]] && echo yes || echo no)"
check "the authority's key in either machine" 0 "$(for m in "$M" "$FM"; do in_machine "$m" -- sh -c "grep -rl '$(jq -r '.ca_key // "nokey"' "$KIT")' /var/lib/postgresql/data /etc /run /proc/1/environ 2>/dev/null"; done | wc -l)"

[[ $failed == 0 ]] || finish # an older akuda has no more to show

echo "--- the first line still works after a restart of the machine"
vx machine stop "$M" --wait >/dev/null 2>&1; vx machine start "$M" --wait >/dev/null 2>&1
answers() { psql_there "$SHOP" "select 1"; }
within 60 answers || true
encrypted "the same line" "$SHOP"
S=$(segment 1); check "a segment is archived" yes "$(yes_no within 60 archived "$S")"
check "certificates or keys in the backups' file names" 0 "$(keys "akuda/v1/lineages/$LIN/" | grep -c 'tls\|\.pem' || true)"

echo "--- and after a restore, with the root certificate that the client has"
lose_shop
check "akuda restore --latest" 0 "$(restore latest --latest)"; show "$TMP/latest.err" "$TMP/latest.out" | hide
encrypted "the same line" "$SHOP"
check "its rows are there" 1000 "$(psql_there "$SHOP" "select count(*) from seen" && cat "$TMP/said")"
refused "a client without TLS" "no pg_hba.conf entry|rejects connection" "$PLAIN=disable"
there "sudo -n rm -rf $DIR" || true
finish
