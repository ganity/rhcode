#!/bin/bash
# Rebuild rhcode and restart the user-level systemd service for this project.

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
PROJECT_ROOT="$(cd "$SCRIPT_DIR/.." && pwd)"
SERVICE_NAME="${SERVICE_NAME:-rhcode.service}"
LOG_LINES="${LOG_LINES:-20}"
BUILD_TARGET="build"

usage() {
    cat <<EOF
Usage: $(basename "$0") [--with-web] [--service <name>] [--logs <lines>]

Options:
  --with-web        Build web assets first via 'make all'
  --service <name>  Override the user systemd service name
  --logs <lines>    Show this many recent journal lines after restart
  -h, --help        Show this help
EOF
}

while [ $# -gt 0 ]; do
    case "$1" in
        --with-web)
            BUILD_TARGET="all"
            shift
            ;;
        --service)
            if [ $# -lt 2 ]; then
                echo "Missing value for --service" >&2
                exit 1
            fi
            SERVICE_NAME="$2"
            shift 2
            ;;
        --logs)
            if [ $# -lt 2 ]; then
                echo "Missing value for --logs" >&2
                exit 1
            fi
            LOG_LINES="$2"
            shift 2
            ;;
        -h|--help)
            usage
            exit 0
            ;;
        *)
            echo "Unknown argument: $1" >&2
            usage >&2
            exit 1
            ;;
    esac
done

require_command() {
    if ! command -v "$1" >/dev/null 2>&1; then
        echo "Required command not found: $1" >&2
        exit 1
    fi
}

require_command make
require_command systemctl
require_command journalctl

echo "Using project root: $PROJECT_ROOT"
echo "Using service: $SERVICE_NAME"

UNIT_WORKDIR="$(systemctl --user show "$SERVICE_NAME" -p WorkingDirectory --value)"
if [ -z "$UNIT_WORKDIR" ]; then
    echo "Failed to resolve WorkingDirectory for $SERVICE_NAME" >&2
    exit 1
fi

if [ "$UNIT_WORKDIR" != "$PROJECT_ROOT" ]; then
    echo "Service $SERVICE_NAME points to a different WorkingDirectory: $UNIT_WORKDIR" >&2
    echo "Current project root is: $PROJECT_ROOT" >&2
    exit 1
fi

cd "$PROJECT_ROOT"

echo "Building target: $BUILD_TARGET"
make "$BUILD_TARGET"

echo "Restarting service: $SERVICE_NAME"
systemctl --user restart "$SERVICE_NAME"

echo "Service status:"
systemctl --user status "$SERVICE_NAME" --no-pager

echo "Recent logs:"
journalctl --user -u "$SERVICE_NAME" -n "$LOG_LINES" --no-pager
