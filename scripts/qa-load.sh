#!/usr/bin/env bash
# Isolated HTTP load & latency budget test against ./cloudvault using oha.
# Uses a throwaway HOME and port (never 8080 or real user config).
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
BIN="${CLOUDVAULT_BIN:-$ROOT/cloudvault}"
PORT="${CLOUDVAULT_LOAD_PORT:-8798}"
PASSWORD="test-password"
CONCURRENCY="${CLOUDVAULT_LOAD_CONCURRENCY:-16}"
DURATION="${CLOUDVAULT_LOAD_DURATION:-5s}"
MAX_P95_SEC="${CLOUDVAULT_LOAD_MAX_P95_SEC:-0.25}"
COV_DIR="$ROOT/coverage"
mkdir -p "$COV_DIR"

if ! command -v oha >/dev/null 2>&1; then
    echo "ERROR: 'oha' is not installed. Install it on Arch/CachyOS with: sudo pacman -S --needed oha" >&2
    exit 1
fi
if [ ! -x "$BIN" ]; then
    echo "ERROR: Binary not found at $BIN. Run scripts/build.sh first." >&2
    exit 1
fi

TMP_HOME="$(mktemp -d)"
TEST_DIR="$TMP_HOME/storage"
mkdir -p "$TEST_DIR"

cleanup() {
    if [ -n "${SERVER_PID:-}" ]; then
        kill "$SERVER_PID" 2>/dev/null || true
        wait "$SERVER_PID" 2>/dev/null || true
    fi
    rm -rf "$TMP_HOME"
}
trap cleanup EXIT

# Nothing of a CloudVault that runs here may be reached: neither its settings nor its control socket.
env -u XDG_CONFIG_HOME -u XDG_DATA_HOME -u XDG_STATE_HOME -u XDG_CACHE_HOME \
    HOME="$TMP_HOME" XDG_RUNTIME_DIR="$TMP_HOME" "$BIN" --no-install --password "$PASSWORD" --addr "127.0.0.1:$PORT" --dir "$TEST_DIR" --trash-dir "$TEST_DIR/.trash" --disk-reserve 500MB >/dev/null 2>&1 &
SERVER_PID=$!

BASE_URL="http://127.0.0.1:$PORT"
READY=0
for _ in $(seq 1 30); do
    if curl -sf "$BASE_URL/api/ping" >/dev/null 2>&1; then
        READY=1
        break
    fi
    sleep 0.2
done
if [ "$READY" -ne 1 ]; then
    echo "ERROR: Server did not become ready at $BASE_URL/api/ping" >&2
    exit 1
fi

TOKEN="$(curl -sf -X POST -H "Content-Type: application/json" -d "{\"password\":\"$PASSWORD\"}" "$BASE_URL/api/login" | jq -r '.token')"
if [ -z "$TOKEN" ] || [ "$TOKEN" = "null" ]; then
    echo "ERROR: Failed to authenticate load test client" >&2
    exit 1
fi

# Seed 40 files for realistic listing & streaming benchmarks
for i in $(seq 1 40); do
    printf 'cloudvault load test payload %02d\n' "$i" >"$TEST_DIR/load-${i}.txt"
done

run_probe() {
    local name="$1" url="$2" auth_mode="$3"
    local out="$COV_DIR/load-${name}.json"
    echo "==> Load test [$name]: $CONCURRENCY workers for $DURATION -> $url"
    if [ "$auth_mode" = "auth" ]; then
        oha --no-tui -c "$CONCURRENCY" -z "$DURATION" --output-format json -H "Authorization: Bearer $TOKEN" "$url" >"$out"
    else
        oha --no-tui -c "$CONCURRENCY" -z "$DURATION" --output-format json "$url" >"$out"
    fi

    local rps p95 ok_count total_count err_count
    rps="$(jq -r '.summary.requestsPerSec // 0' "$out")"
    p95="$(jq -r '.latencyPercentiles.p95 // 0' "$out")"
    ok_count="$(jq -r '.statusCodeDistribution["200"] // 0' "$out")"
    total_count="$(jq -r '(.statusCodeDistribution | to_entries | map(.value) | add) // 0' "$out")"
    err_count=$((total_count - ok_count))

    printf "    RPS: %.1f | p95: %.4fs (budget <= %ss) | 200 OK: %d/%d\n" "$rps" "$p95" "$MAX_P95_SEC" "$ok_count" "$total_count"
    if [ "$err_count" -ne 0 ] || [ "$total_count" -eq 0 ]; then
        echo "FAIL: [$name] had $err_count non-200 responses (total=$total_count)" >&2
        return 1
    fi
    if awk -v p="$p95" -v max="$MAX_P95_SEC" 'BEGIN { exit !(p + 0 > max + 0) }'; then
        echo "FAIL: [$name] p95 latency ${p95}s exceeded budget ${MAX_P95_SEC}s" >&2
        return 1
    fi
}

run_probe "ping" "$BASE_URL/api/ping" "public"
run_probe "list" "$BASE_URL/api/fs/list?path=/" "auth"
run_probe "raw" "$BASE_URL/api/fs/raw?path=/load-1.txt" "auth"

jq -n \
    --slurpfile ping "$COV_DIR/load-ping.json" \
    --slurpfile list "$COV_DIR/load-list.json" \
    --slurpfile raw "$COV_DIR/load-raw.json" \
    '{
        ping: { rps: $ping[0].summary.requestsPerSec, p95_sec: $ping[0].latencyPercentiles.p95 },
        list: { rps: $list[0].summary.requestsPerSec, p95_sec: $list[0].latencyPercentiles.p95 },
        raw:  { rps: $raw[0].summary.requestsPerSec,  p95_sec: $raw[0].latencyPercentiles.p95 }
    }' >"$COV_DIR/load-report.json"

echo "==> Load test summary written to $COV_DIR/load-report.json"
