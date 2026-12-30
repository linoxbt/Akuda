#!/usr/bin/env bash
# One sentence to a real agent, which has the tools of `akuda mcp` on SERVER and no others:
#   agent-claude.sh SERVER DATABASE
# Needs Claude Code, signed in, on this computer, and ssh to SERVER. The database and its
# kit are in the home folder there. The server is given to this one run only, with the
# command that `claude mcp add akuda -- ssh SERVER akuda mcp` would save.
set -euo pipefail
SERVER=$1 DB=$2 TMP=$(mktemp -d); trap 'rm -rf "$TMP"' EXIT
SENTENCE="Check my database $DB, back it up, and rehearse a restore to prove that it can be brought back."
there() { ssh -n -o BatchMode=yes "$SERVER" "$1"; }
echo "client:   Claude Code $(claude --version | cut -d' ' -f1), on this computer"
echo "server:   ssh $SERVER akuda mcp"
echo "sentence: $SENTENCE"
before=$(there "akuda status $DB --json" | jq .backups)
cd "$TMP"
env -u CLAUDECODE claude --print "$SENTENCE" --strict-mcp-config --setting-sources "" --no-session-persistence \
  --mcp-config "$(jq -nc --arg s "$SERVER" '{mcpServers: {akuda: {command: "ssh", args: [$s, "akuda", "mcp"]}}}')" \
  --tools "" --allowedTools "mcp__akuda" --output-format stream-json --verbose >events 2>errors </dev/null || { cat errors; exit 1; }
echo "--- what the agent was given, did and said"
jq -r 'if .type == "system" and .subtype == "init" then "tools: " + (.tools | join(", "))
  elif .type == "assistant" then .message.content[] | if .type == "text" then "agent: " + .text elif .type == "tool_use" then "  calls \(.name) \(.input | tojson)" else empty end
  elif .type == "user" then .message.content[]? | select(.type? == "tool_result") | "  gets  " + ((.content | if type == "array" then map(.text? // "") | join(" ") else tostring end)[:300])
  elif .type == "result" then "--- ended: \(.subtype), \(.num_turns) turns, \(.duration_ms / 1000 | floor) s" else empty end' events
echo "--- was it done?"
failed=0; check() { if [[ "$3" == "$2" ]]; then echo "ok    $1: $3"; else echo "FAIL  $1: got '$3', want '$2'"; failed=1; fi; }
called() { jq -r 'select(.type == "assistant") | .message.content[] | select(.type == "tool_use").name' events; }
check "tools of other kinds that it had" 0 "$(jq -r 'select(.subtype? == "init").tools[]' events | grep -vc '^mcp__akuda__' || true)"
for t in status backup drill; do check "it called $t" yes "$(called | grep -qx "mcp__akuda__$t" && echo yes || echo no)"; done
check "backups of $DB now, and before" "$((before + 1)) $before" "$(there "akuda status $DB --json" | jq .backups) $before"
check "$DB is" PROTECTED "$(there "akuda status $DB --json" | jq -r .state)"
[[ $failed == 0 ]] && echo "AGENT PASS" || { echo "AGENT FAILED"; exit 1; }
