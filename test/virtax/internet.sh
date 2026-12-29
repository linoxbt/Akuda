#!/usr/bin/env bash
# A client on akuda-3 reaches a database on this server by this server's PUBLIC
# address, over TLS, through one temporary firewall rule for one port and one address.
#   internet.sh           on akuda-1, with gcloud and ssh to akuda-3 as "akuda-3"
#   internet.sh by-hand   for a gcloud account that may only read the rules: prints
#                         what to run elsewhere, and waits for it for up to 24 hours
. "$(dirname "$0")/../failure/lib.sh"
ZONE=europe-west1-b RULE=$RUN MODE=${1:-}
gc() { gcloud compute "$@"; }
public() { gc instances describe "$1" --zone $ZONE --format='value(networkInterfaces[0].accessConfigs[0].natIP)'; }
HERE=$(public akuda-1) THERE=$(public akuda-3); [[ -n "$HERE" && -n "$THERE" ]]
rules() { gc firewall-rules list --sort-by=name --format='value(name,direction,sourceRanges.list(),destinationRanges.list(),allowed[].map().firewall_rule().list(),disabled)'; }
rule_gone() { [[ -z "$(gc firewall-rules list --filter="name=$RULE" --format='value(name)')" ]]; }
trap 'CODE=$?; [[ "$MODE" == by-hand ]] || rule_gone || gc firewall-rules delete "$RULE" --quiet || true; rule_gone || echo "THE RULE $RULE IS STILL THERE"; ssh -o BatchMode=yes akuda-3 "rm -rf $DIR" || true; cleanup' EXIT
DIR=$(ssh -o BatchMode=yes akuda-3 'mktemp -d')
there() { ssh -o BatchMode=yes akuda-3 "cd $DIR && $1"; }
rules >"$TMP/rules.before"
echo "      server akuda-1, public address $HERE. Client akuda-3, public address $THERE, $(there 'psql --version')"

echo "\$ AKUDA_PUBLIC_ADDRESS=$HERE akuda create $NAME --from $THERE/32"
AKUDA_PUBLIC_ADDRESS=$HERE bin/akuda create "$NAME" --disk 5G --from "$THERE/32" --kit "$KIT" --kit-saved --json >"$TMP/create.out" 2>"$TMP/create.err" || { show "$TMP/create.err"; exit 1; }
shop_is "$TMP/create.out"
LINE=$(jq -r .url "$TMP/create.out") PORT=$(jq -r .port.port "$TMP/create.out")
hide() { sed "s/$PASSWORD/[removed]/g"; }
echo "      the line that akuda printed: $(hide <<<"$LINE")"
there 'cat >shop.crt' <"$(jq -r .root_certificate "$TMP/create.out")"
LINE=$(sed -E "s|sslrootcert=[^&]*|sslrootcert=shop.crt|" <<<"$LINE")
psql_there() { local c=0; printf '%s\n' "$1" | there "read -r l; PGCONNECT_TIMEOUT=6 psql \"\$l\" -v ON_ERROR_STOP=1 -XAtqc \"$2\" 2>&1" | hide >"$TMP/said" || c=$?; return $c; }
silent() { psql_there "$LINE" "select 1" && return 1; grep -q 'timeout expired' "$TMP/said"; }

echo "--- before the rule"
check "psql from akuda-3 gets no answer" yes "$(yes_no silent)"; show "$TMP/said"
echo "--- one rule: TCP, only from $THERE/32, only to 10.132.0.2/32, only port $PORT"
CREATE="gcloud compute firewall-rules create $RULE --network=default --direction=INGRESS --action=ALLOW --rules=tcp:$PORT --source-ranges=$THERE/32 --destination-ranges=10.132.0.2/32"
DELETE="gcloud compute firewall-rules delete $RULE --quiet"
echo "\$ $CREATE"
if [[ "$MODE" == by-hand ]]; then
  echo "      run by the owner of the project, who then waits 2 minutes and runs: $DELETE"
  printf '%s\nsleep 120\n%s\n' "$CREATE" "$DELETE" >~/internet-commands.txt
  within 86400 eval 'sleep 3; ! rule_gone' || { echo "nobody made the rule"; exit 1; }
else $CREATE >"$TMP/rule" 2>&1 || { show "$TMP/rule"; exit 1; }; fi
opened=$(date +%s); rules | diff "$TMP/rules.before" - | grep '^[<>]' | show || true
works() { psql_there "$LINE" "select 1"; }
check "psql from akuda-3 connects, within 60 s" yes "$(yes_no within 60 works)"
check "a write and a read" 0 "$(psql_there "$LINE" "create table net (n int); insert into net values (42); select 'read back: ' || n from net" && echo 0 || echo $?)"; show "$TMP/said"
check "TLS, as the server sees it" 0 "$(psql_there "$LINE" "select version || ' ' || cipher from pg_stat_ssl where pid = pg_backend_pid()" && echo 0 || echo $?)"; show "$TMP/said"
check "the client that the database sees" 0 "$(psql_there "$LINE" "select inet_client_addr()" && echo 0 || echo $?)"; show "$TMP/said"
check "without TLS it is refused" yes "$(yes_no eval '! psql_there "${LINE/sslmode=verify-full/sslmode=disable}" "select 1"')"; show "$TMP/said"
check "the rule is exactly that one" "INGRESS $THERE/32 10.132.0.2/32 tcp:$PORT" "$(gc firewall-rules list --filter="name=$RULE" --format='value[separator=" "](direction,sourceRanges.list(),destinationRanges.list(),allowed[].map().firewall_rule().list())')"
echo "--- akuda's own list still counts, with the rule open: the port lets in another address only"
ID=$(port_of "$DB" | jq -r .id)
vx port allow "$ID" --from 192.0.2.1/32 >/dev/null 2>&1 || echo "      not done: virtax refused"
[[ "$(port_of "$DB" | jq -r '.from[0]')" != 192.0.2.1/32 ]] || { check "psql from akuda-3 gets no answer" yes "$(yes_no silent)"; show "$TMP/said"; }

echo "\$ gcloud compute firewall-rules delete $RULE"
if [[ "$MODE" == by-hand ]]; then within 900 rule_gone || true
else gc firewall-rules delete "$RULE" --quiet 2>&1 | sed -E 's|projects/[^/]*/|projects/[removed]/|' | show; fi
echo "      the rule existed for $(($(date +%s) - opened)) s"
check "rules with that name" 0 "$(gc firewall-rules list --filter="name=$RULE" --format='value(name)' | wc -l)"
rules >"$TMP/rules.after"; check "the rules are the same as before the test" yes "$(yes_no cmp "$TMP/rules.before" "$TMP/rules.after")"
echo "      all rules now:"; show "$TMP/rules.after"
check "psql from akuda-3 gets no answer again" yes "$(yes_no within 30 silent)"; show "$TMP/said"
finish
