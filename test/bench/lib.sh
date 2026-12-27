# Shared by the benchmarks. They use the setup and cleanup of the failure tests, on
# the real cluster and the real bucket. Nothing else may run at the same time.
. "$(dirname "${BASH_SOURCE[0]}")/../failure/lib.sh"

now() { date +%s.%N; }
since() { awk -v a="$1" -v b="$(now)" 'BEGIN {printf "%.1f", b - a}'; }
# summary WHAT UNIT VALUES...: the smallest, the median and the largest.
summary() { local w=$1 u=$2; shift 2; printf '%s\n' "$@" | sort -g | awk -v w="$w" -v u="$u" '{v[NR] = $1} END {m = NR % 2 ? v[(NR + 1) / 2] : (v[NR / 2] + v[NR / 2 + 1]) / 2; printf "RESULT  %s: median %s %s, from %s to %s, %d runs\n", w, m, u, v[1], v[NR], NR}'; }
# stored PREFIX: objects and bytes in the bucket under it.
stored() {
  local token= page objects=0 bytes=0 n b
  while true; do
    page=$(operator GET "?list-type=2&prefix=${1//\//%2F}${token:+&continuation-token=$token}")
    read -r n b < <(grep -o '<Size>[0-9]*' <<<"$page" | awk -F'>' '{n++; s += $2} END {printf "%d %.0f\n", n, s}')
    objects=$((objects + n)) bytes=$((bytes + b))
    grep -q '<IsTruncated>true' <<<"$page" || break
    token=$(grep -o '<NextContinuationToken>[^<]*' <<<"$page" | cut -d'>' -f2 | jq -sRr 'rtrimstr("\n") | @uri')
  done
  echo "$objects $bytes"
}
mb() { awk -v b="$1" 'BEGIN {printf "%.1f", b / 1e6}'; }
waiting() { on "$1" "select count(*) from pg_ls_archive_statusdir() where name like '%.ready'"; }
none_waiting() { [[ $(waiting "$1") == 0 ]]; }
# drained MACHINE LINEAGE: ends the segment and waits until all WAL is in the bucket.
drained() { on "$1" "select pg_switch_wal()" >/dev/null; within 900 none_waiting "$1"; }

# pgbench runs on the server and not in the database's machine, so that it takes no
# CPU from it. The program comes out of the machine, with the libraries it needs.
get_pgbench() { # MACHINE
  mkdir -p "$TMP/pg"
  in_machine "$1" -- bash -c 'p=/usr/lib/postgresql/17/bin/pgbench; tar chf - -C / ${p#/} $(ldd $p | grep -o "/[^ ]*" | grep -vE "/(ld-linux|libc\.|libm\.)" | sed "s|^/||") 2>/dev/null' | tar xf - -C "$TMP/pg"
  echo "      client: $(pgb --version), on the server itself, over the machine's private address"
}
pgb() { (pgb_exec "$@"); }
# pgb_exec replaces the shell. With & after it, $! is pgbench itself.
pgb_exec() { LD_LIBRARY_PATH=$(find "$TMP/pg" -name '*.so*' -printf '%h\n' | sort -u | paste -sd:) exec "$TMP/pg/usr/lib/postgresql/17/bin/pgbench" "$@"; }
# target MACHINE PASSWORD: where pgbench connects to.
target() { PGHOST=$(vx machine get "$1" --json | jq -r '.shape.devices[] | select(.kind == "net").address'); export PGHOST PGPASSWORD=$2 PGUSER=postgres PGDATABASE=postgres PGSSLMODE=disable; }
