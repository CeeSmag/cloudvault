#!/usr/bin/env bash
# Build the web UI and the CloudVault binary.
#
# The binary is written to <repo>/cloudvault (installed copy lives at
# ~/.local/lib/cloudvault/cloudvault; ~/.local/bin/cloudvault links here).
#   scripts/build.sh            # web + backend
#   scripts/build.sh --backend  # backend only (reuses cmd/cloudvault/ui/dist)
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
OUT="${CLOUDVAULT_OUT:-$ROOT/cloudvault}"

if [[ "${1:-}" != "--backend" ]]; then
    echo "==> Building web frontend"
    if [[ "${CLOUDVAULT_FORCE_NPM_CI:-0}" == "1" ]] || [[ ! -d "$ROOT/web/node_modules" ]] || [[ "$ROOT/web/package-lock.json" -nt "$ROOT/web/node_modules/.package-lock.json" ]]; then
        (cd "$ROOT/web" && npm ci --no-audit --no-fund)
    fi
    (cd "$ROOT/web" && npm run build)
fi

# YYYY.M.D.N, derived from git history; never edited by hand (see RULES.md).
# version.sh also decides whether the tree is dirty, so the version and the
# commit always agree.
VERSION="$("$ROOT/scripts/version.sh" "$ROOT")"
COMMIT="$(git -C "$ROOT" rev-parse --short HEAD 2>/dev/null || echo 'unknown')"
if [[ "$VERSION" == *-dirty ]]; then
    COMMIT="${COMMIT}-dirty"
fi

echo "==> Building backend -> $OUT (version: $VERSION, commit: $COMMIT)"
(cd "$ROOT" && go build -trimpath -ldflags "-s -w -X main.Commit=${COMMIT} -X main.Version=${VERSION} -X cloudvault/internal/config.Commit=${COMMIT} -X cloudvault/internal/config.Version=${VERSION}" -o "$OUT" ./cmd/cloudvault)
echo "==> Done"
