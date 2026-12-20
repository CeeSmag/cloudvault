# CloudVault QA & Developer Task Runner (`just --list`)
set shell := ["bash", "-euo", "pipefail", "-c"]

default:
    @just --list

# Check local QA toolchain and print pacman install hints for missing CLIs
check-tools:
    @echo "=== CloudVault QA Toolchain Check ==="
    @missing=(); \
    for t in go node npm just jq shellcheck; do \
        if command -v "$t" >/dev/null 2>&1; then printf "  [OK]      %-16s %s\n" "$t" "$(command -v "$t")"; \
        else printf "  [MISSING] %-16s (required)\n" "$t"; missing+=("$t"); fi; \
    done; \
    for t in golangci-lint staticcheck govulncheck gitleaks trivy actionlint shfmt tokei oha hyperfine; do \
        if command -v "$t" >/dev/null 2>&1; then printf "  [OK]      %-16s %s\n" "$t" "$(command -v "$t")"; \
        else printf "  [MISSING] %-16s (pacman)\n" "$t"; missing+=("$t"); fi; \
    done; \
    if [ ${#missing[@]} -gt 0 ]; then \
        echo ""; \
        echo "Install missing Arch/CachyOS packages with:"; \
        echo "  sudo pacman -S --needed ${missing[*]}"; \
    fi

# Build web UI + Go binary
build:
    scripts/build.sh

# Fast unit tests (Go + Web)
test: test-go test-web

test-go:
    go test -race ./cmd/... ./internal/...

test-web:
    cd web && npm test

# Coverage tests + HTML reports + threshold gates (Go + Web)
coverage:
    scripts/qa-coverage.sh --all

coverage-go:
    scripts/qa-coverage.sh --go

coverage-web:
    scripts/qa-coverage.sh --web

# Gherkin BDD executable specifications (Go godog + Web playwright-bdd)
bdd: bdd-go bdd-web

bdd-go:
    go test -race -v -run TestFeatures ./internal/api

bdd-web:
    cd web && npm run test:bdd

# Web Playwright E2E + WCAG 2.1 AA accessibility checks
e2e:
    cd web && npm run test:e2e

a11y:
    cd web && npm run test:a11y

# Mutation testing (Go gremlins + Web Stryker)
mutate:
    scripts/qa-mutation.sh --all

mutate-go:
    scripts/qa-mutation.sh --go

mutate-web:
    scripts/qa-mutation.sh --web

# Go fuzzing smoke pass across all fuzz targets
fuzz duration="10s":
    go test -fuzz=FuzzSafePathAndRootRelPath -fuzztime={{duration}} ./internal/storage
    go test -fuzz=FuzzCheckSessionToken -fuzztime={{duration}} ./internal/auth
    go test -fuzz=FuzzParseSizeMBAndListenAddr -fuzztime={{duration}} ./internal/config

# Go micro-benchmarks
bench time="250ms":
    go test -run='^$' -bench=. -benchmem -benchtime={{time}} ./internal/auth ./internal/storage ./internal/api

# Isolated HTTP load & latency budget test (oha)
load:
    scripts/qa-load.sh

# End-to-end HTTP smoke test against ./cloudvault
smoke:
    HOME="$(mktemp -d)" scripts/smoke-test.sh

# Static analysis, formatting, dashboard rules, shell & CI linting
lint:
    test -z "$(gofmt -l cmd internal)"
    go vet ./cmd/... ./internal/...
    go tool dashygotui check internal/dashboard
    @if command -v staticcheck >/dev/null 2>&1; then staticcheck ./cmd/... ./internal/...; \
     else go run honnef.co/go/tools/cmd/staticcheck@latest ./cmd/... ./internal/...; fi
    @if command -v golangci-lint >/dev/null 2>&1; then golangci-lint run; \
     elif [ "${STRICT:-0}" = "1" ]; then echo "ERROR: golangci-lint required in STRICT mode" >&2; exit 1; \
     else echo "SKIP: golangci-lint not installed (sudo pacman -S --needed golangci-lint)"; fi
    shellcheck scripts/*.sh web/e2e/serve.sh
    @if command -v shfmt >/dev/null 2>&1; then shfmt -d -i 4 scripts/qa-*.sh; \
     elif [ "${STRICT:-0}" = "1" ]; then echo "ERROR: shfmt required in STRICT mode" >&2; exit 1; \
     else echo "SKIP: shfmt not installed (sudo pacman -S --needed shfmt)"; fi
    @if command -v actionlint >/dev/null 2>&1; then actionlint .github/workflows/*.yml; \
     elif [ "${STRICT:-0}" = "1" ]; then echo "ERROR: actionlint required in STRICT mode" >&2; exit 1; \
     else echo "SKIP: actionlint not installed (sudo pacman -S --needed actionlint)"; fi
    cd web && npm run lint && npm run type-check

# Security, secret, vulnerability & supply-chain audits
security:
    @if command -v govulncheck >/dev/null 2>&1; then govulncheck ./cmd/... ./internal/...; \
     else go run golang.org/x/vuln/cmd/govulncheck@latest ./cmd/... ./internal/...; fi
    cd web && npm audit --omit=dev --audit-level=high
    @if command -v gitleaks >/dev/null 2>&1; then gitleaks detect --source . --no-git --config .gitleaks.toml; \
     elif [ "${STRICT:-0}" = "1" ]; then echo "ERROR: gitleaks required in STRICT mode" >&2; exit 1; \
     else echo "SKIP: gitleaks not installed (sudo pacman -S --needed gitleaks)"; fi
    @if command -v trivy >/dev/null 2>&1; then trivy fs --scanners vuln,secret,misconfig --severity HIGH,CRITICAL .; \
     elif [ "${STRICT:-0}" = "1" ]; then echo "ERROR: trivy required in STRICT mode" >&2; exit 1; \
     else echo "SKIP: trivy not installed (sudo pacman -S --needed trivy)"; fi

# Generate unified Quality Metrics Scorecard (Markdown + JSON)
metrics:
    scripts/qa-metrics.sh

# Fast developer / pre-push QA gate
qa: lint coverage bdd-go
    cd web && npm run build && npm run check:bundle
    just metrics

# Deep release / nightly QA gate (requires built ./cloudvault)
qa-deep: build qa e2e bdd-web a11y smoke security fuzz bench mutate load metrics
