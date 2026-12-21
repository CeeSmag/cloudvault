#!/usr/bin/env bash
# Run mutation testing for Go (gremlins) and/or Web (Stryker).
# Usage:
#   scripts/qa-mutation.sh --go [pkg...]   # Go domain packages via gremlins
#   scripts/qa-mutation.sh --web           # Web stores/api/composables via Stryker
#   scripts/qa-mutation.sh --all           # Both Go and Web
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
COV_DIR="$ROOT/coverage"
mkdir -p "$COV_DIR"

GO_MUTATION_TARGETS=(
    "./internal/auth"
    "./internal/config"
    "./internal/fsatomic"
    "./internal/storage/junk"
    "./internal/logbuf"
    "./internal/dashboard/store"
    "./internal/api/localapi"
    "./internal/idempotency"
    "./internal/storage/journal"
    "./internal/tray"
    "./internal/system"
    "./internal/api"
    "./internal/storage"
)

resolve_gremlins_bin() {
    if command -v gremlins >/dev/null 2>&1; then
        command -v gremlins
        return 0
    fi
    local tool_dir="$1"
    echo "Note: gremlins binary not in PATH; installing github.com/go-gremlins/gremlins/cmd/gremlins@v0.8.0" >&2
    GOBIN="$tool_dir" go install github.com/go-gremlins/gremlins/cmd/gremlins@v0.8.0
    echo "$tool_dir/gremlins"
}

MUTATION_TOOL_DIR=""
MUTATION_PKG_TMP=""

cleanup_mutation_tmp() {
    if [ -n "$MUTATION_TOOL_DIR" ]; then
        rm -rf "$MUTATION_TOOL_DIR"
    fi
    if [ -n "$MUTATION_PKG_TMP" ]; then
        rm -rf "$MUTATION_PKG_TMP"
    fi
}
trap cleanup_mutation_tmp EXIT

run_go_mutation() {
    echo "==> Running Go mutation testing (gremlins)"
    local targets=("$@")
    if [ ${#targets[@]} -eq 0 ]; then
        targets=("${GO_MUTATION_TARGETS[@]}")
    fi

    MUTATION_TOOL_DIR="$(mktemp -d)"
    local gremlins_bin
    gremlins_bin="$(resolve_gremlins_bin "$MUTATION_TOOL_DIR")"

    local map_workers="${CLOUDVAULT_MUTATION_MAP_WORKERS:-2}"
    local fail=0
    local results_dir="$COV_DIR/mutation-go"
    mkdir -p "$results_dir"
    rm -f "$results_dir"/*.json

    for pkg in "${targets[@]}"; do
        local safe_name
        safe_name="$(echo "$pkg" | tr './' '__')"
        local out_json="$results_dir/${safe_name}.json"
        MUTATION_PKG_TMP="$(mktemp -d)"
        echo "--- Mutating $pkg ---"
        if ! (cd "$ROOT" && TMPDIR="$MUTATION_PKG_TMP" "$gremlins_bin" unleash --test-selection --map-workers "$map_workers" -o "$out_json" "$pkg"); then
            fail=1
        fi
        rm -rf "$MUTATION_PKG_TMP"
        MUTATION_PKG_TMP=""
        # Each mutant writes unique build-cache entries that are never reused
        # across packages; reclaim GOCACHE between packages in CI or when asked.
        if [ "${CI:-}" = "true" ] || [ "${CLOUDVAULT_MUTATION_CLEAN_CACHE:-0}" = "1" ]; then
            go clean -cache || true
        fi
    done

    if command -v jq >/dev/null 2>&1; then
        shopt -s nullglob
        local json_files=("$results_dir"/*.json)
        shopt -u nullglob
        if [ ${#json_files[@]} -gt 0 ]; then
            jq -s '.' "${json_files[@]}" >"$COV_DIR/mutation-go.json"
            echo "Combined Go mutation report written to $COV_DIR/mutation-go.json"
        fi
    fi
    return "$fail"
}

run_web_mutation() {
    echo "==> Running Web mutation testing (Stryker + Vitest)"
    (cd "$ROOT/web" && npm run test:mutate)
    echo "Web mutation report written to $ROOT/web/reports/mutation/index.html"
}

mode="${1:---all}"
if [ $# -gt 0 ]; then
    shift
fi

case "$mode" in
--go)
    run_go_mutation "$@"
    ;;
--web)
    run_web_mutation
    ;;
--all)
    run_go_mutation "$@"
    run_web_mutation
    ;;
*)
    echo "Usage: $0 [--go [pkg...]|--web|--all]" >&2
    exit 2
    ;;
esac
