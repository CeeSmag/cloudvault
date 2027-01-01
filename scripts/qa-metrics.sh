#!/usr/bin/env bash
# Aggregates codebase, coverage, mutation, and load metrics
# into coverage/qa-metrics.json and coverage/qa-report.md.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
COV_DIR="$ROOT/coverage"
mkdir -p "$COV_DIR"

GENERATED_AT="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
GIT_SHA="$(git -C "$ROOT" rev-parse --short HEAD 2>/dev/null || echo unknown)"

# 1. Codebase LOC & Test-to-Code ratio (tokei if installed, else wc fallback)
GO_PROD_LOC=0
GO_TEST_LOC=0

if command -v tokei >/dev/null 2>&1; then
    tokei --output json --exclude coverage "$ROOT" >"$COV_DIR/tokei.json"
fi

count_lines() {
    local sum=0
    while IFS= read -r f; do
        [ -f "$f" ] || continue
        local n
        n="$(wc -l <"$f")"
        sum=$((sum + n))
    done
    echo "$sum"
}

GO_PROD_LOC="$(find "$ROOT/cmd" "$ROOT/internal" -name '*.go' ! -name '*_test.go' | count_lines)"
GO_TEST_LOC="$(find "$ROOT/cmd" "$ROOT/internal" -name '*_test.go' | count_lines)"
GO_FEATURE_COUNT="$(find "$ROOT/internal" -name '*.feature' | wc -l)"

TEST_RATIO="$(awk -v t="$GO_TEST_LOC" -v p="$GO_PROD_LOC" 'BEGIN { if (p==0) print "0.00"; else printf "%.2f", t/p }')"

# 2. Go Coverage
GO_COV="n/a"
if [ -f "$COV_DIR/go-func.txt" ]; then
    GO_COV="$(awk '/^total:/ {gsub("%","",$3); print $3}' "$COV_DIR/go-func.txt")"
fi

# 3. Mutation Score (when a report exists)
GO_MUTATION="not run"
if [ -f "$COV_DIR/mutation-go.json" ] && command -v jq >/dev/null 2>&1; then
    GO_MUTATION="$(jq -r '
        if length > 0 then
            (([.[].test_efficacy // 0] | add) / length * 10 | round / 10 | tostring) + "%"
        else "n/a" end
    ' "$COV_DIR/mutation-go.json" 2>/dev/null || echo "available")"
fi

# 4. Load Test Summary
LOAD_SUMMARY="not run"
if [ -f "$COV_DIR/load-report.json" ] && command -v jq >/dev/null 2>&1; then
    LOAD_SUMMARY="$(jq -r '"ping " + (.ping.rps|round|tostring) + " rps (p95 " + ((.ping.p95_sec*1000)|round|tostring) + "ms), list " + (.list.rps|round|tostring) + " rps (p95 " + ((.list.p95_sec*1000)|round|tostring) + "ms)"' "$COV_DIR/load-report.json")"
fi

# 5. Write JSON metrics
if command -v jq >/dev/null 2>&1; then
    jq -n \
        --arg generated_at "$GENERATED_AT" \
        --arg commit "$GIT_SHA" \
        --argjson go_prod_loc "$GO_PROD_LOC" \
        --argjson go_test_loc "$GO_TEST_LOC" \
        --arg test_ratio "$TEST_RATIO" \
        --argjson go_features "$GO_FEATURE_COUNT" \
        --arg go_coverage_pct "$GO_COV" \
        --arg go_mutation "$GO_MUTATION" \
        --arg load_summary "$LOAD_SUMMARY" \
        '{
            generated_at: $generated_at,
            commit: $commit,
            codebase: {
                go_prod_loc: $go_prod_loc,
                go_test_loc: $go_test_loc,
                test_to_code_ratio: ($test_ratio | tonumber),
                gherkin_feature_files: $go_features
            },
            coverage: { go_statements_pct: $go_coverage_pct },
            mutation: { go: $go_mutation },
            load: $load_summary
        }' >"$COV_DIR/qa-metrics.json"
fi

# 6. Write Markdown Scorecard
cat >"$COV_DIR/qa-report.md" <<EOF
# CloudVault Quality Scorecard

- **Generated**: \`${GENERATED_AT}\`
- **Commit**: \`${GIT_SHA}\`

| Metric | Result |
| --- | ---: |
| Production Lines | ${GO_PROD_LOC} |
| Test Lines | ${GO_TEST_LOC} (${TEST_RATIO}x) |
| Gherkin Feature Files | ${GO_FEATURE_COUNT} |
| Statement Coverage | ${GO_COV}% |
| Mutation Test Efficacy (\`gremlins\`) | ${GO_MUTATION} |
| HTTP Load (\`oha\`) | ${LOAD_SUMMARY} |
EOF

cat "$COV_DIR/qa-report.md"
echo ""
echo "Scorecard saved to $COV_DIR/qa-report.md and $COV_DIR/qa-metrics.json"
