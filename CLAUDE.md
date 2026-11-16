# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

Read `HANDOFF.md` first: it holds the server/client contract shared with the VaultDrive repo and short cross-repo notes.
Always follow [RULES.md](RULES.md) for mandatory Go project layout (`cmd/` and `internal/`), domain-driven packages (no generic `utils`), `%w` error wrapping, and `go test -race` concurrency standards.

CloudVault is a self-hosted web file manager that ships as one Go binary. The binary contains the Vue web UI (embedded with `go:embed`), a btop-style terminal dashboard, an embedded Tailscale node (tsnet), a system-tray icon and a self-installer. The default branch is `main` (renamed from `master` on 2026-10-12; there is no `master` any more) and it is the only branch.

## Commands

Requires Go (version in `go.mod`, currently 1.27) and Node.js 20+.

```bash
scripts/build.sh                 # npm ci + vite build into cmd/cloudvault/ui/dist, then go build -> ./cloudvault
scripts/build.sh --backend       # Go binary only, reuses cmd/cloudvault/ui/dist

# Go tests (run from repo root)
gofmt -l .                       # must print nothing
go vet ./...
go test -race ./...              # CI uses -race -short (-short skips the slow TUI test)
go test -race -run TestName ./...   # a single test
go run honnef.co/go/tools/cmd/staticcheck@latest ./...   # CI also runs this and govulncheck
go tool dashygotui check internal/dashboard              # the dashboard library's rules (CI runs it)

# Frontend (run inside web/)
npm run lint && npm run type-check && npm test && npm run build && npm run check:bundle
npx vitest run src/stores/files.test.ts     # a single test file
npm run dev                      # Vite on :5173, proxies /api and /files to the Go server

# Browser tests for the web app (run inside web/, after scripts/build.sh)
npm run test:e2e                 # PC + Android + iPhone viewports against ./cloudvault
npm run test:e2e:pc              # one device family only (also :phone)
npx playwright test e2e/files.spec.ts --project=android --reporter=line
npx playwright install chromium  # once; needs Playwright >= 1.60 on Node >= 24.16

# End-to-end HTTP test against ./cloudvault (port 8765, temporary storage)
HOME="$(mktemp -d)" scripts/smoke-test.sh
```

Run the binary for manual testing only with a throwaway HOME and a port that is not 8080 (8080 is the live service):
```bash
HOME=$(mktemp -d) ./cloudvault --no-install --password test-password --addr 127.0.0.1:8792
```

The browser tests drive the **built** binary, so `scripts/build.sh` has to run
after a frontend change or they test the previous bundle.

Optional env vars for scripts/tests are listed in `.env.example` (`CLOUDVAULT_OUT`, `CLOUDVAULT_BIN`, `CLOUDVAULT_TEST_PORT`, `CLOUDVAULT_TEST_VIDEO_DIR`, `CLOUDVAULT_SNAPSHOT_DIR`).

## Test safety (important)

Tests and manual checks must never touch the real system: `~/.config/couldvault-config.json`, the Tailscale state dir `cloudvault-tsnet`, the running `cloudvault` systemd service, sudo, systemctl, ufw, `/etc`, `/usr/local/bin` or the tray.

- Test packages use `TestMain` pointing HOME, XDG_* and TMPDIR at a temp dir, clearing DISPLAY/WAYLAND_DISPLAY/SUDO_USER, and stubbing privileged commands. `checkIsolated()` aborts the run if a config path is outside the temp home.
- Any new code that runs sudo, systemctl, ufw or writes system paths must go through such a package-level variable, and that variable must be stubbed in `TestMain`.
- In tests use `ListenAddr: "127.0.0.1:1"`, never the default `0.0.0.0:8080`.
- The dashboard is tested with the fake services of `internal/dashboard/fakebackend` (they record every call and never touch the system), driven by dashygotui's `dashtest` (`d.Press`, `d.Type`, `d.Tick`, `d.RequireContains`, and `d.Execs`/`d.FinishExec` for the sudo prompt and the journal that `Context.Exec` hands the terminal to, which are recorded, never run; see `internal/dashboard/addons/flows_test.go`). `TestAudit` draws every page, window, view and option at every terminal size, in Unicode and TTY mode.

## Architecture

**Single binary, several modes** (`cmd/cloudvault/main.go`, `cmd/cloudvault/server.go`): `--tray` runs the tray icon, `--install` runs the installer, `--server` (or passing `--password`) runs the HTTP server headless (that is how the systemd unit runs it), and with no flags it opens the terminal dashboard after the self-install prompt and first-time master-password setup (`setup.go`; there is no built-in password). CLI flags override values from the JSON config (`internal/config`, file `~/.config/couldvault-config.json`; the "could" spelling is the real filename), where the master password is stored as an Argon2id hash (`internal/config/password.go`).

**HTTP server & API** (`internal/api`):
- `/api/login`, `/api/logout`, `/api/ping` (public identity check), `/api/session`.
- `/api/fs/*` and `/files/*` (Range support). Both require auth. Every path is resolved inside the storage root and opened/statted through `os.Root` (`internal/storage/paths.go`), rejecting `..`, NUL bytes, and symlinks that escape the root without a TOCTOU window.
- `/api/system/*` (health, logs, debug, Tailscale, reset) is served only to authenticated requests coming directly from the local machine. The dashboard uses it, and remote or proxied requests get 404.
- `/` serves the SPA from `cmd/cloudvault/ui/dist`, with `cmd/cloudvault/ui/fallback` used when the UI was not built.
- `internal/auth`: HMAC-signed `cv_session` cookie or `Bearer`/`X-CloudVault-Token`/`X-API-Key` session token (with per-token random nonces, bound to the current master password hash, and revocable on `/api/logout`). A per-IP throttle is shared by login and header credentials (pruning stale IPs automatically), and local requests are exempt. 401 bodies carry reason codes `no_password` and `bad_password`.
- Hardening: allowed methods per route, cross-site write rejection (403), CSP, no Server header, and generic JSON errors with a `request_id` (all 5xx responses log their underlying cause with `request_id`). Responses must never reveal host details (absolute paths, OS info, raw errors); see `SECURITY.md`.
- Storage & Trash (`internal/storage`): items are moved to `.trash/` with an `<id>.meta.json` manifest, and an hourly worker purges them after 30 days.

**Change journal** (`internal/storage/journal*.go`, `listcache.go`, `rescan.go`): every change to the storage folder must call a `record*` helper from `journal_record.go` after the filesystem operation succeeded, or `TestJournal_EveryMutationPathRecordsOrIsListed` fails (a mutation that needs no event goes on its `unjournaled` list with a reason). The events feed `GET /api/fs/changes` (`internal/api/changes.go`), invalidate the listing-ETag cache and keep the rescan snapshots current; a failure path that may have left temp files calls `noteChurn`. The journal file is `<storage>/.cache/journal/changes.log`; a missing, damaged or uncleanly closed file starts a new epoch.

**Terminal dashboard** (`internal/dashboard/`, built on the [dashygotui](https://github.com/CeeSmag/dashygotui) library, pinned in `go.mod`) is what runs with no flags; `cmd/cloudvault/main.go` starts it with `dashboard.Run`. `internal/dashboard/dashboard.go` is the whole frame and holds no application logic: the short type names, `State` (the `Snapshot` that `Poll` fills, and the `Service`, `Tailscale`, `Diag` and `Settings` interfaces the features call), `Config` (which passes the services in `Config.Initial`, so they are never nil before the first poll), `Run`, the header, and `Privileged` with `privilegedHook`, the one way a privileged action runs (`sudo -v` through `Context.Exec` when `NeedsSudo` says so, then the action as a task). What CloudVault knows and does lives in the domain packages (`internal/system`, `internal/tailscale`, `internal/diag`, `internal/config`, `internal/api/localapi`), whose actions have the shapes the library wants: `func(context.Context) (string, error)`, or `func(context.Context, string) (string, error)` for `modal.Edit.Save`. `internal/dashboard/addons/` has one file per feature, `<name>_<kind>.go` (windows: `<name>_subpage.go` and `<name>_<element>_sub<kind>.go`), and the map, `addons.go` plus `<name>_map.go`, is the only place anything is placed, numbered or given a key. Follow the library's rules exactly (`go tool dashygotui rules`): a feature uses only the library and `dashboard` types, never a sibling file or a domain package; no `init()`, package state, `go` statements, colour literals or non-ASCII text. Run `go tool dashygotui check internal/dashboard` (CI runs it; a hook in `.claude/settings.json` runs it after every edit) and, for a change that adds one feature, `go tool dashygotui check -changed -strict internal/dashboard`. Where the library falls short, record it in `GAPS.md` and ask the owner; do not work around it.

**Install and self-repair** (`cmd/cloudvault/install.go`, `internal/system/selfheal.go`, `internal/system/unit.go`, `internal/system/uninstall.go`): the service and tray always run the installed copy `~/.local/lib/cloudvault/cloudvault`, never the repo build. When the dashboard opens it installs a newer launched build there, restarts the service, rewrites a wrong `ExecStart`, repairs command links, and restarts the tray. `~/.local/bin/cloudvault` links to the repo build on purpose.

**Tailscale** (`internal/tailscale`): embedded tsnet with an interactive login flow. The hostname is always `cloudvault[-suffix]`, because VaultDrive clients find servers by that prefix.

**Other backend pieces**: CloudVault is strictly Linux-only (no Windows or macOS code paths). `internal/system/firewall.go` reads ufw state without sudo and toggles it with sudo. `internal/tray/` is the Linux desktop systray (`fyne.io/systray` over D-Bus). `internal/storage/media.go`, `internal/api/media.go` and `internal/api/hls.go` handle image thumbnails and video streaming/transcoding. `internal/api/system.go` handles Reset All (`/api/system/reset`), after which the server rotates the session key and locks itself. Complete client API reference is in `docs/client-api.md`.

**Web app tests**: `npm test` runs the Vitest component and store tests (jsdom,
no browser); `src/test/helpers.ts` drives the same components at a phone and a
desktop width with real mouse and touch events. `npm run test:e2e` runs
Playwright against the real binary at three viewports (`web/e2e/`):
`e2e/serve.sh` starts a throwaway server with its own temp HOME, storage and
sample files, and `e2e/fixtures.ts` hides the per-device differences (double tap
vs double click, action sheet vs pointer menu, overflow menu vs toolbar). The
iPhone project runs on Chromium because Playwright's WebKit needs libraries
Arch/CachyOS does not ship (libicu74, libenchant-2-2, libflite1,
libmanette-0.2-0); install those and set `CLOUDVAULT_E2E_WEBKIT=1` to add the
real Safari engine as well.

**Web app** (`web/src`): Vue 3 + TypeScript + Pinia + vue-router + Tailwind 4. `api/client.ts` is the single API client, `stores/` holds state (files, upload, auth, system, toast), and `views/` holds Explorer, Login and Trash. Vite builds into `cmd/cloudvault/ui/dist` (not committed). A custom Vite plugin copies PDF.js cmaps, fonts and wasm into `dist/pdfjs`, so nothing loads from a CDN. Only `VITE_PUBLIC_*` env vars reach the bundle, and `check:bundle` fails if the built bundle contains host paths, internal addresses, tailnet names, secrets or source maps.

## Conventions

- On every implementation, you need to commit, build, and update bin (`scripts/build.sh` to update `./cloudvault`).
- **Version numbers are automatic** (`YYYY.M.D.N`, UTC date + the commit's number among that day's commits, see RULES.md section 7). Never type or edit a version. Verify, **commit, then build**: the build is stamped with the version of the commit it is built from, and a build before the commit is `-dirty`. `/api/ping` reports `version` and `commit`.
- **Work only on `main`. No branches, no worktrees, no merges, no pull-request merges, no rewriting pushed history** (RULES.md section 8). If a branch turns up, do not merge it.
- Never commit real hostnames, IPs, emails or personal paths. Use placeholders such as `192.0.2.x`, `example.ts.net`, `user@example.com` and `test-password`.
- Before committing, run gofmt, go vet, `go test -race ./...`, the web checks and `scripts/build.sh` (as a check); after committing, run `scripts/build.sh` again for the build you deploy.
- After building, the running service still uses the old installed copy until the new build is copied to `~/.local/lib/cloudvault/cloudvault` and `sudo systemctl restart cloudvault` runs. Check the result with `/api/ping`, which reports the version.
- Update `CHANGELOG.md` and the README sections when user-visible behaviour changes.
