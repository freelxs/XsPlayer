#!/usr/bin/env bash
# Download the official -Dgpl=false LGPL-2.1+ libmpv builds published by
# mygo-player, and verify each file against mygo-plugin.json.
# Usage: scripts/fetch-libmpv.sh [darwin/universal|windows/amd64|linux/amd64|linux/arm64]
set -euo pipefail

ROOT="$(cd "$(dirname "$0")/.." && pwd -P)"
cd "$ROOT"

if [[ "${JSTV_SKIP_LIBMPV_FETCH:-}" == 1 ]]; then
  exit 0
fi

PLATFORM="${1:-}"
if [[ -z "$PLATFORM" ]]; then
  echo "Usage: $0 <platform>" >&2
  exit 2
fi

GO_BIN="${GO_BIN:-go}"
exec "$GO_BIN" run ./scripts/fetchlibmpv "$PLATFORM"
