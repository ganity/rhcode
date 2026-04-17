#!/bin/bash
# rhcode Claude Code Notification Hook Handler
# Forwards notification events to the rhcode control plane.

set -euo pipefail

RHCODE_HOST="${RHCODE_HOST:-http://localhost:8080}"
SESSION_ID="${RHCODE_SESSION_ID:-}"

# Read notification from environment variable
NOTIFICATION="${CLAUDE_NOTIFICATION:-}"

# Build the payload
PAYLOAD=$(cat <<EOF
{
  "title": "Notification",
  "message": "$NOTIFICATION",
  "level": "info",
  "session_id": "$SESSION_ID"
}
EOF
)

# Send to rhcode control plane (fire and forget)
curl -s -X POST \
  "${RHCODE_HOST}/api/hooks/notification?session_id=${SESSION_ID}" \
  -H "Content-Type: application/json" \
  -d "$PAYLOAD" \
  --max-time 5 > /dev/null 2>&1 || true

exit 0
