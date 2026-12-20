# RULES (AI-Agent Mandatory Spec)

## 1. Architecture & Dependency Direction
- **Strict one-way DAG (zero cycles, no `pkg/`)**:
  - `cmd/cloudvault` (wiring only: parse -> load -> construct -> start)
  - -> outer adapters (`internal/api`, `internal/cli`, `internal/dashboard`, `internal/install`, `internal/system`, `internal/tailscale`, `internal/tray`, `internal/diag`)
  - -> inner domains (`internal/storage`, `internal/auth`, `internal/config`, `internal/fsatomic`, `internal/assets`, `internal/termstyle`).
  - Inner domains (`storage`, `auth`, `config`, `fsatomic`, `assets`, `termstyle`) **MUST NOT** import outer packages (`api`, `cli`, `dashboard`, `diag`, `install`, `system`, `tailscale`, `tray`).
- **Decoupling**: single responsibility per package/type; consumers define small interfaces (`1–3` methods); inject via `New*` constructors; no hidden mutable globals or `init()` side effects.
- **No god-structs**: do not keep piling methods onto `api.Server` or `storage.Storage`; extract cohesive collaborators or domain subpackages.
- **Pattern selection**: for each non-trivial job, pick the simplest, most idiomatic, optimized pattern (strategy, table-driven dispatch, functional options, port/adapter, worker pool, state machine) — avoid both ad-hoc hacks and premature abstraction.
- **Dashboard**: `internal/dashboard` MUST pass `go tool dashygotui check internal/dashboard` (`dashboard.go` frame only, one feature file in `addons/`, map-only placement, missing library features go in `GAPS.md`).

## 2. Naming
- Names of files, packages, types, functions, methods, and variables MUST be short, domain-specific, and self-explanatory.
- **Forbidden package & directory names (Go and `web/src`)**: `utils`, `helpers`, `common`, `shared`, `misc`, `base`. Avoid package-name stutter (`system.Profile`, not `system.SystemProfile`).

## 3. Go, Linux & Web Standards
- **Go**: follow Effective Go & Go Code Review Comments; accept interfaces, return structs; `context.Context` first; guard clauses (keep nesting <= 3); split functions > ~50 lines (`gocyclo <= 15`, `gocognit <= 25`); replace magic literals with named constants; bound all JSON request bodies with `http.MaxBytesReader`; pass `-protocol_whitelist file` on all `ffmpeg`/`ffprobe` invocations.
- **Linux**: follow Linux/POSIX, XDG Base Directory (`XDG_{CONFIG,DATA,STATE,CACHE}_HOME`, `XDG_RUNTIME_DIR`), FHS, `NO_COLOR`, and systemd standards: honor `XDG_*` paths, least-privilege permissions (`0600` secrets & control socket, `0700` private dirs), `SO_PEERCRED` peer verification on local Unix sockets, atomic rename + `fsync` durability, `os.Root` (`RESOLVE_BENEATH`) sandboxing, graceful `SIGTERM`/`SIGINT`/`SIGHUP` handling, `sd_notify` watchdog heartbeats, and standard POSIX exit codes.
- **Errors**: wrap with `%w` (`fmt.Errorf("opening %s: %w", p, err)`); inspect with `errors.Is`/`errors.As`; use domain sentinel errors mapped to API JSON error codes; never `panic` in domain code; `_ = f()` requires an inline why comment.
- **Concurrency & resources**: every goroutine MUST have an owner and stop condition (`ctx.Done()` / `sync.WaitGroup`); close all files/bodies/rows; protect shared state with mutexes or atomics (`-race` clean).
- **Web (`web/src`)**: all HTTP calls live ONLY in `api/client.ts`; `.vue` components must call Pinia stores/composables rather than importing `api/client.ts` directly (enforced by ESLint `no-restricted-imports`); strict TS (no `any`); never raw/unsanitized `v-html` (sanitized Markdown HTML only via `@/dom/sanitize`).
- **Static gates**: `gofmt -l cmd internal` empty; `go vet`, `staticcheck`, `golangci-lint`, `dashygotui check`, `eslint`, `vue-tsc`, `shellcheck`, `shfmt`, `actionlint` MUST pass (`just lint`).

## 4. Debug Observability
- When debug mode is on (`diag.IsVerboseDebug()`), log at every stage, service, handler, and background job boundary (start, key decision, outcome/latency, error).
- Guard debug formatting behind `if debugEnabled` so debug-off has zero hot-path overhead; **NEVER** log inside tight per-item loops (`WalkTree`, `ListDir`, upload chunks).
- Use `diag.LogDebug(category, ...)` in outer layers; inject a minimal logger func/interface into inner packages to prevent import cycles. **NEVER** log secrets, passwords, or tokens.

## 5. Refactor Protocol
- Read target files and ALL callers before editing signatures; preserve client contracts (`HANDOFF.md`, `docs/client-api.md`, `ping_features_test.go`, `startup_flags_test.go`).
- Execute refactors in order: **characterize with tests -> define consumer interface -> extract & migrate callers -> delete old path completely** (leave zero dual/legacy wrappers or dead code).
- Separate structural refactors from behavior changes into small, green commits with minimal blast radius.

## 6. Testing, Coverage & Mutation
- **Isolation**: tests MUST NEVER touch live user/system state (`~/.config/couldvault-config.json`, `~/.config/cloudvault-tsnet`, `cloudvault` unit, port `8080`, `sudo`, `systemctl`, `ufw`, `/etc`, `/usr/local/bin`, tray). Use `TestMain` temp `HOME`/`XDG_*`/`TMPDIR`, cleared `DISPLAY`/`WAYLAND_DISPLAY`/`SUDO_USER`, stubbed privileged hooks, and `127.0.0.1:0` or throwaway high ports.
- Every behavior change or bug fix ships with tests (unit, property, fuzz, or Gherkin BDD). Keep coverage high and ratcheting upward (`just coverage`, `docs/qa-procedures.md`).
- Run **one heavy test suite at a time**. Run `just qa` after every major change; run `just mutate` (`gremlins` + `Stryker`) after major logic changes and refactors.

## 7. Hard-Stop NEVERs
- **NEVER** apply workarounds, band-aids, or cheap/hacky fixes; always fix the root cause with a principled software engineering solution (log missing upstream library capabilities in `GAPS.md`, never hack around them).
- **NEVER** weaken assertions, delete/skip failing tests, lower coverage/mutation floors, or add `//nolint` without an inline reason.
- **NEVER** use `time.Sleep` for synchronization in tests (use channels, waitgroups, or polling assertions).
- **NEVER** put business logic in HTTP handlers, `cmd/`, or `.vue` templates.
- **NEVER** leak host paths, internal IPs, OS details, stack traces, or raw errors in HTTP responses (return generic JSON + `request_id`).
- **NEVER** commit real hostnames, tailnet names, emails, private IPs, or passwords (use `192.0.2.x`, `example.ts.net`, `cloudvault-host`, `user@example.com`, `test-password`; enforced by `gitleaks` & `check:bundle`).
- **NEVER** edit `web/package.json` `"version"`, hard-code binary versions, create git branches/worktrees/PRs, or rewrite pushed history.

## 8. Git & Build
- Commit directly on `main` (small, single-concern Conventional Commits: `feat:`, `fix:`, `refactor:`, `test:`, `docs:`, `chore:`).
- Run `scripts/build.sh` (or `--backend` for non-web changes) after committing so `./cloudvault` stamps clean `YYYY.M.D.N`. Update `CHANGELOG.md`, `README.md`, and `HANDOFF.md` when user-visible behavior or contracts change.
