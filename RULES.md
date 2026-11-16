# Architecture & Go Coding Rules

This document defines the mandatory project layout, architectural constraints, and Go coding standards that all AI coding agents and contributors **must strictly follow** when developing in this repository.

---

## 1. Project Layout & Architecture (Standard Layout)

CloudVault strictly follows the idiomatic Go project layout ([`golang-standards/project-layout`](https://github.com/golang-standards/project-layout)).

```text
cloudvault/
├── cmd/
│   └── cloudvault/          # Application entrypoint (package main)
│       ├── main.go          # CLI flag parsing, bootstrap, mode dispatcher
│       ├── install.go       # Systemd/PATH self-installer wizard
│       ├── setup.go         # First-time master password initialization
│       └── ui/              # Embedded frontend UI bundle (//go:embed all:ui)
│           ├── dist/        # Compiled web SPA assets (built by Vite, not committed)
│           └── fallback/    # Minimal HTML fallback when built without SPA bundle
├── internal/                # Private application and domain logic
│   ├── api/                 # HTTP REST API routers, handlers, middleware, security headers
│   ├── auth/                # HMAC session signing, password validation, auth rate limiting
│   ├── config/              # JSON configuration load/save, normalization, migrations
│   ├── diag/                # Structured log buffer, doctor checks, stream telemetry
│   ├── storage/             # Core filesystem operations, POSIX metadata, uploads, trash
│   │   └── junk/            # OS desktop junk filtering (Thumbs.db, .DS_Store, etc.)
│   ├── system/              # Firewall (ufw) inspection/toggling, service unit helpers
│   ├── tailscale/           # Embedded tsnet node, QR login flow, TLS certificate listener
│   ├── tray/                # Desktop system tray integration (Fyne systray & stubs)
│   └── dashboard/           # Terminal dashboard on dashygotui: dashboard.go (frame) + addons/ (one file per feature, the map)
├── web/                     # Vue 3 + TypeScript + Vite + Tailwind Single Page Application
├── scripts/                 # Operational scripts (build.sh, smoke-test.sh, status.sh)
└── docs/                    # Architectural guides, tokens, and client API specification
```

### Layout Rules
1. **Entrypoints in `cmd/`**:
   - `cmd/cloudvault/main.go` is the primary executable entrypoint.
   - Entrypoints must remain thin: parse CLI flags, load configuration, wire domain packages, and start execution. Business logic belongs in `internal/`.
2. **Private Code in `internal/`**:
   - All domain logic must live under `internal/`. Go compilers enforce that packages under `internal/` cannot be imported by external modules, protecting internal APIs from becoming public contract dependencies.
   - Do **never** create a top-level `pkg/` unless building a reusable library explicitly meant for external consumption.
3. **Web Frontend in `web/`**:
   - All Vue/TypeScript UI code, styles, test specs, and web configuration live strictly in `web/`.
   - The frontend builds into `cmd/cloudvault/ui/dist`, embedded at compile time via `//go:embed`.

---

## 2. Domain-Driven Organization (No Generic Packages)

### Prohibited Package Names
**NEVER create or use generic, grab-bag packages**, including:
- ❌ `utils`
- ❌ `helpers`
- ❌ `common`
- ❌ `shared`
- ❌ `misc`
- ❌ `base`

### Required Domain-Focused Structure
Code must be organized strictly by the domain responsibility it serves:
- **Filesystem & I/O**: Placed in `internal/storage` (e.g. `storage.go`, `fileinfo.go`, `paths.go`, `upload.go`, `trash.go`).
- **Authentication & Security**: Placed in `internal/auth` (e.g. `session.go`, `tokens.go`, `limiter.go`).
- **HTTP Transport**: Placed in `internal/api` (e.g. `server.go`, `routes.go`, `middleware.go`, `fs_handlers.go`).
- **System & OS Interactions**: Placed in `internal/system` (e.g. `firewall.go`, `process.go`).
- **Terminal UI**: Placed in `internal/dashboard`, built on the dashygotui library and following its rules exactly (`go tool dashygotui rules`). `dashboard.go` holds no application logic; what the dashboard knows and does lives in the domain packages above.

### Package Cohesion & Dependency Rules
- Each package must have a clear, single responsibility.
- Package dependencies must be strictly unidirectional: avoid circular dependencies.
- Sub-domains that can be isolated (like OS junk file pattern matching) should be encapsulated as focused sub-packages (e.g., `internal/storage/junk`).

---

## 3. Go Coding Standards & Error Handling

### Explicit Error Wrapping (`%w`)
- Always wrap underlying errors with context using `fmt.Errorf("failed to <action>: %w", err)`.
- Use `%w` so callers can inspect error chains with standard `errors.Is(err, target)` and `errors.As(err, &target)`.
- **Never** discard errors with `_` unless explicitly proven safe and documented with an inline comment.

```go
// CORRECT:
if err := os.Chmod(targetPath, mode); err != nil {
    return fmt.Errorf("setting permissions on %s: %w", targetPath, err)
}

// INCORRECT:
if err != nil {
    return fmt.Errorf("error: %v", err) // Lost error chain (cannot use errors.Is)
}
if err != nil {
    return err // Missing action context
}
```

### Sentinel Errors & Structured Codes
- Declare domain sentinel errors with `errors.New(...)` (e.g., `storage.ErrReserveExhausted`, `auth.ErrTokenExpired`).
- Map errors to machine-readable JSON error codes in API responses (`not_found`, `permission_denied`, `destination_exists`, `insufficient_storage`).

### Clean Syntax & Formatting
- **Standard Formatting**: All files must pass `gofmt -l .` with zero output.
- **Staticcheck Cleanliness**:
  - Do **not** use `fmt.Sprintf` for static strings without format verbs (triggers `S1039`).
  - Do not leave unused variables, struct fields, or parameters (triggers `U1000` / `SA4006`).
- **Code Linter Verification**: Code must pass `go vet ./...` and `staticcheck ./...`.

---

## 4. Testing, Race Detection & Safety Rules

### Concurrency & `-race`
- All tests must pass with the Go race detector enabled:
  ```bash
  go test -race ./...
  ```
  *(CI runs `go test -race -short ./...`)*
- Never introduce mutable package-level globals without proper mutex synchronization or atomic operations.

### Strict Test Safety & System Isolation
Tests and verification runs **must never mutate the developer's live system**:
1. **Protected System Resources**:
   - `~/.config/couldvault-config.json` (host configuration)
   - `~/.config/cloudvault-tsnet` (host Tailscale state)
   - Running `cloudvault.service` systemd unit
   - `sudo`, `systemctl`, `ufw`, `/etc/`, `/usr/local/bin/`
   - Real desktop system tray
2. **Mandatory Test Isolation**:
   - All tests interacting with configuration or filesystem paths must use temporary directories (`mktemp -d` or `t.TempDir()`).
   - Use `TestMain` to override `HOME`, `XDG_*`, and `TMPDIR`, and clear `DISPLAY`/`WAYLAND_DISPLAY`.
   - Privileged host commands (`systemctl`, `ufw`) must be abstracted through package-level variables or interfaces and mocked in tests.
   - In network tests, use ephemeral loopback addresses (`127.0.0.1:0` or `127.0.0.1:1`), never the default `0.0.0.0:8080`.

---

## 5. Security & Privacy Rules

- **Zero Host Leakage**:
  - API responses must **never** leak host operating system paths (e.g., `/home/username/...`), internal IP addresses, stack traces, or raw OS errors.
  - All errors returned over HTTP must be sanitized generic messages accompanied by a unique `request_id`.
- **Placeholder Rule**:
  - Never commit real hostnames, tailnet names, emails, IPs, or passwords.
  - Always use RFC 5737 placeholders:
    - IPs: `192.0.2.x`
    - Hostnames: `example.ts.net`, `cloudvault-host`
    - Emails: `user@example.com`
    - Passwords: `test-password`

---

## 6. Mandatory Implementation Workflow

On **every** modification or implementation pass, you must:
1. **Verify Backend**:
   ```bash
   gofmt -l .               # must be empty
   go vet ./...             # must pass
   go test -race -short ./... # must pass without data races
   ```
2. **Verify Web UI** (when frontend changes):
   ```bash
   (cd web && npm run lint && npm run type-check && npm test && npm run build && npm run check:bundle)
   ```
3. **Rebuild Binary**:
   ```bash
   scripts/build.sh         # updates ./cloudvault; stamped with the version (YYYY.M.D.N) and SHA of the commit, so run it again after committing (section 7)
   ```
4. **Focused Git Commits**:
   - Keep commits small, atomic, and descriptive following Conventional Commits (`feat:`, `fix:`, `refactor:`, `docs:`, `chore:`).

---

## 7. Version Numbering

The application version is a calendar version: **`YYYY.M.D.N`**, with no zero padding. Example: `2026.10.19.3`.

- `YYYY.M.D` is the committer date of the commit, in **UTC**.
- `N` is the 1-based position of the commit among the commits made on that UTC day on `main` (first-parent history). The first commit of a day is `.1`, the next `.2`, and so on.
- **Every commit has exactly one version, and nobody types it.** `scripts/version.sh` derives it from git; `scripts/build.sh` passes it to the binary with `-ldflags` (`main.Version` and `config.Version`) together with the commit hash. Never hard-code a version number in Go, scripts, config or docs (examples in docs are illustrative only; tests must not assert a specific real version).
- A plain `go build`, `go run` or `go test` reports `0.0.0-dev`. A build from a working tree with uncommitted changes gets a `-dirty` suffix.
- **Build after you commit.** The version belongs to the commit being built, so the deployed build is made from a clean tree right after the commit (`commit` -> `scripts/build.sh` -> update the installed copy). A build made before the commit is `-dirty`.
- `/api/ping` reports `version` and `commit` from the build. They are the only places the number is shown (also the dashboard header); there is no manual change when committing.
- **The version never signals compatibility.** Clients (VaultDrive) must not compare versions to decide what the server can do; they use the `features` list in `/api/ping`. A breaking change to the client contract is announced through a feature flag, `CHANGELOG.md` and `HANDOFF.md`.
- `web/package.json` keeps its own npm-style version. It is not the application version; do not touch it when committing.
- The count needs the full history: CI jobs that run `scripts/build.sh` must check out with `fetch-depth: 0` (`scripts/version.sh` refuses a shallow clone). Do not rewrite commits that were already pushed (see section 8): it renumbers them.

---

## 8. Branching & History

- **`main` is the only branch.** All work happens directly on `main`.
- **No branching of any kind:** no feature, topic, release, hotfix or experiment branches, and no `git worktree` / isolated worktrees (they need a branch of their own). This applies to humans and to AI agents (do not spawn agents with worktree isolation).
- **Nothing is merged into `main`.** There are no merge commits and no pull-request merges; history stays a straight line. If `git pull` would create a merge commit, stop: use `git pull --ff-only`.
- **Never rewrite pushed history:** no force-push, no amend or rebase of a commit that was pushed. The version number of every commit depends on the history staying as it is.
- If a branch is found (local or on the remote), do not merge it; delete it only when the owner says so.
- Tags are not used for versions. The version is derived from the commit history, so nothing needs tagging.
