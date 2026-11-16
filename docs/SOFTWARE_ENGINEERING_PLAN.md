# CloudVault — Software Engineering Plan

A software-engineering view of CloudVault as it is today and of where it could go: **one binary that
turns an ordinary Linux machine into a private cloud-storage server**, so that self-hosting is something
a non-specialist can do in minutes instead of an afternoon of Docker, reverse proxies, certificates and
firewall rules.

> Status of this document: descriptive (what exists, from the code in this repository) plus prescriptive
> (what the project could become). Sections marked **Today** describe the current code; sections marked
> **Future** are proposals, not commitments. Version numbers, hostnames and addresses below are
> illustrative placeholders.

---

## Table of Contents

1. [Project Vision & Scope](#1-project-vision--scope)
2. [Stakeholders & Users](#2-stakeholders--users)
3. [Requirements](#3-requirements)
4. [Feasibility & Technical Constraints](#4-feasibility--technical-constraints)
5. [System Architecture](#5-system-architecture)
6. [Core Engine: Provisioning & Storage Pipeline](#6-core-engine-provisioning--storage-pipeline)
7. [Technology Stack](#7-technology-stack)
8. [Project Structure](#8-project-structure)
9. [Development Methodology & Process](#9-development-methodology--process)
10. [Version Control & Branching Strategy](#10-version-control--branching-strategy)
11. [Coding Standards & Code Quality](#11-coding-standards--code-quality)
12. [Testing Strategy](#12-testing-strategy)
13. [Validation & Reliability Evaluation](#13-validation--reliability-evaluation)
14. [Performance Engineering](#14-performance-engineering)
15. [Security & Privacy](#15-security--privacy)
16. [Legal, Ethical & Regulatory Considerations](#16-legal-ethical--regulatory-considerations)
17. [UX / UI Design & Accessibility](#17-ux--ui-design--accessibility)
18. [CI/CD & DevOps](#18-cicd--devops)
19. [Deployment & Hosting](#19-deployment--hosting)
20. [Monitoring, Logging & Error Handling](#20-monitoring-logging--error-handling)
21. [Documentation](#21-documentation)
22. [Risk Management](#22-risk-management)
23. [Project Plan & Milestones](#23-project-plan--milestones)
24. [Definition of Done](#24-definition-of-done)
25. [Maintenance & Future Work](#25-maintenance--future-work)
26. [References](#26-references)

---

## 1. Project Vision & Scope

### Vision
*"Download one file, run it, answer a few questions, and you own your cloud."*

Self-hosted storage today usually means assembling a stack: a container runtime, a web app, a database,
a reverse proxy, TLS certificates, a VPN or port-forwarding, a firewall, a systemd unit and a backup plan.
Each piece is documented separately and fails separately. CloudVault collapses that stack into **one
statically linked Go binary** that is at the same time:

| Role | What the binary does |
|---|---|
| Installer | Copies itself into place, writes the systemd unit, PATH links and tray autostart |
| Setup wizard | First-run master password, storage folder, network exposure, remote access |
| Server | HTTP API + embedded Vue web app for files, previews, uploads, trash |
| Network appliance | Embedded Tailscale node (tsnet) with automatic HTTPS, firewall inspection |
| Operations console | btop-style terminal dashboard: health, disk, network, logs, diagnostics |
| Repair tool | Self-heal on every launch: reinstall newer build, fix unit, fix links, restart |
| Uninstaller | Removes everything it installed |

### In scope (Today)
- Single-user, single-machine personal file storage on Linux (systemd).
- Web access from LAN and, through Tailscale, from anywhere without opening ports.
- A stable HTTP contract for native sync clients (VaultDrive, Windows) — `docs/client-api.md`.
- Guided setup and self-repair from the terminal; no config files to edit by hand.

### Out of scope (Today)
- Multi-tenant hosting, user accounts with roles, public file sharing.
- Running on Windows/macOS as a server (the tray builds there, the server targets Linux).
- Replacing a NAS OS or a backup product.

### Future scope (candidate)
- "Machine provisioning" beyond storage: disk selection/formatting assistance, SMART health, automatic
  updates, scheduled off-site backup, optional multi-user with per-user roots and share links.
- Additional init systems / distros (OpenRC, immutable distros), ARM single-board computers as first-class
  targets.

### Success measures
- A first-time user goes from download to a working HTTPS link on their phone in **< 10 minutes**, with no
  manual file editing and no port forwarding.
- Zero data loss on crash/power loss for acknowledged writes (`durable-writes`).
- The installed service survives the repo or download folder being moved or deleted.

---

## 2. Stakeholders & Users

| Stakeholder | Interest | How the project serves them |
|---|---|---|
| **Home self-hoster (primary persona)** | Private storage without cloud fees or vendor lock-in; limited Linux knowledge | Wizard, dashboard with ✓/✗/⚠ per setup step, no sudo for daily use |
| **Power user / homelabber** | Scriptable, headless, observable | `--server` flag, JSON config, `/api/ping`, `scripts/status.sh` |
| **Mobile/remote user** | Reach files from phone/laptop anywhere | Responsive SPA, Tailscale HTTPS, QR login |
| **VaultDrive client team** | A stable, versionless contract | Feature flags in `/api/ping`, `HANDOFF.md`, `docs/client-api.md`, contract tests |
| **Maintainer(s)** | Low operational burden, safe refactors | Strict rules (`RULES.md`), CI, race tests, automatic versioning |
| **AI coding agents** | Clear, enforceable conventions | `CLAUDE.md`, `AGENTS.md`, `RULES.md`, test-safety harness |
| **Security reporters** | Responsible disclosure channel | `SECURITY.md` (private GitHub reporting) |

### Personas
- **"Sam", first-time self-hoster** — has an old laptop running a desktop Linux, wants photos off the phone
  and into their own house. Will not edit YAML. Needs plain language and visible progress.
- **"Alex", homelabber** — runs several services, wants CloudVault headless behind their own tailnet, reads
  logs, files issues with diagnostics output.
- **"Desktop client"** — the VaultDrive sync engine, a non-human stakeholder that needs idempotent,
  resumable, change-feed-driven APIs.

---

## 3. Requirements

### 3.1 Functional requirements

| ID | Requirement | Status |
|---|---|---|
| FR-1 | Run as a single executable with no runtime dependencies (no Docker, no external DB) | Today |
| FR-2 | Self-install to a fixed location, create PATH link, systemd unit, tray autostart | Today |
| FR-3 | First-run master password; server refuses to start without one | Today |
| FR-4 | Choose storage folder; validate exists/writable; storage limits & reserve | Today |
| FR-5 | Browse, upload (resumable, multipart, checksummed), download (Range), rename, move, copy, delete | Today |
| FR-6 | Trash with restore info and automatic purge after N days (default 30) | Today |
| FR-7 | Previews: images (thumbnails), PDF (bundled PDF.js), Markdown, video (HLS transcoding, GPU detection) | Today |
| FR-8 | Remote access via embedded Tailscale with QR/link login and HTTPS certificate | Today |
| FR-9 | LAN exposure choice (`0.0.0.0` vs `127.0.0.1`) and firewall (ufw) status/toggle | Today |
| FR-10 | Terminal dashboard: setup checklist, live monitors, logs, diagnostics, theme | Today |
| FR-11 | Self-repair of installation on each dashboard launch | Today |
| FR-12 | Change feed (`/api/fs/changes`), durable item IDs, batch ops, idempotency keys for sync clients | Today |
| FR-13 | Reset All Settings and full uninstall | Today |
| FR-14 | Automatic in-place updates (signed release channel) | Future |
| FR-15 | Scheduled backup to a second disk or remote target | Future |
| FR-16 | Multiple users / share links with expiry | Future |
| FR-17 | Disk discovery & guided mount of an external drive as storage | Future |

### 3.2 Non-functional requirements

| Category | Requirement |
|---|---|
| **Installability** | ≤ 4 decisions to a running service; works without root for the user-level install |
| **Reliability** | Acknowledged writes are durable (fsync); crash-safe journal starts a new epoch when damaged |
| **Security** | No host details in responses; local-only `/api/system/*`; CSP; rate-limited login |
| **Portability** | `CGO_ENABLED=0` builds (pure-Go SQLite); amd64 and arm64 Linux |
| **Performance** | Listing large folders with ETag caching and paging; streaming downloads with Range |
| **Maintainability** | Domain packages, no `utils`; `%w` wrapping; gofmt/vet/staticcheck clean |
| **Testability** | All privileged actions behind stubbable variables; tests never touch the live system |
| **Compatibility** | Clients use `features` from `/api/ping`, never the version number |
| **Accessibility** | Keyboard-operable dashboard and web UI; mobile touch targets; readable contrast in themes |

### 3.3 Constraints captured as requirements
- Tailscale hostname must start with `cloudvault` (client discovery depends on it).
- Config file name is `~/.config/couldvault-config.json` (historical spelling, kept for compatibility).

---

## 4. Feasibility & Technical Constraints

| Area | Assessment |
|---|---|
| **Technical** | Proven: the current codebase (~35k lines of Go, ~24k lines of Go tests, Vue SPA) already delivers the single-binary model. Go's static linking, `go:embed` and tsnet make it feasible. |
| **Operational** | Depends on systemd and a desktop or SSH session for the dashboard. Headless mode exists for servers. |
| **Economic** | No server-side costs for the project; users need only hardware they own and optionally a free Tailscale account. |
| **Schedule** | Small team / AI-assisted development; rapid daily iteration (calendar versioning `YYYY.M.D.N`). |

### Key constraints
- **Linux + systemd** assumed for service management; ufw assumed for firewall control.
- **Privilege boundary**: daily operation must not need sudo; only system-wide install and firewall
  toggling do. Restarts are requested from the running service instead of via sudo.
- **Binary size**: embedding the SPA, PDF.js assets and tsnet makes a large binary; acceptable versus a
  container image, but tracked (`check:bundle`).
- **Toolchain pinning**: Go version in `go.mod` (currently 1.27.x) driven by `govulncheck` findings;
  staticcheck may lag new toolchains.
- **Video transcoding** relies on an external `ffmpeg` and GPU drivers when present — the one place the
  "zero dependency" promise is softened; it degrades gracefully when absent.
- **Third-party dependency**: remote access depends on the Tailscale coordination service.

---

## 5. System Architecture

### 5.1 Context view

```text
         ┌────────────────────┐        ┌───────────────────────────┐
 Browser │  Vue SPA (embedded)│        │  VaultDrive native client │
         └─────────┬──────────┘        └──────────────┬────────────┘
                   │ HTTPS (tailnet) / HTTP (LAN)      │
                   ▼                                   ▼
 ┌─────────────────────────────── cloudvault binary ──────────────────────────────┐
 │  internal/api  ── router, middleware, auth, fs, upload, changes, media, system │
 │       │                                                                        │
 │  internal/auth   internal/storage (+ journal, itemindex/SQLite, trash, junk)   │
 │  internal/tailscale (tsnet)   internal/system (systemd, ufw, network, eval)    │
 │  internal/config   internal/diag (log ring, doctor checks)                     │
 │  internal/dashboard (dashygotui)       internal/tray (fyne systray)            │
 └──────────┬───────────────────────────┬───────────────────────┬─────────────────┘
            ▼                           ▼                       ▼
     Storage folder on disk       systemd / ufw / PATH     Tailscale control plane
```

### 5.2 Run modes (one binary, several processes)

| Invocation | Process role |
|---|---|
| `cloudvault` (no flags) | Self-install prompt → first-time password → self-heal → terminal dashboard |
| `cloudvault --server` / `--password …` | Headless HTTP server (how the systemd unit runs it) |
| `cloudvault --tray` | Desktop tray icon |
| `cloudvault --install` | Installer only |

The **dashboard is a client of the server**: it talks to the local server through `/api/system/*`, which
is served only to authenticated requests from the local machine. This keeps the long-running service
minimal and lets the UI crash or exit without affecting file access.

### 5.3 Architectural principles
1. **Files on disk are the source of truth.** Indexes (listing cache, item index, journal) are rebuildable.
2. **Thin entrypoint, domain packages.** `cmd/` wires; `internal/` decides.
3. **Contract by capability.** `/api/ping` announces `features`; version numbers never gate behaviour.
4. **Installed copy is canonical.** Service and tray always run `~/.local/lib/cloudvault/cloudvault`.
5. **Fail closed.** No password → no server; remote request to system API → 404.

### 5.4 Future architecture direction
- Split the provisioning concerns into an explicit **"provisioner" domain** (`internal/provision`) with a
  plan/apply model (like Terraform): compute the desired machine state (unit, links, firewall, mount,
  tailnet) → show a diff in the dashboard → apply idempotently → verify. The current self-heal code is the
  seed of this.
- Pluggable **service manager** and **firewall** adapters (systemd/OpenRC, ufw/firewalld/nftables).

---

## 6. Core Engine: Provisioning & Storage Pipeline

*(This replaces a "signal processing pipeline": CloudVault's core algorithms are the machine-provisioning
loop and the storage mutation pipeline.)*

### 6.1 Provisioning / self-heal loop

```text
launch ─► detect run location ─► install prompt (system / user / skip / quit)
        ─► master password present? ─no─► setup prompt (typed twice)
        ─► self-heal:
             1. installed copy older than launched build? → copy, restart service
             2. unit ExecStart wrong / failed / start-limit? → rewrite, reset
             3. PATH links or tray autostart broken? → re-point
             4. service / tray not running? → start
        ─► dashboard (checklist [1]–[6] shows ✓ / ✗ / ⚠ for each step)
```
Properties: **idempotent** (running it twice changes nothing), **observable** (each step reports a
result, e.g. a service that did not start shows the `journalctl` command), **testable** (every
privileged call goes through a package-level variable stubbed in `TestMain`).

### 6.2 Storage mutation pipeline

```text
HTTP request ─► method allow-list ─► cross-site write check ─► auth (cookie / token, throttle)
  ─► path resolution inside root (reject .., NUL, escaping symlinks)
  ─► idempotency-key lookup ─► quota / reserve check
  ─► filesystem operation (temp file + fsync + rename for durable writes)
  ─► record* helper → change journal (epoch, sequence) → invalidate listing ETag cache
                                 → update rescan snapshot / item index (durable IDs)
  ─► JSON response (+ ETag, dir-seq, op result) / generic error with request_id
```
Invariant enforced by test: every mutation path either records a journal event or is listed as
`unjournaled` with a reason (`TestJournal_EveryMutationPathRecordsOrIsListed`).

### 6.3 Outside-the-API changes
A periodic **rescan** compares snapshots to detect edits made directly on the disk and emits the same
journal events, so clients converge regardless of where the change came from.

---

## 7. Technology Stack

| Layer | Choice | Rationale |
|---|---|---|
| Language (backend) | Go 1.27 | Static binaries, strong stdlib HTTP, easy cross-compile, race detector |
| Embedded DB | `modernc.org/sqlite` | Pure Go, keeps `CGO_ENABLED=0` |
| Networking | `tailscale.com` tsnet | Mesh VPN + HTTPS certs without port forwarding |
| Terminal UI | Bubble Tea v2, lipgloss v2, bubbles v2 | Mature TUI ecosystem, testable model/update/view |
| Tray | `fyne.io/systray`, `godbus/dbus` | Lightweight cross-desktop tray |
| QR codes | `skip2/go-qrcode` | Tailscale login on phone |
| Frontend | Vue 3, TypeScript, Pinia, vue-router, Tailwind 4, Vite | Small, typed SPA, fast builds |
| Previews | pdfjs-dist (bundled), hls.js, marked + DOMPurify, dayjs, lucide icons | No CDN at runtime; sanitised Markdown |
| Tests | `go test -race`, Vitest + jsdom, Playwright (PC/Android/iPhone viewports) | Unit → component → real-binary E2E |
| Quality | gofmt, go vet, staticcheck, govulncheck, ESLint, vue-tsc, npm audit | Enforced in CI |
| CI | GitHub Actions | Free for public repos, artifact passing between jobs |

---

## 8. Project Structure

```text
cloudvault/
├── cmd/cloudvault/        main.go (mode dispatch), install.go, setup.go, version.go, ui/{dist,fallback}
├── internal/
│   ├── api/               router, middleware, auth glue, fs, upload, batch, changes, tree, media/HLS,
│   │                      idempotency store, features list, SPA serving, system endpoints
│   ├── auth/              HMAC sessions, tokens, per-IP throttle
│   ├── config/            JSON config, listen-address, storage limits, version
│   ├── diag/              log ring buffer, doctor checks
│   ├── storage/           filesystem ops, durable writes, journal, listcache, rescan, trash, quota,
│   │   ├── itemindex/     SQLite item-ID index (rebuildable)
│   │   └── junk/          OS junk filter (.DS_Store, Thumbs.db…)
│   ├── system/            systemd service, ufw firewall, network, self-heal, eval
│   ├── tailscale/         tsnet node, listener, QR login
│   ├── tray/              systray (linux / other build tags)
│   └── tui/               dashboard engine (de_*), CloudVault backend (cv_*), addons/ (pages, widgets, options)
├── web/                   Vue SPA: src/{api,stores,views,components}, e2e/ (Playwright), vitest
├── scripts/               build.sh, version.sh, smoke-test.sh, status.sh
├── docs/                  client-api.md, design-tokens.md, this plan
└── *.md                   README, CHANGELOG, SECURITY, RULES, CONTRIBUTING, HANDOFF, AGENTS, CLAUDE
```
Rules: no `pkg/`, no generic `utils`/`helpers`/`common` packages, unidirectional package dependencies.

---

## 9. Development Methodology & Process

- **Iterative, trunk-based, continuous delivery.** Small focused commits (Conventional Commits), each
  producing a versioned, deployable build.
- **Contract-first for clients.** New client-visible behaviour is introduced behind a feature flag in
  `/api/ping`, documented in `docs/client-api.md`, summarised in `HANDOFF.md`, covered by
  `client_contract_test.go`.
- **Design-before-build for large changes.** Written plans (e.g. `ITEM_IDS_PLAN.md`) with rationale,
  prior art and invariants before code.
- **Human + AI collaboration.** Agent instructions (`CLAUDE.md`, `AGENTS.md`, `RULES.md`) encode the same
  rules for humans and agents; the test-safety harness makes agent runs safe on a developer machine.
- **Mandatory loop per change**: verify (gofmt, vet, race tests, web checks) → commit → build →
  install → check `/api/ping` version.

---

## 10. Version Control & Branching Strategy

| Topic | Policy |
|---|---|
| Branching | Single trunk: `main` only. No feature/release branches, no worktrees. |
| Merging | No merge commits; linear history; `git pull --ff-only`. |
| History | Never rewrite pushed history (it would renumber versions). |
| Versioning | Calendar version `YYYY.M.D.N` derived from git (`scripts/version.sh`); never typed by hand. Dirty trees get `-dirty`; plain `go build` reports `0.0.0-dev`. |
| Tags | Not used for versions. |
| Commits | Conventional Commits; small and atomic. |
| Compatibility signalling | `features` list, CHANGELOG, HANDOFF — not the version. |

**Future consideration:** once there are external contributors or a release channel, add short-lived
PR branches with required CI and keep linear history via squash/rebase, plus signed release tags that the
updater (FR-14) can verify.

---

## 11. Coding Standards & Code Quality

- **Go**: gofmt-clean, `go vet` and staticcheck-clean; errors wrapped with `%w` and action context;
  sentinel errors per domain mapped to machine-readable API codes (`not_found`, `destination_exists`,
  `insufficient_storage`…); no ignored errors without a justifying comment; no unsynchronised mutable
  globals.
- **Layout**: domain packages only; entrypoints stay thin.
- **Privileged operations**: always via package-level function variables or interfaces (stubbable).
- **Frontend**: ESLint + `vue-tsc` type-check; one API client (`api/client.ts`); state in Pinia stores;
  only `VITE_PUBLIC_*` env vars reach the bundle.
- **Secrets & privacy in code**: placeholders only (`192.0.2.x`, `example.ts.net`, `user@example.com`,
  `test-password`).
- **Review checklist** (future, for PRs): contract change flagged? journal recorded? error leaks host
  detail? privileged call stubbed? CHANGELOG updated?

---

## 12. Testing Strategy

| Level | Tooling | Scope |
|---|---|---|
| Unit | `go test -race` | Storage, auth, config, journal, item IDs, quotas, junk filter |
| Invariant / meta tests | Go | e.g. every mutation path journals; every route has method allow-list |
| Contract | `client_contract_test.go`, `ping_features_test.go` | Client-visible API and feature flags |
| TUI | Fake backend behind `dashBackend` interface; `btPress`/`btType`/`btFrameOf` | Dashboard flows, rendering, guards |
| Component | Vitest + jsdom, `src/test/helpers.ts` (phone + desktop widths, mouse + touch) | Views, stores |
| End-to-end (browser) | Playwright on the **built binary**, PC / Android / iPhone viewports | Auth, browse, upload, preview, trash, responsive |
| Smoke (HTTP) | `scripts/smoke-test.sh` on port 8765 with temp HOME | Whole binary, black box |
| Security | govulncheck, npm audit, `check:bundle` leak scan | Dependencies, bundle content |

**Test-safety harness**: `TestMain` redirects HOME/XDG/TMPDIR, clears display variables and `SUDO_USER`,
stubs privileged commands, and `checkIsolated()` aborts if a config path escapes the temp home. Tests
listen on `127.0.0.1:1`, never `0.0.0.0:8080`.

**Future**: install/uninstall tests in disposable VMs or containers per supported distro (see §13);
fuzzing of path resolution and multipart parsing (`go test -fuzz`); crash-consistency tests that kill the
process mid-write and verify the journal and files.

---

## 13. Validation & Reliability Evaluation

*(In place of "accuracy": the measurable claims are "setup succeeds" and "data is never lost or
corrupted".)*

| Claim | How it is / could be validated |
|---|---|
| Setup succeeds on a clean machine | **Future**: matrix of fresh VM images (Debian, Ubuntu, Fedora, Arch, Raspberry Pi OS) running the installer non-interactively and asserting `/api/ping` answers with the expected version. |
| Self-heal converges | Run self-heal twice → second run reports no changes (idempotence); break unit/links deliberately → one run restores. |
| Writes are durable | `durable-writes` feature; integrity and damage tests; future power-cut simulation (kill -9 / fault-injection filesystem). |
| Uploads are correct | Checksums (`upload-checksum`, `download-digest`, checksum endpoint); resume and takeover tests. |
| Change feed is complete | Journal invariant test; rescan tests for out-of-band edits; epoch reset on damaged journal. |
| No host leakage | Error-sanitisation tests; `check:bundle`; manual review against `SECURITY.md`. |
| UX: "< 10 minutes to first upload" | **Future**: moderated usability sessions with first-time self-hosters, timed task completion, opt-in local-only setup timing shown in diagnostics. |

---

## 14. Performance Engineering

- **Listings**: per-directory ETag cache invalidated by journal events; paging (`list-paging`) and a tree
  endpoint for whole-subtree sync; `dir-seq` lets clients skip unchanged folders.
- **Transfers**: streaming with HTTP Range; resumable multipart uploads; no full-file buffering.
- **Media**: thumbnails generated and cached; video via on-the-fly HLS with dGPU/iGPU detection and CPU
  fallback; worker count configurable from the dashboard.
- **Dashboard**: default 1 s refresh; monitors sample disk I/O and network cheaply from `/proc`.
- **Budgets (proposed)**: listing 10k entries < 300 ms warm; first byte of download < 50 ms on LAN;
  idle RSS < 100 MB; web bundle size gated in CI.
- **Future**: Go benchmarks (`testing.B`) for listing, journal append and path resolution tracked over
  time; `pprof` endpoint behind the local-only system API.

---

## 15. Security & Privacy

**Threat model**: the server holds a user's private files and may be reachable from the LAN or the
tailnet; attackers include LAN neighbours, compromised tailnet devices, malicious web pages (CSRF), and
path-traversal attempts by authenticated-but-buggy clients.

| Control | Implementation |
|---|---|
| Authentication | Single master password; HMAC-SHA256 signed `cv_session` cookie (`HttpOnly`, `SameSite=Lax`, `Secure` on HTTPS) or Bearer / `X-API-Key` |
| Brute-force protection | Per-IP throttle shared by login and header passwords (local requests exempt) |
| Authorisation boundary | `/api/system/*` only for authenticated **local** requests; others get 404 |
| Path safety | Resolution inside storage root; reject `..`, NUL, escaping symlinks |
| Web hardening | Strict CSP (no eval), no CORS, cross-site write rejection (403), per-route method allow-list, no `Server` header, no source maps |
| Information hiding | Generic JSON errors with `request_id`; no absolute paths, OS info or raw errors |
| Transport | Tailscale WireGuard + HTTPS certificate; LAN HTTP can be restricted to localhost |
| Supply chain | govulncheck, npm audit, pinned lockfiles, no runtime CDN |
| Disclosure | Private GitHub vulnerability reporting (`SECURITY.md`) |

**Privacy**: no telemetry; all data and logs stay on the machine; the bundle is scanned for internal
addresses and secrets before release.

**Future**: optional TOTP/WebAuthn second factor; per-device API tokens with revocation; encryption at
rest (per-folder or full storage); signed binaries and reproducible builds.

---

## 16. Legal, Ethical & Regulatory Considerations

- **Licensing**: project licence in `LICENSE`; third-party licences (Go modules, npm packages, PDF.js
  fonts/cmaps, Tailscale BSD-3) must be compatible and attributed — **Future**: generate a
  `THIRD_PARTY_NOTICES` file during the build.
- **Data protection**: the user is the data controller of their own files. If multi-user (FR-16) arrives,
  GDPR-style duties appear for the operator (access, deletion, retention); the trash retention setting
  and full uninstall already support deletion.
- **Third-party services**: remote access relies on Tailscale's terms of service; the user must be told
  that a coordination server learns device metadata (not file contents).
- **Ethics**: privacy by default (no analytics), plain-language warnings before destructive actions
  (Reset All, Delete Trash, Uninstall), and no dark patterns in setup.
- **Export / crypto**: uses standard open-source cryptography (Go stdlib, WireGuard) — generally covered
  by open-source exemptions, but noted for distributors.

---

## 17. UX / UI Design & Accessibility

### Terminal dashboard
- **Checklist-driven onboarding**: "First-Time Setup" `[1]`–`[6]` in the order a user should do them,
  each with ✓ done / ✗ missing / ⚠ needs attention.
- Single-key actions with mnemonic aliases (`[s]` start, `[t]` Tailscale, `[o]` open web app);
  pop-ups explain consequences before acting; themes (`addons/opt_color_theme.go`).
- Errors give the next step (e.g. the exact `journalctl` command).

### Web app
- Responsive by design and tested at three device classes; touch (double tap, action sheet) and pointer
  (double click, context menu) parity; design tokens in `docs/design-tokens.md`.

### Accessibility goals
- Full keyboard operation in both UIs; visible focus; colour is never the only signal (✓/✗/⚠ glyphs
  accompany colour); WCAG 2.2 AA contrast for all themes; ARIA labels for icon-only buttons; reduced
  motion respected.
- **Future**: automated axe-core checks in Playwright; screen-reader pass on login/explorer/trash;
  localisation (i18n) of both UIs.

---

## 18. CI/CD & DevOps

**Today** (`.github/workflows/ci.yml`, on push to `main` and on pull requests):

```text
web ──────────► lint · type-check · vitest · build · check:bundle · npm audit ──► artifact ui-dist
  ├─► webapp-e2e  : go build + Playwright (PC / Android / iPhone)
  └─► backend     : gofmt · vet · staticcheck · go test -race -short · govulncheck · go build -trimpath
          └─► smoke : scripts/build.sh --backend (full history for version) + smoke-test.sh
```

**Local CD**: `scripts/build.sh` → copy to `~/.local/lib/cloudvault/cloudvault` → restart service →
verify `/api/ping` version (or let the dashboard's self-heal do the install step).

**Future**
- Release job: cross-compile linux/amd64 + linux/arm64, `-trimpath`, SBOM (CycloneDX), checksums,
  signatures (cosign/minisign), published as GitHub Releases.
- One-liner installer that downloads, verifies the signature and execs the binary's own installer.
- Distro-matrix install test job (§13).
- Dependabot/Renovate for Go modules, npm and Actions.

---

## 19. Deployment & Hosting

| Aspect | Design |
|---|---|
| Target | The user's own Linux machine (desktop, mini-PC, NAS, Raspberry Pi) |
| Install locations | Canonical copy `~/.local/lib/cloudvault/cloudvault`; command link in `/usr/local/bin` (system) or `~/.local/bin` (user) |
| Process supervision | systemd unit `cloudvault.service` running `--server`; optional start-at-boot |
| Config | `~/.config/couldvault-config.json`; CLI flags override |
| State | Storage folder (files, `.trash/`, `.cache/journal/`, item index); `cloudvault-tsnet` state dir |
| Network | LAN on `:8080` (or localhost-only); Tailscale `cloudvault[-suffix]` with HTTPS |
| Upgrade | Run a newer binary once → dashboard self-heal installs it and restarts the service |
| Rollback | Re-run the previous binary (Future: keep `cloudvault.prev` and offer one-key rollback) |
| Removal | Built-in uninstaller; Reset All Settings locks the server until a new password is set |

---

## 20. Monitoring, Logging & Error Handling

- **Logging**: structured log ring buffer in `internal/diag`, viewable from the dashboard and via the
  local system API; systemd journal for process output.
- **Health**: `/api/ping` (public: identity, version, commit, features); local `/api/system/health`;
  dashboard widgets for CPU/memory, disk I/O, network, Tailscale status and connected clients.
- **Diagnostics**: "doctor" checks (storage writable, service state, unit correctness, firewall, tailnet),
  debug toggle at runtime.
- **Error handling**: domain sentinel errors → stable JSON codes; every error response has a `request_id`
  that matches a server log line; client-facing messages never contain host details.
- **Data-integrity signals**: damage detection, journal epoch resets, churn notes for failed temp files.
- **Future**: optional Prometheus `/metrics` on the local interface; notifications (desktop, email, ntfy)
  for disk nearly full, SMART warnings, failed backups, certificate problems.

---

## 21. Documentation

| Document | Audience | Purpose |
|---|---|---|
| `README.md` | Users | Install, first run, dashboard menu, features |
| `docs/client-api.md` | Client developers | Full HTTP API and protocol |
| `HANDOFF.md` / `HANDOFF_CLIENT.md` | Server ↔ client teams | Short contract notes |
| `CHANGELOG.md` | Everyone | User-visible changes |
| `SECURITY.md` | Users, researchers | Security model, reporting |
| `RULES.md`, `CONTRIBUTING.md` | Contributors | Layout, coding, testing, versioning rules |
| `CLAUDE.md`, `AGENTS.md` | AI agents | Commands, safety, conventions |
| `go tool dashygotui rules`, `GAPS.md` | Dashboard contributors | The dashboard library's rules, and what it lacks |
| `docs/design-tokens.md` | UI contributors | Visual tokens |
| Design plans (e.g. `ITEM_IDS_PLAN.md`) | Maintainers | Rationale for large changes |
| This document | Maintainers, reviewers | Engineering overview and roadmap |

**Future**: a short "Getting started in 5 minutes" page with screenshots/asciinema; troubleshooting FAQ
generated from doctor checks; architecture decision records (`docs/adr/`).

---

## 22. Risk Management

| # | Risk | Likelihood | Impact | Mitigation |
|---|---|---|---|---|
| R1 | Data loss from crash / power cut | Low | Critical | Durable writes (fsync + rename), journal epochs, trash; Future: backups (FR-15) |
| R2 | Remote compromise via weak master password | Medium | Critical | Throttle, Tailscale-only remote access, local-only system API; Future: 2FA |
| R3 | Installer damages user system | Low | High | User-level default path, no sudo for daily use, idempotent self-heal, uninstaller, isolated tests |
| R4 | Tailscale API / tsnet breaking change | Medium | Medium | Pinned version, contract tests, LAN still works without it |
| R5 | Distro diversity (no systemd, no ufw) | High | Medium | Clear detection and messages; Future: adapters for OpenRC/firewalld |
| R6 | Client/server contract drift | Medium | High | Feature flags, contract tests, HANDOFF notes |
| R7 | Dependency vulnerabilities | Medium | Medium | govulncheck, npm audit, toolchain bumps |
| R8 | Bus factor (one maintainer + agents) | High | High | Rules and docs in-repo, CI enforcement, this plan |
| R9 | Large binary / slow startup on small SBCs | Medium | Low | Size budgets, lazy init of tsnet/media |
| R10 | Host details leaked in responses or bundle | Low | High | Sanitised errors, `check:bundle`, review rules |

---

## 23. Project Plan & Milestones

| Milestone | Content | Status |
|---|---|---|
| **M0 — Foundation** | Go server, auth, file API, embedded SPA, single binary | Done |
| **M1 — Easy setup** | Self-installer, first-run password, dashboard checklist, systemd, tray | Done |
| **M2 — Remote access** | Embedded Tailscale, QR login, HTTPS, firewall view | Done |
| **M3 — Sync-ready API** | Resumable uploads, checksums, change feed, idempotency, batch ops, durable item IDs | Done / maturing |
| **M4 — Self-repair & ops** | Self-heal, diagnostics, live monitors, storage limits, transcoding settings | Done / maturing |
| **M5 — Releases & updates** | Signed multi-arch releases, one-liner install, in-app update + rollback | Future |
| **M6 — Machine provisioning** | Disk discovery/mount assistant, SMART, plan/apply provisioner, distro adapters | Future |
| **M7 — Data protection** | Scheduled backups, restore drill, optional encryption at rest | Future |
| **M8 — Sharing & users** | Share links, multiple users, per-user quotas, 2FA | Future |
| **M9 — Polish** | Accessibility audit, i18n, usability study, docs site | Future |

Each milestone ships incrementally on `main`; there is no big-bang release.

---

## 24. Definition of Done

A change is done when **all** of the following hold:

1. `gofmt -l .` prints nothing; `go vet ./...` and staticcheck pass.
2. `go test -race ./...` passes (CI: `-short`), with new tests for new behaviour; tests never touch the
   live system (privileged calls stubbed, temp HOME).
3. For frontend changes: `npm run lint`, `type-check`, `test`, `build`, `check:bundle` pass, and
   Playwright E2E passes against a freshly built binary.
4. Every new storage mutation records a journal event (or is listed as unjournaled with a reason).
5. No response or bundle leaks host details; placeholders only in code and docs.
6. Client-visible changes: feature flag in `/api/ping`, `docs/client-api.md`, `HANDOFF.md` updated.
7. User-visible changes: `CHANGELOG.md` and README updated.
8. Committed as a focused Conventional Commit; then built with `scripts/build.sh` (non-`-dirty` version),
   installed, and verified via `/api/ping`.

---

## 25. Maintenance & Future Work

### Maintenance practices
- Track Go toolchain security releases (govulncheck drives `go.mod` bumps).
- Keep `HANDOFF.md` short (replace, don't append); git holds history.
- Periodically prune features that complicate setup without serving the primary persona.
- Keep the journal/rescan/item-index invariants under test as the storage layer evolves.

### Future work backlog (ordered by value to "easier self-hosting")
1. **Signed releases + one-command install + in-app update/rollback** — removes the build-from-source step.
2. **Pre-flight system check** — before install, report systemd/ufw/disk/arch/Tailscale readiness in one
   screen with fixes.
3. **Storage assistant** — list attached disks, warn about system disk usage, guide mounting an external
   drive by UUID with a systemd mount unit.
4. **Backups** — scheduled snapshots to a second disk or remote (restic-compatible), with restore test.
5. **Health alerts** — disk space, SMART, certificate expiry, service flapping.
6. **Non-interactive provisioning** — `cloudvault apply --config setup.json` for headless/cloud-init use.
7. **Distro/init adapters** — OpenRC, firewalld/nftables, immutable distros.
8. **Multi-user & sharing** — accounts, expiring links, per-user roots and quotas.
9. **Security hardening** — 2FA, per-device tokens, encryption at rest, reproducible builds.
10. **Accessibility & i18n** — axe in CI, translations, screen-reader testing.

---

## 26. References

**In this repository**
- `README.md`, `CHANGELOG.md`, `SECURITY.md`, `RULES.md`, `CONTRIBUTING.md`, `CLAUDE.md`, `AGENTS.md`
- `HANDOFF.md`, `HANDOFF_CLIENT.md`, `docs/client-api.md`, `docs/design-tokens.md`, `ITEM_IDS_PLAN.md`
- `.github/workflows/ci.yml`, `scripts/build.sh`, `scripts/version.sh`, `scripts/smoke-test.sh`

**External**
- Go project layout — <https://github.com/golang-standards/project-layout>
- Go `embed` — <https://pkg.go.dev/embed>
- Tailscale tsnet — <https://tailscale.com/kb/1244/tsnet>
- Bubble Tea — <https://github.com/charmbracelet/bubbletea>
- Vue 3 — <https://vuejs.org>, Vite — <https://vitejs.dev>, Playwright — <https://playwright.dev>
- systemd service units — <https://www.freedesktop.org/software/systemd/man/systemd.service.html>
- OWASP ASVS — <https://owasp.org/www-project-application-security-verification-standard/>
- WCAG 2.2 — <https://www.w3.org/TR/WCAG22/>
- Conventional Commits — <https://www.conventionalcommits.org>
- Calendar Versioning — <https://calver.org>
- IEEE 29148 (requirements engineering), ISO/IEC 25010 (software quality model)
