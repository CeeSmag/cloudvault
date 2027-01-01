#!/usr/bin/env bash
# Build the CloudVault binary.
#
# The binary is written to <repo>/cloudvault (installed copy lives at
# ~/.local/lib/cloudvault/cloudvault; ~/.local/bin/cloudvault links here).
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
OUT="${CLOUDVAULT_OUT:-$ROOT/cloudvault}"

# YYYY.M.D.N, derived from git history; never edited by hand (see RULES.md).
# version.sh also decides whether the tree is dirty, so the version and the
# commit always agree.
VERSION="$("$ROOT/scripts/version.sh" "$ROOT")"
COMMIT="$(git -C "$ROOT" rev-parse --short HEAD 2>/dev/null || echo 'unknown')"
if [[ "$VERSION" == *-dirty ]]; then
    COMMIT="${COMMIT}-dirty"
fi

echo "==> Building $OUT (version: $VERSION, commit: $COMMIT)"
(cd "$ROOT" && go build -trimpath -ldflags "-s -w -X main.Commit=${COMMIT} -X main.Version=${VERSION} -X cloudvault/internal/config.Commit=${COMMIT} -X cloudvault/internal/config.Version=${VERSION}" -o "$OUT" ./cmd/cloudvault)
echo "==> Done"
