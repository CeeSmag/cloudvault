#!/usr/bin/env bash
# Run Go and/or Web test coverage with HTML reports and threshold gates.
# Usage:
#   scripts/qa-coverage.sh          # Go coverage + thresholds
#   scripts/qa-coverage.sh --web    # Web Vitest coverage + thresholds
#   scripts/qa-coverage.sh --all    # Both Go and Web
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
COV_DIR="$ROOT/coverage"
mkdir -p "$COV_DIR"

MIN_GO_TOTAL="${CLOUDVAULT_MIN_GO_COV:-66.0}"
MIN_AUTH_COV="${CLOUDVAULT_MIN_AUTH_COV:-80.0}"
MIN_API_COV="${CLOUDVAULT_MIN_API_COV:-72.0}"
MIN_STORAGE_COV="${CLOUDVAULT_MIN_STORAGE_COV:-70.0}"
MIN_CONFIG_COV="${CLOUDVAULT_MIN_CONFIG_COV:-75.0}"

run_go() {
    echo "==> Running Go test suite with atomic coverage and race detector"
    local pkgs
    # Exclude test-double packages (fakebackend) from production coverage totals.
    pkgs="$(cd "$ROOT" && go list ./cmd/... ./internal/... | grep -v '/fakebackend$')"

    # shellcheck disable=SC2086
    (cd "$ROOT" && go test -race -covermode=atomic -coverprofile="$COV_DIR/go.out" $pkgs) |
        tee "$COV_DIR/go-test.txt"

    (cd "$ROOT" && go tool cover -func="$COV_DIR/go.out") >"$COV_DIR/go-func.txt"
    (cd "$ROOT" && go tool cover -html="$COV_DIR/go.out" -o "$COV_DIR/go.html")

    local total_pct
    total_pct="$(awk '/^total:/ {gsub("%","",$3); print $3}' "$COV_DIR/go-func.txt")"
    echo ""
    echo "==> Go total statement coverage: ${total_pct}% (minimum: ${MIN_GO_TOTAL}%)"

    local fail=0
    check_threshold() {
        local label="$1" got="$2" min="$3"
        if awk -v g="$got" -v m="$min" 'BEGIN { exit !(g + 0 < m + 0) }'; then
            echo "FAIL: ${label} coverage ${got}% < minimum ${min}%" >&2
            fail=1
        else
            echo "PASS: ${label} coverage ${got}% >= ${min}%"
        fi
    }

    pkg_cov() {
        local pkg="$1"
        awk -v p="$pkg" '$2 == p {for (i=1;i<=NF;i++) if ($i=="coverage:") {gsub("%","",$(i+1)); print $(i+1); exit}}' "$COV_DIR/go-test.txt"
    }

    check_threshold "Go total" "${total_pct:-0}" "$MIN_GO_TOTAL"
    check_threshold "internal/auth" "$(pkg_cov cloudvault/internal/auth || echo 0)" "$MIN_AUTH_COV"
    check_threshold "internal/api" "$(pkg_cov cloudvault/internal/api || echo 0)" "$MIN_API_COV"
    check_threshold "internal/storage" "$(pkg_cov cloudvault/internal/storage || echo 0)" "$MIN_STORAGE_COV"
    check_threshold "internal/config" "$(pkg_cov cloudvault/internal/config || echo 0)" "$MIN_CONFIG_COV"

    echo "Reports written to: $COV_DIR/go.html and $COV_DIR/go-func.txt"
    return "$fail"
}

run_web() {
    echo "==> Running Web Vitest coverage with threshold gates"
    (cd "$ROOT/web" && npm run test:coverage)
    echo "Report written to: $COV_DIR/web/index.html"
}

case "${1:---go}" in
--go)
    run_go
    ;;
--web)
    run_web
    ;;
--all)
    run_go
    run_web
    ;;
*)
    echo "Usage: $0 [--go|--web|--all]" >&2
    exit 2
    ;;
esac
