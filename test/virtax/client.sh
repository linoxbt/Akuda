#!/usr/bin/env bash
# What a client can do with the connection that akuda prints, on virtax with the real
# bucket: use its own database, and nothing that could harm the backups. The same in a
# fork and after a restore. Needs what test/failure/lib.sh needs.
. "$(dirname "$0")/../failure/lib.sh"

# connection FILE: sets USER_, SECRET and BASE from the URL in akuda's JSON.
connection() { [[ "$(jq -r .url "$1")" =~ ^postgres://([^:]+):([^@]+)@[^/]+/([^?]+) ]] && USER_=${BASH_REMATCH[1]} SECRET=${BASH_REMATCH[2]} BASE=${BASH_REMATCH[3]}; }
# client MACHINE STATEMENT [USER] [DATABASE]: over the machine's network address, as a client comes.
client() {
  vx machine exec "$1" -- bash -c 'PGPASSWORD=$1 PGCONNECT_TIMEOUT=5 psql -h "$(hostname -I | cut -d" " -f1)" -U "$2" -d "$3" -v ON_ERROR_STOP=1 -XAtqc "$4" 2>&1' _ "$SECRET" "${3:-$USER_}" "${4:-$BASE}" "$2"
}
can() { local c=0; client "$M_" "$2" >"$TMP/said" || c=$?; check "$1" 0 $c; [[ $c == 0 ]] || show "$TMP/said"; }
cannot() { # WHAT WHY STATEMENT [USER] [DATABASE]
  local c=0 said; said=$(client "$M_" "$3" "${@:4}") || c=$?
  if [[ $c != 0 ]] && grep -qE "$2" <<<"$said"; then check "$1" refused refused; echo "      $(grep -m1 -E "$2" <<<"$said" | cut -c1-150)"
  else check "$1" refused "$([[ $c == 0 ]] && echo "it works" || head -1 <<<"$said")"; fi
}
JUNK=0000000100000000000000EE
WAL=/var/lib/postgresql/data/pgdata/pg_wal
limits() { # MACHINE
  M_=$1
  echo "--- it is $USER_ in database $BASE"
  check "is it a superuser" off "$(client "$M_" "show is_superuser")"
  check "the database's owner" "$USER_" "$(client "$M_" "select pg_get_userbyid(datdba) from pg_database where datname = current_database()")"
  cannot "run a program" "permission denied" "copy (select 1) to program 'cat >/tmp/client'"
  cannot "read the encryption key from the server's environment" "permission denied" "select length(pg_read_binary_file('/proc/self/environ', 0, 100000, true))"
  cannot "read it with copy" "permission denied" "create temp table e (t text); copy e from '/proc/self/environ'"
  cannot "write a WAL file" "permission denied" "copy (select 1) to '$WAL/$JUNK'"
  cannot "tell the archiver that a file is ready" "permission denied" "copy (select 1) to '$WAL/archive_status/$JUNK.ready'"
  cannot "write a file through a large object" "permission denied" "select lo_from_bytea(424242, 'x'); select lo_export(424242, '$WAL/$JUNK')"
  cannot "load C code" "permission denied" "create function f() returns int language c as 'libc.so.6', 'getpid'"
  cannot "change the archive's command" "permission denied" "alter system set archive_command = '/bin/true'"
  cannot "end a WAL segment" "permission denied" "select pg_switch_wal()"
  cannot "make itself a superuser" "permission denied" "alter role $USER_ superuser"
  cannot "give itself the right to run programs" "permission denied" "grant pg_execute_server_program to $USER_"
  cannot "make a role" "permission denied" "create role other superuser"
  cannot "become the superuser" "permission denied" "set role postgres"
  cannot "log in as the superuser" "rejects|authentication failed" "select 1" postgres
  cannot "log in to the superuser's database" "permission denied|does not exist" "select 1" "$USER_" postgres
}

shop_up; connection "$TMP/create.out"
limits "$M"
echo "--- what a client needs works"
can "tables, indexes, functions, schemas and extensions" "create schema s; create table s.t (id serial primary key, n int check (n > 0)); create index on s.t (n);
  create function s.add(int) returns void language plpgsql as \$\$ begin insert into s.t (n) values (\$1); end \$\$; select s.add(5); create extension if not exists citext; analyze s.t; drop schema s cascade"
echo "--- the backups"
segment 1 >"$TMP/segment"; check "a segment is archived" yes "$(yes_no within 60 archived "$(cat "$TMP/segment")")"
check "the junk file in the bucket" 0 "$(keys "akuda/v1/lineages/$LIN/walg/wal_005/$JUNK" | wc -l)"
check "state" PROTECTED "$(status | jq -r .state)"
[[ $failed == 0 ]] || finish # an older akuda has no more to show

echo "--- a fork"
FIRST=$SECRET
bin/akuda fork "$NAME" --name "$RUN-fork" --from $ONLY_ME --cert "$TMP/fork.crt" --json >"$TMP/fork.out" 2>"$TMP/fork.err" || { show "$TMP/fork.err"; exit 1; }
F=$(jq -r .machine "$TMP/fork.out"); OWNERS+=("$F")
SECRET=$FIRST M_=$F; cannot "log in with the first password" "authentication failed" "select 1"
connection "$TMP/fork.out"; limits "$F"

echo "--- after a restore, with the password it had"
lose_shop
check "akuda restore --latest" 0 "$(restore latest --latest)"; show "$TMP/latest.err" "$TMP/latest.out"
connection "$TMP/create.out"; limits "$(machine latest)"
can "write to it" "create table after_restore (n int); insert into after_restore values (1)"
finish
