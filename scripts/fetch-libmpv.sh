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
MODDIR="$("$GO_BIN" list -m -f '{{.Dir}}' github.com/arixbit/mygo-player)"
MANIFEST="$MODDIR/internal/desktopmpv/mygo-plugin.json"
[[ -f "$MANIFEST" ]] || { echo "missing mygo-player manifest: $MANIFEST" >&2; exit 1; }

CACHE_ROOT="${JSTV_CACHE_ROOT:-${RUNNER_TEMP:-${TMPDIR:-/tmp}}/jstv-player-cache}"
CACHE="$CACHE_ROOT/libmpv"
mkdir -p "$CACHE"

sha256_file() {
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$1" | awk '{print $1}'
  else
    shasum -a 256 "$1" | awk '{print $1}'
  fi
}

manifest_field() {
  local platform="$1" field="$2"
  python3 - "$MANIFEST" "$platform" "$field" <<'PY'
import json, sys
manifest, platform, field = sys.argv[1], sys.argv[2], sys.argv[3]
data = json.load(open(manifest))
files = data["libraries"][0]["files"]
print(files[platform][field])
PY
}

fetch_one() {
  local platform="$1" dest="$2"
  local name url sha archive actual
  name="$(manifest_field "$platform" name)"
  url="$(manifest_field "$platform" url)"
  sha="$(manifest_field "$platform" sha256)"
  [[ "$sha" =~ ^[a-fA-F0-9]{64}$ ]] || { echo "invalid sha256 for $platform" >&2; return 1; }
  archive="$CACHE/$(basename "$url")"
  if [[ ! -f "$archive" ]]; then
    curl --fail --location --retry 3 --connect-timeout 30 --silent --show-error "$url" -o "$archive.tmp"
    mv "$archive.tmp" "$archive"
  fi
  actual="$(sha256_file "$archive")"
  if [[ "$(printf '%s' "$actual" | tr '[:upper:]' '[:lower:]')" != "$(printf '%s' "$sha" | tr '[:upper:]' '[:lower:]')" ]]; then
    rm -f "$archive"
    echo "libmpv SHA-256 mismatch for $platform" >&2
    return 1
  fi
  mkdir -p "$(dirname "$dest")"
  cp "$archive" "$dest"
  printf '%s\n' "$dest"
}

case "$PLATFORM" in
  darwin/universal|darwin)
    mkdir -p "$ROOT/resources/darwin-arm64" "$ROOT/resources/darwin-amd64"
    fetch_one darwin-arm64 "$ROOT/resources/darwin-arm64/libmpv.dylib"
    fetch_one darwin-amd64 "$ROOT/resources/darwin-amd64/libmpv.dylib"
    ;;
  windows/amd64|windows)
    fetch_one windows-amd64 "$CACHE/mpv-2.dll"
    ;;
  linux/amd64|linux)
    fetch_one linux-amd64 "$CACHE/libmpv.so"
    ;;
  linux/arm64)
    fetch_one linux-arm64 "$CACHE/libmpv.so"
    ;;
  *)
    echo "unsupported platform: $PLATFORM" >&2
    exit 2
    ;;
esac
