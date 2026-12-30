#!/usr/bin/env bash
# What the zero-loss mode costs: two databases of the same size on one server, one with the
# mode on and one without it, measured in turn from a third computer.
#
# usage: price.sh FIRST SECOND
. "$(dirname "$0")/lib.sh"
A=$1 B=$2 SCALE=50 CLIENTS=8 PGBENCH=${PGBENCH:-pgbench}
trap 'sweep; rm -rf "$T"' EXIT
setup "$A" "$B" zl-price-on || exit 1
DBS=("$DB"); URL_on=$OLD
on "$A" "bin/akuda create zl-price-off --from $ME/32 --kit ~/zl-price-off.kit.json --kit-saved --json" >"$T/off" 2>"$T/off.log" || { cat "$T/off.log"; check "akuda create" 0 1; exit 1; }
on "$A" "cat ~/zl-price-off.crt" >"$T/off.crt"; DBS+=("$(jq -r '.db // .database' "$T/off")")
URL_off="postgres://app:$(jq -r .password "$T/off")@$(addr "$A"):$(jq -r .port.port "$T/off")/app?sslmode=verify-full&sslrootcert=$T/off.crt"
echo "      both on $A with the default 1 CPU and 1 GiB, the second server is $B, the client is this computer. $($PGBENCH --version)"
echo 'insert into one values (default, now());' >"$T/one.sql"
for m in on off; do
  u=URL_$m; ${PSQL:-psql} "${!u}" -XAtqc "create table one (n bigserial primary key, at timestamptz)"
  $PGBENCH -i -q -s $SCALE "${!u}" >/dev/null 2>&1 & done; wait
sleep 20
r=0; for m in off on on off off on; do
  r=$((r + 1)); u=URL_$m; began=$(date -u +%T)
  $PGBENCH -n -c 1 -T 15 -f "$T/one.sql" -l --log-prefix="$T/run$r" "${!u}" >"$T/one$r" 2>&1 || { cat "$T/one$r"; check "pgbench" 0 1; }
  $PGBENCH -n -c $CLIENTS -j 2 -T 40 "${!u}" >"$T/tpc$r" 2>&1 || { cat "$T/tpc$r"; check "pgbench" 0 1; }
  python3 - "$m" "$r" "$T" "$began" <<'P' | tee -a "$T/all"
import sys, glob, re
m, r, t, began = sys.argv[1:]
v = sorted(int(l.split()[2]) / 1000 for f in glob.glob(f"{t}/run{r}.*") for l in open(f))
s = open(f"{t}/tpc{r}").read(); g = lambda p: float(re.search(p, s)[1])
print(f"      run {r} from {began}, mode {m:3}: one client, one row in each commit: median {v[len(v)//2]:.2f} ms, 99% under {v[len(v)*99//100]:.2f} ms. pgbench: {g(r'tps = ([0-9.]+)'):.0f} tps, {g(r'latency average = ([0-9.]+)'):.1f} ms, {int(g(r'failed transactions: ([0-9]+)'))} failed")
P
done
echo "      when the standby slept and woke, on the second server's disk, where the receiver also writes:"
on "$B" "sudo -n journalctl -u akuda-keeper-zl-price-on --no-pager -o short-iso --utc" | grep -E 'sleep|waking' | sed 's/^\([^ ]*\) .*\]: /      \1  /'
python3 - "$T/all" <<'P'
import sys, re, statistics as s
rows = [re.search(r"mode (\w+).*median ([\d.]+) ms, 99% under ([\d.]+) ms.*: (\d+) tps, ([\d.]+) ms", l).groups() for l in open(sys.argv[1])]
for i, what in enumerate(["one commit, median, ms", "one commit, 99% under, ms", "pgbench, 8 clients, tps", "pgbench, 8 clients, average ms"], 1):
    c = {m: [float(x[i]) for x in rows if x[0] == m] for m in ("off", "on")}
    print(f"RESULT  {what}: off {s.median(c['off']):g} ({min(c['off']):g} to {max(c['off']):g}), on {s.median(c['on']):g} ({min(c['on']):g} to {max(c['on']):g}), 3 runs each")
P
clear_server "$A" zl-price-on zl-price-off & clear_server "$B" zl-price-on & for d in "${DBS[@]}"; do clear_bucket "$d" & done; wait
[[ $failed == 0 ]] && echo "PRICE DONE" || { echo "PRICE FAIL"; exit 1; }
