#!/bin/sh
# Sync the main project's web/ into the sibling deploy/ test-build folder
# and rebuild the deploy binary. Run from ANY directory.
#
# The deploy folder is a sibling of this repository (../deploy) and holds the
# isolated test build: binary, config, library, database, synced web/.
set -eu

MAIN_DIR="$(cd "$(dirname "$0")/.." && pwd)"
ROOT="$(cd "$MAIN_DIR/.." && pwd)"
DEPLOY="$ROOT/deploy"

if [ ! -d "$DEPLOY" ]; then
  echo "deploy folder not found at: $DEPLOY" >&2
  exit 1
fi

mkdir -p "$DEPLOY/web"
rm -rf "$DEPLOY/web"
cp -r "$MAIN_DIR/web" "$DEPLOY/web"

cd "$MAIN_DIR"
go build -o "$DEPLOY/markitdown" ./cmd/server

echo "Deploy synced: $DEPLOY"
