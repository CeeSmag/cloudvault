#!/usr/bin/env bash
# Build the web UI and the CloudVault binary.
#
# The binary is written to <repo>/cloudvault, the path the systemd unit and the
# /usr/local/bin symlink created by the installer point to.
#   scripts/build.sh            # frontend + backend
#   scripts/build.sh --backend  # backend only (reuses backend/ui/dist)
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
OUT="${CLOUDVAULT_OUT:-$ROOT/cloudvault}"

if [[ "${1:-}" != "--backend" ]]; then
    echo "==> Building frontend"
    (cd "$ROOT/frontend" && npm ci --no-audit --no-fund && npm run build)
fi

echo "==> Building backend -> $OUT"
(cd "$ROOT/backend" && go build -trimpath -ldflags "-s -w" -o "$OUT" .)
echo "==> Done"
