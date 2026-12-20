#!/usr/bin/env bash
# Run mutation testing for Go (gremlins) and/or Web (Stryker).
# Usage:
#   scripts/qa-mutation.sh --go     # Go domain packages via gremlins
#   scripts/qa-mutation.sh --web    # Web stores/utils/api via Stryker
#   scripts/qa-mutation.sh --all    # Both Go and Web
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

run_go_mutation() {
    echo "==> Running Go mutation testing (gremlins)"
    local gremlins_cmd=()
    if command -v gremlins >/dev/null 2>&1; then
        gremlins_cmd=(gremlins)
    else
        echo "Note: gremlins binary not in PATH; running via go run github.com/go-gremlins/gremlins/cmd/gremlins@v0.8.0"
        gremlins_cmd=(go run github.com/go-gremlins/gremlins/cmd/gremlins@v0.8.0)
    fi

    local fail=0
    local results_dir="$COV_DIR/mutation-go"
    mkdir -p "$results_dir"
    rm -f "$results_dir"/*.json

    for pkg in "${GO_MUTATION_TARGETS[@]}"; do
        local safe_name
        safe_name="$(echo "$pkg" | tr './' '__')"
        local out_json="$results_dir/${safe_name}.json"
        echo "--- Mutating $pkg ---"
        if ! (cd "$ROOT" && "${gremlins_cmd[@]}" unleash -o "$out_json" "$pkg"); then
            fail=1
        fi
    done

    if command -v jq >/dev/null 2>&1; then
        jq -s '.' "$results_dir"/*.json >"$COV_DIR/mutation-go.json"
        echo "Combined Go mutation report written to $COV_DIR/mutation-go.json"
    fi
    return "$fail"
}

run_web_mutation() {
    echo "==> Running Web mutation testing (Stryker + Vitest)"
    (cd "$ROOT/web" && npm run test:mutate)
    echo "Web mutation report written to $ROOT/web/reports/mutation/index.html"
}

case "${1:---all}" in
--go)
    run_go_mutation
    ;;
--web)
    run_web_mutation
    ;;
--all)
    run_go_mutation
    run_web_mutation
    ;;
*)
    echo "Usage: $0 [--go|--web|--all]" >&2
    exit 2
    ;;
esac
