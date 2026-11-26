#!/usr/bin/env bash
# Aggregates codebase, coverage, mutation, bundle, security, and load metrics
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
WEB_PROD_LOC=0
WEB_TEST_LOC=0

if command -v tokei >/dev/null 2>&1; then
    tokei --output json --exclude web/node_modules --exclude cmd/cloudvault/ui/dist --exclude coverage --exclude web/reports "$ROOT" >"$COV_DIR/tokei.json"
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
WEB_PROD_LOC="$(find "$ROOT/web/src" -type f \( -name '*.ts' -o -name '*.vue' \) ! -name '*.test.ts' ! -path '*/test/*' | count_lines)"
WEB_TEST_LOC="$(find "$ROOT/web/src" "$ROOT/web/e2e" -type f \( -name '*.test.ts' -o -name '*.spec.ts' -o -name '*.steps.ts' -o -name '*.feature' \) | count_lines)"
GO_FEATURE_COUNT="$(find "$ROOT/internal" -name '*.feature' | wc -l)"
WEB_FEATURE_COUNT="$(find "$ROOT/web/e2e" -name '*.feature' | wc -l)"

TEST_RATIO="$(awk -v t="$((GO_TEST_LOC + WEB_TEST_LOC))" -v p="$((GO_PROD_LOC + WEB_PROD_LOC))" 'BEGIN { if (p==0) print "0.00"; else printf "%.2f", t/p }')"

# 2. Go Coverage
GO_COV="n/a"
if [ -f "$COV_DIR/go-func.txt" ]; then
    GO_COV="$(awk '/^total:/ {gsub("%","",$3); print $3}' "$COV_DIR/go-func.txt")"
fi

# 3. Web Coverage
WEB_LINES="n/a"
WEB_BRANCHES="n/a"
WEB_FUNCS="n/a"
if [ -f "$COV_DIR/web/coverage-summary.json" ] && command -v jq >/dev/null 2>&1; then
    WEB_LINES="$(jq -r '.total.lines.pct // "n/a"' "$COV_DIR/web/coverage-summary.json")"
    WEB_BRANCHES="$(jq -r '.total.branches.pct // "n/a"' "$COV_DIR/web/coverage-summary.json")"
    WEB_FUNCS="$(jq -r '.total.functions.pct // "n/a"' "$COV_DIR/web/coverage-summary.json")"
fi

# 4. Mutation Scores (when reports exist)
WEB_MUTATION="not run"
if [ -f "$ROOT/web/reports/mutation/mutation.json" ] && command -v jq >/dev/null 2>&1; then
    WEB_MUTATION="$(jq -r '
        ([.files[].mutants[]] | length) as $tot |
        ([.files[].mutants[] | select(.status=="Killed" or .status=="Timeout")] | length) as $killed |
        ([.files[].mutants[] | select(.status=="Ignored" or .status=="CompileError")] | length) as $ignored |
        (($tot - $ignored)) as $denom |
        if $denom > 0 then (($killed * 1000 / $denom | round) / 10 | tostring) + "%" else "n/a" end
    ' "$ROOT/web/reports/mutation/mutation.json")"
fi

GO_MUTATION="not run"
if [ -f "$COV_DIR/mutation-go.json" ] && command -v jq >/dev/null 2>&1; then
    GO_MUTATION="$(jq -r '
        if length > 0 then
            (([.[].test_efficacy // 0] | add) / length * 10 | round / 10 | tostring) + "%"
        else "n/a" end
    ' "$COV_DIR/mutation-go.json" 2>/dev/null || echo "available")"
fi

# 5. Bundle Stats
BUNDLE_TOTAL_MB="n/a"
BUNDLE_JS_GZ_KB="n/a"
BUNDLE_CSS_GZ_KB="n/a"
if [ -f "$COV_DIR/bundle-stats.json" ] && command -v jq >/dev/null 2>&1; then
    BUNDLE_TOTAL_MB="$(jq -r '.total_dist_mb // "n/a"' "$COV_DIR/bundle-stats.json")"
    BUNDLE_JS_GZ_KB="$(jq -r '.entry_js_gzip_kb // "n/a"' "$COV_DIR/bundle-stats.json")"
    BUNDLE_CSS_GZ_KB="$(jq -r '.css_gzip_kb // "n/a"' "$COV_DIR/bundle-stats.json")"
fi

# 6. Load Test Summary
LOAD_SUMMARY="not run"
if [ -f "$COV_DIR/load-report.json" ] && command -v jq >/dev/null 2>&1; then
    LOAD_SUMMARY="$(jq -r '"ping " + (.ping.rps|round|tostring) + " rps (p95 " + ((.ping.p95_sec*1000)|round|tostring) + "ms), list " + (.list.rps|round|tostring) + " rps (p95 " + ((.list.p95_sec*1000)|round|tostring) + "ms)"' "$COV_DIR/load-report.json")"
fi

# 7. Write JSON metrics
if command -v jq >/dev/null 2>&1; then
    jq -n \
        --arg generated_at "$GENERATED_AT" \
        --arg commit "$GIT_SHA" \
        --argjson go_prod_loc "$GO_PROD_LOC" \
        --argjson go_test_loc "$GO_TEST_LOC" \
        --argjson web_prod_loc "$WEB_PROD_LOC" \
        --argjson web_test_loc "$WEB_TEST_LOC" \
        --arg test_ratio "$TEST_RATIO" \
        --argjson go_features "$GO_FEATURE_COUNT" \
        --argjson web_features "$WEB_FEATURE_COUNT" \
        --arg go_coverage_pct "$GO_COV" \
        --arg web_lines_pct "$WEB_LINES" \
        --arg web_branches_pct "$WEB_BRANCHES" \
        --arg web_functions_pct "$WEB_FUNCS" \
        --arg go_mutation "$GO_MUTATION" \
        --arg web_mutation "$WEB_MUTATION" \
        --arg bundle_dist_mb "$BUNDLE_TOTAL_MB" \
        --arg bundle_js_gzip_kb "$BUNDLE_JS_GZ_KB" \
        --arg bundle_css_gzip_kb "$BUNDLE_CSS_GZ_KB" \
        --arg load_summary "$LOAD_SUMMARY" \
        '{
            generated_at: $generated_at,
            commit: $commit,
            codebase: {
                go_prod_loc: $go_prod_loc,
                go_test_loc: $go_test_loc,
                web_prod_loc: $web_prod_loc,
                web_test_loc: $web_test_loc,
                test_to_code_ratio: ($test_ratio | tonumber),
                gherkin_feature_files: { go: $go_features, web: $web_features }
            },
            coverage: {
                go_statements_pct: $go_coverage_pct,
                web_lines_pct: $web_lines_pct,
                web_branches_pct: $web_branches_pct,
                web_functions_pct: $web_functions_pct
            },
            mutation: { go: $go_mutation, web: $web_mutation },
            bundle: { dist_mb: $bundle_dist_mb, entry_js_gzip_kb: $bundle_js_gzip_kb, css_gzip_kb: $bundle_css_gzip_kb },
            load: $load_summary
        }' >"$COV_DIR/qa-metrics.json"
fi

# 8. Write Markdown Scorecard
cat >"$COV_DIR/qa-report.md" <<EOF
# CloudVault Quality Scorecard

- **Generated**: \`${GENERATED_AT}\`
- **Commit**: \`${GIT_SHA}\`

## Codebase & Test Density

| Metric | Go Backend | Web Frontend | Combined |
| --- | ---: | ---: | ---: |
| Production Lines | ${GO_PROD_LOC} | ${WEB_PROD_LOC} | $((GO_PROD_LOC + WEB_PROD_LOC)) |
| Test & Spec Lines | ${GO_TEST_LOC} | ${WEB_TEST_LOC} | $((GO_TEST_LOC + WEB_TEST_LOC)) |
| Gherkin Feature Files | ${GO_FEATURE_COUNT} | ${WEB_FEATURE_COUNT} | $((GO_FEATURE_COUNT + WEB_FEATURE_COUNT)) |
| **Test-to-Code Ratio** | — | — | **${TEST_RATIO}x** |

## Coverage & Mutation Strength

| Layer | Metric | Result |
| --- | --- | ---: |
| Go Backend | Statement Coverage | ${GO_COV}% |
| Web Frontend | Line Coverage | ${WEB_LINES}% |
| Web Frontend | Branch Coverage | ${WEB_BRANCHES}% |
| Web Frontend | Function Coverage | ${WEB_FUNCS}% |
| Go Mutation (\`gremlins\`) | Test Efficacy | ${GO_MUTATION} |
| Web Mutation (\`Stryker\`) | Mutation Score | ${WEB_MUTATION} |

## Bundle & Performance

| Metric | Value |
| --- | --- |
| Production Dist Size | ${BUNDLE_TOTAL_MB} MB |
| Entry JS (gzip) | ${BUNDLE_JS_GZ_KB} KB |
| Total CSS (gzip) | ${BUNDLE_CSS_GZ_KB} KB |
| HTTP Load (\`oha\`) | ${LOAD_SUMMARY} |
EOF

cat "$COV_DIR/qa-report.md"
echo ""
echo "Scorecard saved to $COV_DIR/qa-report.md and $COV_DIR/qa-metrics.json"
