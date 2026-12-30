#!/usr/bin/env bash
# akuda-wal push on virtax, with the real bucket: a new segment, one that is already saved,
# another one with the same name, an answer that is lost, a fork, and no gateway. And how
# long each takes, next to the build before.
#
#   BEFORE=/path/to/the/older/akuda-wal test/virtax/push.sh [RUNS]
#
# It stops the gateway for all databases, so nothing else may run then.
. "$(dirname "$0")/../bench/lib.sh"
RUNS=${1:-10}; : "${BEFORE:?the akuda-wal of the build before}"
W=/var/lib/postgresql/data/bench
in_shop() { in_machine "$M" -- bash -c "$1"; }
shop_up
vx machine fs write "$M" /usr/local/bin/akuda-wal.before <"$BEFORE" >/dev/null; in_shop "chmod 755 /usr/local/bin/akuda-wal.before"
echo "      the build before: $(go version -m "$BEFORE" | sed -n 's/.*vcs.revision=//p' | cut -c1-12), now: $(go version -m bin/akuda-wal | sed -n 's/.*vcs.revision=//p' | cut -c1-12)"

echo "--- two real, full segments with different random rows. Postgres's own archiver is off meanwhile"
sql "alter system set archive_command = '/bin/false'" >/dev/null; sql "select pg_reload_conf()" >/dev/null
in_shop "install -d -o postgres -g postgres $W $W/archive_status"
for k in one two; do
  sql "select pg_switch_wal()" >/dev/null
  a=$(sql "select pg_walfile_name(pg_current_wal_insert_lsn())"); sql "insert into bulk select gen_random_bytes(1000) from generate_series(1, 20000)" >/dev/null
  in_shop "cp /var/lib/postgresql/data/pgdata/pg_wal/$a $W/$k; chown postgres: $W/$k"
done
check "they differ" yes "$(in_shop "cmp -s $W/one $W/two && echo no || echo yes")"

n=0; new() { n=$((n + 1)); SEG=$(printf '0000000100000002%08X' $n); }
# push FILE [PROGRAM [ENV]]: pushes it as $SEG. Sets CODE and MS.
push() {
  local file=$1 program=${2:-akuda-wal} env=${3:-X=1} out
  LINE=$(sudo stat -c %s $GATEWAY_LOG)
  out=$(in_machine "$M" --user postgres -- bash -c "cd $W; ln -sf $W/$file $SEG; TIMEFORMAT=%R; time env $env $program push $W/$SEG 2>/tmp/said; echo \$?" 2>&1 | xargs)
  read -r MS CODE <<<"$(awk '{ if ($1 ~ /\./) printf "%.0f %s", $1 * 1000, $2; else printf "%.0f %s", $2 * 1000, $1 }' <<<"$out")"
}
said() { in_shop "grep '^akuda-wal' /tmp/said" | cut -c1-230 | show; }
# asked: what the gateway logged about $SEG in the last push, in order.
asked() { sudo tail -c +$((LINE + 1)) $GATEWAY_LOG | grep "$SEG" | jq -r '"\(.action) \(.status)"' | uniq -c | awk '{printf "%s%s x %s %s", s, $1, $2, $3; s = ", "}'; }
# there: the object of $SEG: its time, ETag and size, and the hash of what it holds.
there() {
  local key; key=$(keys "akuda/v1/lineages/$LIN/walg/wal_005/$SEG"); [[ -n "$key" ]] || { echo none; return; }
  echo "$(operator GET "?list-type=2&prefix=${key//\//%2F}" | sed -n 's|.*<LastModified>\([^<]*\)<.*|\1|p') $(operator GET "?list-type=2&prefix=${key//\//%2F}" | grep -o '<ETag>[^<]*' | tr -dc 0-9a-f | tail -c 32) $(operator GET "/$key" | sha256sum | cut -c1-16)"
}

echo "--- a new segment"
new; push one; check "exit code" 0 $CODE
check "the gateway saw one upload and no question before it" "1 x put_object 200" "$(asked)"
first=$(there); echo "      the object: $first"

echo "--- the same segment again, as after an answer that was lost"
push one; check "exit code" 0 $CODE; said
echo "      the gateway saw: $(asked)"; check "the object is unchanged" "$first" "$(there)"

echo "--- another segment with the same name"
push two; check "exit code" 1 $CODE; said; in_shop "grep -v '^akuda-wal' /tmp/said | tail -1" | cut -c1-230 | show
echo "      the gateway saw: $(asked)"; check "the object is unchanged" "$first" "$(there)"
check "uploads over it that the bucket accepted" 0 "$(sudo tail -c +$((LINE + 1)) $GATEWAY_LOG | grep "$SEG" | jq 'select((.action | test("put|part")) and .status < 300) | .status' | wc -l)"

echo "--- the answer to an upload is lost"
# In the machine, between WAL-G and the gateway: passes requests on, and closes the
# connection in place of an answer: to the first PUT, or to everything from then on.
vx machine fs write "$M" /tmp/lossy.pl >/dev/null <<'P'
use strict; use IO::Socket::INET; my ($to, $mode) = @ARGV; my $lost = "/tmp/lost"; unlink $lost; $SIG{CHLD} = "IGNORE";
my $s = IO::Socket::INET->new(LocalAddr => "127.0.0.1:9100", Listen => 20, ReuseAddr => 1) or die $!;
while (my $c = $s->accept) {
  next if fork; my $head = "";
  while ($head !~ /\r\n\r\n/) { sysread($c, $head, 1, length $head) or exit }
  my ($n) = $head =~ /content-length: *(\d+)/i; my $body = ""; $n ||= 0;
  print $c "HTTP/1.1 100 Continue\r\n\r\n" if $head =~ s/expect: *100-continue\r\n//i; $c->flush;
  while (length $body < $n) { sysread($c, $body, $n - length $body, length $body) or exit }
  $head =~ s/\r\nconnection:[^\r]*//i; $head =~ s/\r\n\r\n/\r\nConnection: close\r\n\r\n/;
  my $g = IO::Socket::INET->new($to) or exit; print $g $head, $body; $g->flush; my $answer = "";
  1 while sysread($g, $answer, 65536, length $answer);
  my ($verb) = $head =~ /^(\S+)/; my ($code) = $answer =~ m{^HTTP/1.1 (\d+)};
  if (-e $lost ? $mode eq "all" : $verb eq "PUT") { open my $f, ">>", $lost; print $f "$verb $code\n"; close $f; exit }
  print $c $answer; exit;
}
P
lossy() { # MODE
  in_shop "pkill -f '[l]ossy.pl'; true"
  vx machine exec "$M" --user postgres -- perl /tmp/lossy.pl "${AKUDA_GATEWAY#http://}" "$1" >/dev/null 2>&1 & within 10 in_shop "exec 3<>/dev/tcp/127.0.0.1/9100"
}
in_shop "rm -f /tmp/lost"
new; lossy first; push one akuda-wal AKUDA_GATEWAY=http://127.0.0.1:9100
echo "      lost: $(in_shop "cat /tmp/lost" | xargs)"; echo "      the gateway saw: $(asked)"; said
check "one answer was lost, and it was a success" "PUT 200" "$(in_shop "cat /tmp/lost" | xargs)"
check "exit code" 0 $CODE
echo "    and so is every answer after it"
in_shop "rm -f /tmp/lost"; new; lossy all; push one akuda-wal AKUDA_GATEWAY=http://127.0.0.1:9100
echo "      lost: $(in_shop "sort /tmp/lost | uniq -c" | xargs), after $MS ms"
check "exit code, so that Postgres tries again" 1 $CODE
in_shop "pkill -f '[l]ossy.pl'; true"; first=$(there); check "but the object is there" yes "$([[ "$first" != none ]] && echo yes || echo no)"
push one; check "exit code of the next try, straight to the gateway" 0 $CODE
echo "      the gateway saw: $(asked)"; check "the object is unchanged" "$first" "$(there)"

echo "--- the gateway is away"
new; gateway_stop
for i in 1 2 3; do push one; check "exit code, so that Postgres tries again" 1 $CODE; away+=("$MS"); push one akuda-wal.before; awaybefore+=("$MS"); done
said; gateway_start
check "nothing was stored" none "$(there)"
push one; check "exit code when it is back" 0 $CODE
echo "    the same with Postgres's own archiver"
sql "alter system reset archive_command" >/dev/null; sql "select pg_reload_conf()" >/dev/null
drained "$M"; count() { sql "select failed_count from pg_stat_archiver"; }; had=$(count); tried() { [[ $(count) -gt $had ]]; }
gateway_stop; seg=$(segment 3)
check "it fails, and Postgres counts that" yes "$(yes_no within 90 tried)"
asked_enough() { [[ $(wc -l <"$TMP/outage") -ge 5 ]]; }; within 30 asked_enough # Postgres may fail at once
gateway_start; check "$seg is archived in the end" yes "$(yes_no within 120 archived "$seg")"

echo "--- a fork"
code=0; bin/akuda fork "$NAME" --name "$RUN-fork" --from $ONLY_ME --cert "$TMP/fork.crt" --json >"$TMP/fork.out" 2>"$TMP/fork.err" || code=$?
check "akuda fork" 0 $code; [[ $code == 0 ]] || { show "$TMP/fork.err"; exit 1; }
F=$(jq -r .machine "$TMP/fork.out"); new
fork_push() { # as Postgres in the fork would
  code=0; LINE=$(sudo stat -c %s $GATEWAY_LOG)
  vx machine exec "$F" -- bash -c "export \$(tr '\\0' '\\n' </proc/1/environ | grep ^WALG_LIBSODIUM_KEY=); cd $W; ln -sf $W/one $SEG; TIMEFORMAT='      took %R s'; time gosu postgres akuda-wal push $W/$SEG" >"$TMP/push" 2>&1 || code=$?
}
fork_push; check "exit code of a push" 1 $code; grep '^akuda-wal\|took' "$TMP/push" | show
vx machine exec "$M" -- cat /run/akuda/identity.json | vx machine exec "$F" --input -- bash -c 'cat >/run/akuda/identity.json'
fork_push; check "exit code of a push with its parent's identity file" 1 $code; grep '^akuda-wal\|took' "$TMP/push" | cut -c1-230 | show
check "every answer of the gateway was a refusal" 403 "$(sudo tail -c +$((LINE + 1)) $GATEWAY_LOG | grep "\"$F\"" | jq .status | sort -u | xargs)"
echo "      the gateway saw: $(asked)"
check "a new object in the parent's archive" none "$(there)"
check "writes from the fork that the gateway let through" 0 "$(let_through "$F")"

echo "--- how long it takes, $RUNS times each, in turns"
sql "alter system set archive_command = '/bin/false'" >/dev/null; sql "select pg_reload_conf()" >/dev/null
bad=0
for i in $(seq "$RUNS"); do
  for b in after before; do
    p=akuda-wal; [[ $b == after ]] || p=akuda-wal.before
    new; push one $p; echo "$b new $MS" >>"$TMP/times"; [[ $CODE == 0 ]] || bad=$((bad + 1))
    push one $p; echo "$b same $MS" >>"$TMP/times"; [[ $CODE == 0 ]] || bad=$((bad + 1))
    push two $p; echo "$b other $MS" >>"$TMP/times"; [[ $CODE == 1 ]] || bad=$((bad + 1))
  done
done
check "pushes with another exit code than above" 0 $bad
t() { awk -v b="$1" -v k="$2" '$1 == b && $2 == k {print $3}' "$TMP/times"; }
for k in "new:a new segment" "same:already saved, the same" "other:already saved, another one"; do
  for b in "before:the build before" "after:this build"; do summary "push, ${k#*:}, ${b#*:}" ms $(t "${b%%:*}" "${k%%:*}"); done
done
summary "push, no gateway, the build before" ms "${awaybefore[@]}"; summary "push, no gateway, this build" ms "${away[@]}"
finish
