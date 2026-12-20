# CloudVault Quality Assurance (QA) Procedures & Metrics Handbook

This handbook defines the mandatory QA procedures, testing pyramid, defect triage standards, quality metrics, and release sign-off workflow for CloudVault. It complements [RULES.md](../RULES.md) and [HANDOFF.md](../HANDOFF.md).

---

## 1. Test Pyramid & Quality Layers

Every layer targets a specific failure class and has a single runnable command via [justfile](../justfile):

| Layer | Technology | Scope | When It Runs | Command |
| --- | --- | --- | --- | --- |
| **Static & Rules** | `gofmt`, `go vet`, `staticcheck`, `golangci-lint`, `dashygotui check`, `eslint`, `vue-tsc`, `shellcheck`, `shfmt`, `actionlint` | Correctness, complexity, security idioms, dashboard architecture, CI/script hygiene | Every commit & PR | `just lint` |
| **Unit Tests** | `go test -race`, Vitest + `@vue/test-utils` | Pure domain logic, auth, storage, config, API handlers, Pinia stores, Vue components | Every commit & PR | `just test` |
| **Coverage Gates** | `go tool cover` (atomic), `@vitest/coverage-v8` | Statement/line/branch/function floors with HTML drill-down | Every commit & PR | `just coverage` |
| **Property-Based Tests** | Go `rapid` (state machine), TS `fast-check` | Invariants across randomized operation sequences & arbitrary inputs | Every commit & PR | `just test` |
| **Gherkin BDD Specs** | Go `cucumber/godog`, Web `playwright-bdd` | Human-readable acceptance contracts for API & Web UI | Every commit & PR | `just bdd` |
| **E2E & Accessibility** | Playwright (PC, Android, iPhone) + `@axe-core/playwright` | Real-binary browser flows & WCAG 2.1 Level A/AA compliance | PR & pre-release | `just e2e && just a11y` |
| **Smoke & Bundle Guard** | `scripts/smoke-test.sh`, `web/scripts/check-bundle.mjs` | End-to-end HTTP lifecycle, host-leak scanning, JS/CSS/dist size budgets | Every commit & PR | `just smoke` |
| **Security & Supply Chain** | `govulncheck`, `npm audit`, `gitleaks`, `trivy` | CVEs, committed secrets/tailnet leaks, misconfigurations | PR (fast) & nightly (full) | `just security` |
| **Fuzz Testing** | Go native `testing.F` | Path sandboxing, token parsing, size/address parsing against adversarial inputs | Seed corpus on PR; timed fuzz nightly | `just fuzz` |
| **Mutation Testing** | Go `gremlins`, Web `Stryker` | Verifies test assertion strength by injecting faults | Nightly & pre-release | `just mutate` |
| **Benchmarks & Load** | Go `Benchmark*`, `oha`, `hyperfine` | Allocation/latency regressions & concurrent HTTP p95 budgets | Nightly & pre-release | `just bench && just load` |

---

## 2. Test Safety Invariants (Mandatory)

Per [RULES.md §6](../RULES.md), **no automated or manual QA procedure may ever touch live user state**:
- Never read or write `~/.config/couldvault-config.json`, `~/.config/cloudvault-tsnet`, `/etc`, `/usr/local/bin`, or the running `cloudvault` systemd service.
- Always isolate binary runs (`smoke-test.sh`, `qa-load.sh`, Playwright `e2e/serve.sh`, manual QA) with `HOME=$(mktemp -d)` and throwaway high ports (`8765`, `8792`, `8798`, `8799` — **never** `8080`).
- Never commit real hostnames, tailnet domains, emails, private IPs, or passwords. Use `192.0.2.x`, `example.ts.net`, `cloudvault-host`, `user@example.com`, and `test-password`.

---

## 3. Standard QA Procedures

### 3.1 Pre-Commit / Pre-Push Developer Gate
Before pushing commits to `main`:
1. Run `just qa` (runs linters, `dashygotui check`, Go + Web coverage with thresholds, Go Gherkin BDD, production web build, bundle leak & size budget check, and refreshes the scorecard).
2. If you changed web UI views, routing, or API interactions, build the binary (`scripts/build.sh`) and run `just e2e`, `just bdd-web`, and `just a11y`.
3. Verify `git status` and `git diff` contain no temporary artifacts, debug logs, or real host details.

### 3.2 Release Sign-Off Procedure
Before installing a new build to `~/.local/lib/cloudvault/cloudvault` or announcing a contract/user-facing release:
1. **Commit first** on `main` (Conventional Commit) so `scripts/version.sh` produces a clean `YYYY.M.D.N` stamp without `-dirty`.
2. **Build clean**: run `scripts/build.sh` and confirm `./cloudvault --version` matches the committed SHA.
3. **Run full deep gate**: execute `just qa-deep` (unit, coverage, Go + Web Gherkin BDD, Playwright E2E, a11y, smoke, security, fuzzing, benchmarks, mutation testing, `oha` load test, and `scripts/qa-metrics.sh`).
4. **Safari / WebKit check (when system libs available)**: run `CLOUDVAULT_E2E_WEBKIT=1 npm run test:e2e` inside `web/`.
5. **VaultDrive contract check**: verify `internal/api/ping_features_test.go`, `docs/client-api.md`, `HANDOFF.md`, and `CHANGELOG.md` are all in sync if any API behavior or feature flag changed.
6. **Self-repair & live service verification**: after copying the new binary or launching the dashboard, confirm `/api/ping` reports the new `version` and `commit`, and check `/api/system/health` returns `HEALTHY`.

### 3.3 Flaky Test & Regression Protocol
- A test that fails intermittently is treated as a **defect**, never ignored with blind retries.
- Reproduce locally with `go test -race -count=20 -run TestName ./pkg` or `npx playwright test --repeat-each=10`.
- Root-cause timing races (replace fixed sleeps with explicit waits/channels/polling assertions) before re-enabling.
- Every production bug fix **must** add a regression test (unit, Gherkin scenario, or fuzz seed) that fails before the fix and passes after.

---

## 4. Defect Severity & Triage Matrix

| Severity | Definition | Examples | Release Policy |
| --- | --- | --- | --- |
| **P0 — Critical** | Data loss, silent corruption, auth bypass, path traversal escape, host/secret leak | `os.Root` escape, broken `safe-replace`, unauthenticated `/api/fs/*`, leaked host path or password | **Block immediately**; fix + regression test + fuzz/BDD guard required |
| **P1 — High** | Core user/sync flow broken, race condition, memory/FD leak, CVE in dependency | Upload resume corruption, change-feed missed event, `-race` failure, `govulncheck` hit | **Block release**; fix before tagging/deploying |
| **P2 — Medium** | Non-core UI defect, degraded UX on mobile/desktop, serious a11y violation, perf regression | Broken modal keyboard focus, axe `serious` error, p95 latency > 250ms | Fix in next planned commit; track in `GAPS.md` if upstream (`dashygotui`) |
| **P3 — Low** | Minor cosmetic polish, moderate/minor a11y suggestion, doc typo | Alignment tweak, minor linter cleanup | Fix opportunistically |

---

## 5. Quality Metrics Targets & Ratcheting Policy

Run `just metrics` (`scripts/qa-metrics.sh`) to generate `coverage/qa-report.md` and `coverage/qa-metrics.json`.

### Enforced Thresholds (Ratcheting Upward Only)

| Metric | Current Floor | Target | Ratchet Rule |
| --- | ---: | ---: | --- |
| Go Total Statement Coverage | `66%` | `80%` | Raise floor by +2% whenever actual stays >= +4% above floor for 2 weeks |
| Go `internal/auth` Coverage | `80%` | `90%` | Security-critical package; never lower |
| Go `internal/api` & `internal/storage` Coverage | `72%` / `70%` | `82%` | Core contract & persistence layers |
| Web Vitest Coverage (Lines / Branches / Funcs) | `65%` / `60%` / `60%` | `80%` / `75%` / `75%` | Raise in `web/vitest.config.ts` as uncovered views gain tests |
| Go Mutation Efficacy (`gremlins`) | `60%` | `75%` | Review surviving mutants weekly in `coverage/mutation-go.json` |
| Web Mutation Score (`Stryker`) | `55%` (break) / `65%` (low) | `80%` | Inspect `web/reports/mutation/index.html` to strengthen assertions |
| Cyclomatic / Cognitive Complexity | `15` / `25` (`golangci-lint`) | `15` / `25` | Enforced in `.golangci.yml`; refactor hotspots before adding branches |
| Web Entry JS / Entry CSS Gzip Budget | `250 KB` / `30 KB` | `< 150 KB` / `< 20 KB` | Enforced in `web/scripts/check-bundle.mjs` (total CSS `<= 80 KB`) |
| HTTP Load Test (`oha`) | `0%` non-200, p95 `<= 250ms` | p95 `<= 100ms` | Enforced in `scripts/qa-load.sh` |
| Accessibility (`axe-core`) | `0` critical/serious | `0` violations | Enforced in `web/e2e/a11y.spec.ts` |

### Interpreting Surviving Mutants
When `gremlins` or `Stryker` reports a surviving mutant:
1. **Equivalent mutant** (e.g., changing `<=` to `<` on a branch where equality is unreachable): ignore or simplify the dead condition.
2. **Missing assertion** (test executed the line for coverage, but never asserted the output/error): strengthen the unit test — this is the highest-value catch mutation testing provides.
3. **Unreachable defensive branch**: verify whether it's a real invariant guard; add a targeted boundary test if feasible.
