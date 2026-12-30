#!/usr/bin/env bash
# A database's port, from another computer: port.sh SERVER
# SERVER is a Google Cloud server in the same network, with ssh set up. It is let in
# with --from, and then not. The firewall's rules are only read.
. "$(dirname "$0")/lib.sh"
SERVER=$1; ME=${ONLY_ME%/32}
SSH=(ssh -o BatchMode=yes "$SERVER")
# Where gcloud is missing or has no account, the rules are compared by whoever runs this test.
rules() { if ! gcloud config get account 2>/dev/null | grep -q .; then echo '[]'; return; fi; gcloud compute firewall-rules list --format=json | jq -cS 'map({name, direction, disabled, sourceRanges, allowed, denied}) | sort'; }
rules >"$TMP/rules"; echo "      firewall rules: $(jq -r 'map("\(.name) from \(.sourceRanges | join(","))") | join("; ")' "$TMP/rules")"
OTHER=$(ssh -T -G "$SERVER" | sed -n 's/^hostname //p')
echo "      this server: $ME. The other one, $SERVER: $OTHER, and it says it is $("${SSH[@]}" 'hostname; hostname -I | cut -d" " -f1' | xargs)"
[[ "$OTHER" != "$ME" ]] || exit 1
FROM=$OTHER/32; shop_up
echo "      its port: $(port_of "$DB" | jq -c 'del(.labels)')"
ADDRESS=$(jq -r '.port.address' "$TMP/create.out"); PORT=$(jq -r '.port.port' "$TMP/create.out")
echo "      akuda says: $ADDRESS port $PORT"
check "the address is this server's private one" "$ME" "$ADDRESS"
there=$("${SSH[@]}" mktemp -d)
"${SSH[@]}" "cat >$there/writer && chmod 700 $there/writer" <bin/writer
# rows_from_there PORT PASSWORD: rows that a client on the other server gets confirmed
# in 5 s. The password goes through stdin.
rows_from_there() { echo "postgres://app:$2@$ADDRESS:$1/app?sslmode=require" | "${SSH[@]}" "read -r DATABASE_URL; export DATABASE_URL; rm -f $there/log; touch $there/log; timeout 20 $there/writer write --log $there/log --for 5s >$there/out 2>&1; wc -l <$there/log"; }
# knock PORT: what a plain TCP connection from there gets, within 6 s.
knock() { "${SSH[@]}" "s=\$(date +%s%N); if timeout 6 bash -c 'exec 3<>/dev/tcp/$ADDRESS/$1' 2>$there/err; then r=connected; elif [ \$? = 124 ]; then r='no answer'; else r=\$(grep -o 'Connection refused\|No route.*' $there/err || echo failed); fi; echo \$r"; }
allow() { vx port allow "$ID" --from "$1" >/dev/null; echo "\$ vx port allow PORT --from $1"; sleep 2; }

echo "--- $SERVER is on the list"
check "a TCP connection from $SERVER" connected "$(knock "$PORT")"
n=$(rows_from_there "$PORT" "$PASSWORD"); echo "      rows confirmed to the client on $SERVER in 5 s: $n"
check "it is more than 0, and the database has as many" "yes $n" "$([[ $n -gt 0 ]] && echo yes || echo no) $(sql "select count(*) from akuda_writer")"
check "rows with a wrong password" 0 "$(rows_from_there "$PORT" wrong)"; "${SSH[@]}" "grep -om1 'password authentication failed[^(]*' $there/out" | show

echo "--- $SERVER is not on the list of another port: a fork, with --from $ONLY_ME"
bin/akuda fork "$NAME" --name "$RUN-fork" --from $ONLY_ME --cert "$TMP/fork.crt" --json >"$TMP/fork.out" 2>"$TMP/fork.err" || { show "$TMP/fork.err"; exit 1; }
OWNERS+=("$(jq -r .machine "$TMP/fork.out")"); FP=$(jq -r .port.port "$TMP/fork.out"); FW=$(jq -r .password "$TMP/fork.out")
check "a TCP connection from $SERVER" "no answer" "$(knock "$FP")"
check "rows confirmed to a client there, with the right password" 0 "$(rows_from_there "$FP" "$FW")"; "${SSH[@]}" "head -1 $there/out" | cut -c1-200 | sed "s/$FW/[removed]/g" | show
check "the first port still lets it in at that moment" connected "$(knock "$PORT")"
echo "--- the same port of the fork, once $SERVER is on its list"
ID=$(port_of "$(jq -r .fork "$TMP/fork.out")" | jq -r .id); allow "$OTHER/32"
check "a TCP connection from $SERVER" connected "$(knock "$FP")"
echo "--- and the database's port, once $SERVER is taken off its list"
ID=$(port_of "$DB" | jq -r .id); allow "$ONLY_ME"
for i in 1 2 3; do check "a TCP connection from $SERVER, try $i" "no answer" "$(knock "$PORT")"; done
allow "$OTHER/32"
check "back on the list" connected "$(knock "$PORT")"

"${SSH[@]}" "rm -rf $there"
rules >"$TMP/rules2"
check "the firewall's rules are the same as before" yes "$(yes_no cmp "$TMP/rules" "$TMP/rules2")"
finish
