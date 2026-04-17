#!/bin/bash
# Build the React + xterm.js frontend and embed it into the Go binary.
# Run from the project root: scripts/build-web.sh

set -e

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
PROJECT_ROOT="$(cd "$SCRIPT_DIR/.." && pwd)"
WEB_DIR="$PROJECT_ROOT/web"
DIST_DIR="$PROJECT_ROOT/internal/web/dist"

echo "Building React frontend..."

cd "$WEB_DIR"

# Install dependencies
if [ ! -d "node_modules" ]; then
    echo "Installing npm dependencies..."
    npm install
fi

# Build for static export
echo "Running next build..."
npm run build

# Clear old dist and copy new build output
echo "Copying build output to $DIST_DIR..."
rm -rf "$DIST_DIR"/*
cp -r "$WEB_DIR/out/"* "$DIST_DIR/"

echo "React frontend built successfully!"
echo "Run 'go build ./cmd/rhcode' to build the Go binary with the embedded React UI."
