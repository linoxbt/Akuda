#!/usr/bin/env bash
# Gives a Postgres that a test started by hand a certificate, so that it takes
# connections from the network: certificate.sh COMMAND... with a command that runs
# others in its machine as root. akuda create, fork and restore do this themselves.
set -euo pipefail
tmp=$(mktemp -d); trap 'rm -rf "$tmp"' EXIT
"$@" akuda-wal tls-request >"$tmp/request"
openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -keyout "$tmp/ca.key" -out "$tmp/ca.crt" -days 1 -subj "/CN=test" 2>/dev/null
openssl x509 -req -in "$tmp/request" -CA "$tmp/ca.crt" -CAkey "$tmp/ca.key" -days 1 -subj "/CN=test server" -out "$tmp/crt" 2>/dev/null
"$@" akuda-wal tls-install "$(base64 -w0 "$tmp/crt")"
