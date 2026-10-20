#!/usr/bin/env bash
#
# Start a throwaway CloudVault server for the Playwright tests and seed it
# with sample files.
#
# Nothing here may touch the real installation: HOME, the storage directory
# and the trash all live in a temporary directory, --no-install keeps the
# installer and the tray out of the way, and the port is never 8080 (the live
# service). The temp directory is removed when the server stops.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
BIN="${CLOUDVAULT_BIN:-$ROOT/cloudvault}"
PORT="${CLOUDVAULT_E2E_PORT:-8799}"
PASSWORD="${CLOUDVAULT_E2E_PASSWORD:-test-password}"

if [ ! -x "$BIN" ]; then
  echo "e2e: no binary at $BIN - run scripts/build.sh first" >&2
  exit 1
fi

TEST_HOME="$(mktemp -d -t cloudvault-e2e-XXXXXX)"
STORAGE="$TEST_HOME/VaultStorage"
mkdir -p "$STORAGE"

# The server must see ONLY the temporary home. Without this it reads the real
# configuration (Tailscale on) and joins the real tailnet with the real node
# identity, next to the live service. A fresh home has the defaults, where
# Tailscale is off, and no sudo, display or tray to find.
export HOME="$TEST_HOME"
export XDG_CONFIG_HOME="$TEST_HOME/.config"
export XDG_DATA_HOME="$TEST_HOME/.local/share"
export XDG_CACHE_HOME="$TEST_HOME/.cache"
export TMPDIR="$TEST_HOME/tmp"
mkdir -p "$XDG_CONFIG_HOME" "$XDG_DATA_HOME" "$XDG_CACHE_HOME" "$TMPDIR"
unset DISPLAY WAYLAND_DISPLAY SUDO_USER

cleanup() {
  rm -rf "$TEST_HOME"
}
trap cleanup EXIT

# --- Sample content the tests navigate ------------------------------------
mkdir -p "$STORAGE/Photos/Trip" "$STORAGE/Documents"
printf '# Release notes\n\nCloudVault **2.0** notes.\n\n- one\n- two\n' > "$STORAGE/Documents/notes.md"
printf 'name,qty\napples,3\npears,5\n' > "$STORAGE/Documents/stock.csv"
printf 'hello from the editor\n' > "$STORAGE/Documents/hello.txt"
printf 'binary-ish content' > "$STORAGE/Documents/archive.zip"
# A 1x1 PNG, so the image preview has something real to show.
base64 -d > "$STORAGE/Photos/pixel.png" <<'PNG'
iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8DwHwAFAAH/q842iQAAAABJRU5ErkJggg==
PNG
cp "$STORAGE/Photos/pixel.png" "$STORAGE/Photos/pixel2.png"
printf 'inside the trip folder\n' > "$STORAGE/Photos/Trip/day1.txt"

echo "e2e: serving $STORAGE on 127.0.0.1:$PORT (HOME=$TEST_HOME)" >&2

# The temp dir is often a small tmpfs, so the reserve is the smallest one
# allowed (500 MB); with less room than that no upload would fit.
free_kb="$(df -Pk "$STORAGE" | awk 'NR==2 {print $4}')"
if [ "${free_kb:-0}" -lt $((600 * 1024)) ]; then
  echo "e2e: the temporary folder has only $((free_kb / 1024)) MB free; at least 600 MB are needed" >&2
  exit 1
fi
# Not exec: the shell has to outlive the server so the exit trap can remove the
# temporary home. A stop signal is passed on to the server.
"$BIN" \
  --no-install \
  --password "$PASSWORD" \
  --addr "127.0.0.1:$PORT" \
  --dir "$STORAGE" \
  --trash-dir "$STORAGE/.trash" \
  --disk-reserve 500MB &
server=$!
trap 'kill "$server" 2>/dev/null || true' TERM INT
wait "$server" || true
wait "$server" 2>/dev/null || true
