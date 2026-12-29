# Where the time goes during a fork. Sourced by forktest.sh.
#
# timeline_start: from here on, notes each vx command with its start and end, the
# server's disk once a second, and twice a second what the writer's session waits
# for. timeline_print BEGAN ENDED prints it, in seconds from BEGAN.
timeline_start() {
  local real; real=$(command -v vx)
  mkdir -p "$TMP/traced"
  cat >"$TMP/traced/vx" <<END
#!/bin/bash
b=\$(date +%s.%N); "$real" "\$@"; c=\$?
printf '%s %s %s\n' "\$b" "\$(date +%s.%N)" "\$1 \$2 \$3" >>"$TMP/steps"
exit \$c
END
  chmod +x "$TMP/traced/vx"; : >"$TMP/steps"
  S_TIME_FORMAT=ISO iostat -dxyt -p sda 1 >"$TMP/disk" 2>&1 & TRACERS=($!)
  vx machine exec "$M" --input -- psql -h /var/run/postgresql -U postgres -d app -XAtF' ' >"$TMP/events" 2>&1 \
    <<<"select extract(epoch from clock_timestamp()), coalesce(wait_event_type || ':' || wait_event, 'running'), (select count(*) from pg_stat_activity where wait_event in ('WALSync', 'WalSync', 'WALWrite')) from pg_stat_activity where usename = 'app' and backend_type = 'client backend' limit 1 \\watch 0.5" & TRACERS+=($!)
}
timeline_print() {
  local b e; b=$(date -d "$1" +%s.%N) e=$(date -d "$2" +%s.%N)
  sleep 1; kill "${TRACERS[@]}" 2>/dev/null || true; wait "${TRACERS[@]}" 2>/dev/null || true; TRACERS=()
  echo "      steps of the fork, in seconds from its start:"
  awk -v b="$b" '{s = $1 - b; t = $2 - b; $1 = $2 = ""; if (t - s >= 0.3) printf "        %6.1f to %6.1f  %5.1f s %s\n", s, t, t - s, $0}' "$TMP/steps" | sort -n
  echo "      commits that took longer than 1 s:"
  awk -v b="$b" -v e="$e" '{split($2, t, /[-:TZ]/); s = mktime(t[1] " " t[2] " " t[3] " " t[4] " " t[5] " " int(t[6]), 1) + t[6] % 1; if (p && s - p > 1 && s > b - 5 && p < e) printf "        %6.1f to %6.1f  %5.1f s\n", p - b, s - b, s - p; p = s}' "$LOG"
  echo "      what the writer's session waited for, times seen from start to end:"
  awk -v b="$b" -v e="$e" 'NF >= 2 && $1 > b && $1 < e {n[$2]++} END {for (k in n) print "        " n[k], k}' "$TMP/events" | sort -rn
  echo "      the server's disk, average of each 5 s: MB/s read, MB/s written, ms per write, ms per flush, % busy"
  awk -v b="$b" -v e="$e" '/^[0-9]{4}-/ {gsub(/[-:T]/, " "); sub(/[+Z].*/, ""); now = mktime($0, 1) - b} $1 == "r/s" {next} $1 == "Device" {for (i = 1; i <= NF; i++) c[$i] = i} $1 == "sda" && now > -5 && now < e - b + 5 {k = int((now + 5) / 5) - 1; n[k]++; r[k] += $c["rkB/s"]; w[k] += $c["wkB/s"]; a[k] += $c["w_await"]; f[k] += $c["f_await"]; u[k] += $c["%util"]; if (k > m) m = k}
    END {for (k = -1; k <= m; k++) if (n[k]) printf "        %4d s: %6.1f %6.1f %7.1f %7.1f %5.0f\n", k * 5, r[k] / n[k] / 1024, w[k] / n[k] / 1024, a[k] / n[k], f[k] / n[k], u[k] / n[k]}' "$TMP/disk"
}
