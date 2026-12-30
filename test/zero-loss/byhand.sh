#!/usr/bin/env bash
# The risky parts of the zero-loss mode, by hand, before any of it was built.
#
#   a) pg_receivewal --synchronous on the second server, outside any machine, and commits
#      that wait for it
#   b) a standby machine there that replays what the receiver has, is hibernated, woken,
#      catches up and is promoted
#
# usage: byhand.sh FIRST SECOND     names for ssh. The client runs on this computer.
set -uo pipefail
A=$1 B=$2 N=zl-hand
on() { ssh -n -o BatchMode=yes "$1" ". ~/akuda-env.sh; cd ~/akuda; $2"; }
addr() { ssh -G "$1" | sed -n 's/^hostname //p'; }
AIP=$(addr "$A") BIP=$(addr "$B") ME=$(ip -4 -o addr show scope global | awk '$2 ~ /^en/ {print $4; exit}' | cut -d/ -f1)
T=$(mktemp -d); failed=0
check() { if [[ "$2" == "$3" ]]; then echo "ok    $1: $3"; else echo "FAIL  $1: got $3, want $2"; failed=1; fi; }
now() { date +%s%3N; }
took() { echo "      $1: $(($(now) - $2)) ms"; }
R=/usr/lib/postgresql/18/bin DIR=/var/lib/zl-hand
cleanup() {
  echo "--- cleaning up"
  on $B "sudo systemctl stop zl-receiver 2>/dev/null; sudo rm -rf $DIR; vx machine stop $N-standby --force --wait >/dev/null 2>&1
    S=\$(vx machine list --json | jq -r '.machines[]|select(.name==\"$N-standby\").id'); P=\$(vx port list --json | jq -r '.ports[]|select(.name==\"$N\").id')
    for p in \$P; do vx port release \$p >/dev/null; done; for s in \$S; do vx machine stop \$s --force --wait >/dev/null 2>&1; for i in 1 2 3 4 5 6; do vx machine remove \$s --disks all >/dev/null 2>&1 && break; sleep 1; done; done; sleep 1
    for n in \$(vx network list --json | jq -r '.networks[]|select(.name==\"$N\").id'); do vx network remove \$n >/dev/null; done"
  on $A "for p in \$(vx port list --json | jq -r '.ports[]|select(.name|startswith(\"$N\")).id'); do vx port release \$p >/dev/null; done"
  on $A "for m in \$(vx machine list --json | jq -r '.machines[]|select(.name==\"$N\").id'); do vx machine stop \$m --force --wait >/dev/null 2>&1; for i in 1 2 3 4 5 6 7 8; do vx machine remove \$m --disks all >/dev/null 2>&1 && break; sleep 1; done; done
    for n in \$(vx network list --json | jq -r '.networks[]|select(.name==\"$N\").id'); do vx network remove \$n >/dev/null; done
    for n in \$(vx secret store list --json | jq -r '.stores[]|select(.name==\"$N\").id'); do vx secret store remove \$n >/dev/null; done; rm -f ~/$N.kit.json ~/$N.crt"
  rm -rf "$T"
}
trap cleanup EXIT

echo "--- the primary, on the first server"
on $A "bin/akuda create $N --disk 10G --from $ME/32 --kit ~/$N.kit.json --kit-saved --json 2>/dev/null" >"$T/create" || exit 1
M=$(jq -r .machine "$T/create") PW=$(jq -r .password "$T/create") PORT=$(jq -r .port.port "$T/create")
on $A "cat ~/$N.crt" >"$T/root.crt"
sql() { on $A "vx machine exec $M --user postgres -- psql -U postgres -XAtc \"$1\""; }
client() { PGCONNECT_TIMEOUT=3 ${PSQL:-psql} "postgres://app:$PW@$1/app?sslmode=verify-full&sslrootcert=$T/root.crt" -XAtq "${@:2}"; }
RPW=$(head -c 16 /dev/urandom | xxd -p)
sql "create role akuda_receiver login replication password '$RPW'"
on $A "vx machine exec $M -- sh -c 'echo \"hostssl replication akuda_receiver all scram-sha-256\" >>/etc/akuda/pg_hba.conf'"; sql "select pg_reload_conf()" >/dev/null
RPORT=$(on $A "vx port allocate ports tcp --to $M:eth0:5432 --name $N-receiver --from $BIP/32 --json" | jq -r .port)

echo "--- a) the receiver, on the second server"
ssh $B "sudo install -d -o \$USER -m 700 $DIR $DIR/wal; cat >$DIR/root.crt" <"$T/root.crt"
printf '%s:%s:*:akuda_receiver:%s\n' $AIP $RPORT $RPW | ssh $B "umask 077; cat >$DIR/pgpass"
C="host=$AIP port=$RPORT user=akuda_receiver sslmode=verify-full sslrootcert=$DIR/root.crt application_name=akuda_receiver connect_timeout=3"
on $B "PGPASSFILE=$DIR/pgpass $R/pg_receivewal -d '$C' --slot akuda_receiver --create-slot --if-not-exists"; check "a slot is made over TLS" 0 $?
receiver() { on $B "sudo systemd-run --quiet --collect --unit zl-receiver --uid \$USER -E PGPASSFILE=$DIR/pgpass $R/pg_receivewal -d '$C' --slot akuda_receiver --synchronous -D $DIR/wal --verbose"; }
receiver; sleep 2
echo "      $(sql "select application_name, state, sync_state, flush_lsn, ssl from pg_stat_replication join pg_stat_ssl using (pid)")"
client $AIP:$PORT -c "create table t (n bigint primary key, at timestamptz default clock_timestamp())"
echo "      200 commits, one after the other, from this computer:"
for i in $(seq 200); do echo "insert into t select coalesce(max(n),0)+1 from t;"; done >"$T/200"
t=$(now); client $AIP:$PORT -f "$T/200"; took "  without waiting for the receiver" $t
sql "alter system set synchronous_standby_names = 'akuda_receiver'" >/dev/null; sql "select pg_reload_conf()" >/dev/null; sleep 1
check "the receiver is synchronous" sync "$(sql "select sync_state from pg_stat_replication")"
t=$(now); client $AIP:$PORT -f "$T/200"; took "  waiting for the receiver" $t
on $B "sudo systemctl stop zl-receiver"
( client $AIP:$PORT -c "insert into t select max(n)+1 from t" && now >"$T/confirmed" ) & w=$!
sleep 5; check "a commit without the receiver is confirmed" no "$([[ -s "$T/confirmed" ]] && echo yes || echo no)"
t=$(now); receiver; wait $w; check "it is confirmed once the receiver is back" yes "$([[ -s "$T/confirmed" ]] && echo yes || echo no)"; took "  after its start" $t

echo "--- b) the standby, on the second server"
t=$(now); on $B "PGPASSFILE=$DIR/pgpass $R/pg_basebackup -d '$C' -Ft -X none -c fast -D $DIR/base" 2>&1 | grep -v WARNING; took "base backup" $t
on $B "d=\$(vx disk copy \$AKUDA_PG_DISK --name $N-boot --json | jq -r .id); vx disk wait \$d >/dev/null; e=\$(vx disk create 10G --name $N-data --json | jq -r .id); vx disk wait \$e >/dev/null
  n=\$(vx network create --name $N --json | jq -r .id)
  vx machine create \$d --name $N-standby --cpus 1 --memory 1G --net eth0=\$n --egress eth0=none --block data=\$e:/var/lib/postgresql/data --wait --json --command sleep -- infinity" | jq -r .id >"$T/s"
S=$(cat "$T/s"); [[ "$S" == mch_* ]] || exit 1; echo "      standby machine: $S"
vm() { on $B "vx machine exec $S -- $1"; }
cat >"$T/start.sh" <<'IN'
set -e; D=/var/lib/postgresql/data
install -d -o postgres -g postgres -m 700 $D/pgdata $D/in; mkdir -p /run/akuda /var/run/postgresql; chown postgres /var/run/postgresql
cd $D/pgdata; tar xf /var/lib/postgresql/data/base.tar; rm $D/base.tar; touch standby.signal; sed -i /synchronous_standby_names/d postgresql.auto.conf; chown -R postgres: .
cat >/run/akuda/postgresql.conf <<C
restore_command = 'cp $D/in/%f %p'
wal_retrieve_retry_interval = 200ms
archive_command = '/bin/true'
C
echo 'hostssl replication akuda_receiver all scram-sha-256' >>/etc/akuda/pg_hba.conf
gosu postgres /usr/lib/postgresql/17/bin/pg_ctl -D $D/pgdata -o "-c hba_file=/etc/akuda/pg_hba.conf" -l /tmp/pg.log -W start >/dev/null
IN
ssh $B ". ~/akuda-env.sh; vx machine fs write $S /start.sh" <"$T/start.sh"
on $B "vx machine fs write $S /var/lib/postgresql/data/base.tar <$DIR/base/base.tar"; vm "bash /start.sh"
# push: gives the machine each received file that it does not have yet. LAST=1 also gives it the
# one that is not full, which is right only when the receiver has stopped.
cat >"$T/push.sh" <<'IN'
. ~/akuda-env.sh; cd /var/lib/zl-hand; touch sent
for f in $(ls wal | grep -E '^[0-9A-F]{24}(\.partial)?$'); do n=${f%.partial}; [ $f = $n ] || [ "$2" = 1 ] || continue; grep -q $n sent && continue
  vx machine fs write $1 /var/lib/postgresql/data/in/.$n <wal/$f && vx machine exec $1 -- sh -c "chown postgres /var/lib/postgresql/data/in/.$n; mv /var/lib/postgresql/data/in/.$n /var/lib/postgresql/data/in/$n" && echo $n >>sent; done
IN
ssh $B "cat >$DIR/push.sh" <"$T/push.sh"
ssql() { vm "gosu postgres psql -U postgres -XAtc \"$1\""; }
caught() { local want=$1 end=$((SECONDS + ${2:-60})); until [[ "$(ssql "select pg_last_wal_replay_lsn() >= '$want'" 2>/dev/null)" == t ]]; do ((SECONDS < end)) || return 1; sleep 0.1; done; }
sql "select pg_switch_wal()" >/dev/null; L=$(sql "select pg_current_wal_lsn()"); sleep 1; on $B "bash $DIR/push.sh $S"
client $AIP:$PORT -c "insert into t select max(n)+1 from t"; L=$(sql "select pg_walfile_name(pg_switch_wal())" >/dev/null; sql "select pg_current_wal_flush_lsn()"); sleep 1; on $B "bash $DIR/push.sh $S"
echo "      replayed $(ssql 'select pg_last_wal_replay_lsn()'), the primary is at $L, in recovery: $(ssql 'select pg_is_in_recovery()')"
t=$(now); on $B "vx machine hibernate $S --wait" >/dev/null; check "it hibernates" 0 $?; took "hibernate" $t
client $AIP:$PORT -c "insert into t select g from generate_series(1000, 300000) g"; for i in 1 2 3; do client $AIP:$PORT -c "insert into t select max(n)+1 from t"; done
COUNT=$(client $AIP:$PORT -c "select count(*) from t"); echo "      while it sleeps, the primary gets rows: $COUNT in all, $(sql 'select pg_current_wal_flush_lsn()')"
sleep 1
echo "--- the takeover, by hand"
on $B "sudo systemctl stop zl-receiver"
t0=$(now); on $B "vx machine wake $S --wait" >/dev/null; check "it wakes" 0 $?; took "wake" $t0
t=$(now); on $B "bash $DIR/push.sh $S 1"; took "give it $(on $B "wc -l <$DIR/sent") files, with the last, partial one" $t
t=$(now); check "it promotes" t "$(ssql 'select pg_promote(true, 60)')"; took "replay what is left and promote" $t
echo "      replay ended at $(ssql "select pg_last_wal_replay_lsn(), timeline_id from pg_control_checkpoint()")"
t=$(now); P=$(on $B "vx port allocate ports tcp --to $S:eth0:5432 --name $N --from $ME/32 --json" | jq -r .port); took "open a port" $t
vm "sh -c 'cd /var/lib/postgresql/data && mkdir -p tls && cd tls && openssl req -x509 -newkey rsa:2048 -nodes -subj /CN=x -days 2 -keyout k -out c 2>/dev/null; chown -R postgres: .'" ; ssql "alter system set ssl_cert_file='/var/lib/postgresql/data/tls/c'" >/dev/null; ssql "alter system set ssl_key_file='/var/lib/postgresql/data/tls/k'" >/dev/null; ssql "alter system set ssl=on" >/dev/null; ssql "select pg_reload_conf()" >/dev/null
until PGCONNECT_TIMEOUT=3 ${PSQL:-psql} "postgres://app:$PW@$BIP:$P/app?sslmode=require" -XAtqc "insert into t select max(n)+1 from t" 2>"$T/err"; do (($(now) - t0 < 60000)) || { cat "$T/err"; break; }; sleep 0.1; done
TOTAL=$(($(now) - t0)); took "from the wake to the first confirmed write, by a client on this computer" $t0
check "that is under 15 s" yes "$( ((TOTAL < 15000)) && echo yes || echo no)"
check "rows, with the new one" $((COUNT + 1)) "$(PGCONNECT_TIMEOUT=3 ${PSQL:-psql} "postgres://app:$PW@$BIP:$P/app?sslmode=require" -XAtqc "select count(*) from t")"
[[ $failed == 0 ]] && echo "BY HAND PASS" || echo "BY HAND FAILED"; exit $failed
