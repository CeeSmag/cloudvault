# CloudVault QA & Developer Task Runner (`just --list`)
set shell := ["bash", "-euo", "pipefail", "-c"]

default:
    @just --list

# Check local QA toolchain and print pacman install hints for missing CLIs
check-tools:
    @echo "=== CloudVault QA Toolchain Check ==="
    @missing=(); \
    for t in go just jq shellcheck; do \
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

# Build ./cloudvault
build:
    scripts/build.sh

# Fast unit tests
test:
    go test -race ./cmd/... ./internal/...

# Coverage tests + HTML report + threshold gates
coverage:
    scripts/qa-coverage.sh

# Gherkin BDD executable specifications (godog)
bdd:
    go test -race -v -run TestFeatures ./internal/api

# Browser tests of cloudvault-web, with the web app in the folder next door and ./cloudvault
e2e web="../cloudvault-web":
    cd "{{web}}" && npm run build && export CLOUDVAULT_BIN="{{justfile_directory()}}/cloudvault" && npm run test:e2e && npm run test:bdd

# Mutation testing (gremlins)
mutate:
    scripts/qa-mutation.sh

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
    shellcheck scripts/*.sh
    @if command -v shfmt >/dev/null 2>&1; then shfmt -d -i 4 scripts/qa-*.sh; \
     elif [ "${STRICT:-0}" = "1" ]; then echo "ERROR: shfmt required in STRICT mode" >&2; exit 1; \
     else echo "SKIP: shfmt not installed (sudo pacman -S --needed shfmt)"; fi
    @if command -v actionlint >/dev/null 2>&1; then actionlint .github/workflows/*.yml; \
     elif [ "${STRICT:-0}" = "1" ]; then echo "ERROR: actionlint required in STRICT mode" >&2; exit 1; \
     else echo "SKIP: actionlint not installed (sudo pacman -S --needed actionlint)"; fi

# Security, secret, vulnerability & supply-chain audits
security:
    @if command -v govulncheck >/dev/null 2>&1; then govulncheck ./cmd/... ./internal/...; \
     else go run golang.org/x/vuln/cmd/govulncheck@latest ./cmd/... ./internal/...; fi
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
qa: lint coverage bdd metrics

# Deep release / nightly QA gate (requires cloudvault-web in the folder next door)
qa-deep: build qa e2e smoke security fuzz bench mutate load metrics
