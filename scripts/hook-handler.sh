#!/bin/bash
# rhcode Claude Code Hook Handler
# This script is called by Claude Code's PreToolUse hook.
# It forwards the hook event to the rhcode control plane and waits for approval.

set -euo pipefail

RHCODE_HOST="${RHCODE_HOST:-http://localhost:8080}"
SESSION_ID="${RHCODE_SESSION_ID:-}"

# Read tool input from stdin (Claude Code provides this as environment variable)
TOOL_INPUT="${CLAUDE_TOOL_INPUT:-}"
TOOL_NAME="${CLAUDE_TOOL_NAME:-}"

# Build the payload
PAYLOAD=$(cat <<EOF
{
  "tool_name": "$TOOL_NAME",
  "tool_input": $TOOL_INPUT,
  "session_id": "$SESSION_ID"
}
EOF
)

# Send to rhcode control plane
RESPONSE=$(curl -s -X POST \
  "${RHCODE_HOST}/api/hooks/pre-tool-use?session_id=${SESSION_ID}" \
  -H "Content-Type: application/json" \
  -d "$PAYLOAD" \
  --max-time 300)

# Parse the response
DECISION=$(echo "$RESPONSE" | python3 -c "import sys,json; print(json.load(sys.stdin).get('decision','allow'))" 2>/dev/null || echo "allow")
EXIT_CODE=$(echo "$RESPONSE" | python3 -c "import sys,json; print(json.load(sys.stdin).get('exit_code',0))" 2>/dev/null || echo "0")

if [ "$DECISION" = "block" ]; then
  echo "Operation blocked: awaiting approval" >&2
  exit "$EXIT_CODE"
fi

# Allow the operation
exit 0
