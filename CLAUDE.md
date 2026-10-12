# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

Read `HANDOFF.md` first: it holds the server/client contract shared with the VaultDrive repo and short cross-repo notes.

CloudVault is a self-hosted web file manager that ships as one Go binary. The binary contains the Vue web UI (embedded with `go:embed`), a btop-style terminal dashboard, an embedded Tailscale node (tsnet), a system-tray icon and a self-installer. The default branch is `main` (renamed from `master` on 2026-10-12; there is no `master` any more).

## Commands

Requires Go (version in `backend/go.mod`, currently 1.27) and Node.js 20+.

```bash
scripts/build.sh                 # npm ci + vite build into backend/ui/dist, then go build -> ./cloudvault
scripts/build.sh --backend       # Go binary only, reuses backend/ui/dist

# Backend (run inside backend/)
gofmt -l .                       # must print nothing
go vet ./...
go test -race ./...              # CI uses -race -short (-short skips the slow TUI test)
go test -race -run TestName ./...   # a single test
go run honnef.co/go/tools/cmd/staticcheck@latest ./...   # CI also runs this and govulncheck

# Frontend (run inside frontend/)
npm run lint && npm run type-check && npm test && npm run build && npm run check:bundle
npx vitest run src/stores/files.test.ts     # a single test file
npm run dev                      # Vite on :5173, proxies /api and /files to the Go server

# Browser tests for the web app (run inside frontend/, after scripts/build.sh)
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

- `backend/main_test.go` `TestMain` points HOME, XDG_* and TMPDIR at a temp dir, clears DISPLAY/WAYLAND_DISPLAY/SUDO_USER, and replaces the package-level hooks `runPrivileged`, `runPrivilegedOutput`, `systemctlQuery`, `stopTray`, `serviceUnitPath`, `systemCommandLink`, `ufwConfPath`, `ufwRulesPaths`. `checkIsolated()` aborts the run if a config path is outside the temp home.
- Any new code that runs sudo, systemctl, ufw or writes system paths must go through such a package-level variable, and that variable must be stubbed in `TestMain`.
- In tests use `ListenAddr: "127.0.0.1:1"`, never the default `0.0.0.0:8080`.
- Both dashboards are tested with a fake backend behind the `dashBackend` interface: `bt_fake_test.go` for the current one (drive the model directly with `btPress`/`btType`, read frames with `btFrameOf`), `tui_fake_test.go` for the legacy one.

## Architecture

**Single binary, several modes** (`backend/main.go`): `--tray` runs the tray icon, `--install` runs the installer, `--server` (or passing `--password`) runs the HTTP server headless (that is how the systemd unit runs it), and with no flags it opens the Bubble Tea terminal dashboard (`--legacy-tui` opens the previous one) after the self-install prompt and first-time master-password setup (`setup.go`; there is no built-in password). CLI flags override values from the JSON config (`config.go`, file `~/.config/couldvault-config.json`; the "could" spelling is the real filename).

**HTTP server** (routes registered in `main.go`):
- `/api/login`, `/api/logout`, `/api/ping` (public identity check), `/api/session`.
- `/api/fs/*` goes to `dispatchFSAPI` (`fs.go`), and `/files/*` serves raw files with Range support. Both require auth. Every path is resolved inside the storage root, and `..`, NUL bytes and symlinks that escape the root are rejected.
- `/api/system/*` (health, logs, debug, Tailscale, reset) is served only to authenticated requests coming directly from the local machine. The dashboard uses it, and remote or proxied requests get 404.
- `/` serves the SPA from `backend/ui/dist`, with `ui/fallback` used when the UI was not built.
- `auth.go`: HMAC-signed `cv_session` cookie or Bearer/X-API-Key token. A per-IP throttle is shared by login and header passwords, and local requests are exempt. 401 bodies carry reason codes `no_password` and `bad_password`.
- `httpsec.go`: allowed methods per route, cross-site write rejection (403), CSP, no Server header, and generic JSON errors with a `request_id`. Responses must never reveal host details (absolute paths, OS info, raw errors); see `SECURITY.md`.
- Trash (`trash.go`): items are moved to `.trash/` with an `<id>.meta.json` manifest, and an hourly worker purges them after 30 days.

**Terminal dashboard** (`bt_*.go`, Bubble Tea v2 + lipgloss v2 + bubbles v2) is what runs with no flags. `bt_run.go` is the entry point (`runBubbleDashboard`), `bt_model.go` the single model for all six pages (`btView`), `bt_keys.go` the input (visible cursor, digits move the highlight; the mouse is never captured, so the terminal keeps text selection, and `btEnableAltScroll` in `bt_run.go` makes the terminal send arrow keys for wheel notches instead — every scrollable view goes through `scrollSurface`, so a new long page becomes keyboard- and wheel-scrollable by naming its offset there), `bt_panel.go`/`bt_layout.go`/`bt_widgets.go`/`bt_text.go`/`bt_theme.go` the look (the old dashboard's silhouette and palette, rebuilt on lipgloss), `bt_dashpage.go`/`bt_subpage.go`/`bt_netpage.go`/`bt_tspage.go`/`bt_diagpage.go` the pages, and `bt_modals.go`/`bt_login.go`/`bt_danger.go` the pop-ups. It talks to the same `dashBackend` as the old one and adds no new privileged path: `bt_exec.go` hands the terminal over for the sudo prompt and the journal viewer through the backend, and `bt_guard_test.go` fails the build if a `bt_*.go` file reaches for the old engine or runs a command itself.

**Legacy terminal dashboard** (`tui_*.go`, `dashboard.go`, ported from the VaultDrive Linux client's TUI engine) is kept behind `--legacy-tui` (or `legacy_tui` in the config) until the new one has proven itself, then deleted. `tui_app.go` holds the model, keys and menu dispatch ([1]–[6] First-Time Setup steps, [7]–[13] and [99] quick actions; the step indicators come from `setupSteps` in `tui_dashview.go`). `tui_canvas.go` is the frame engine and `tui_modals.go` the pop-ups (edit, confirm, typed, login). `tui_views.go` holds the sub-views (Local Network Access, Remote Access (Tailscale)), and `tui_dashview.go`/`tui_debugview.go` are the renderers. The UI only talks to the `dashBackend` interface (`tui_backend.go`), whose `realBackend` does all file, network, sudo and systemctl work. Sudo actions use `sudo -n` after `SudoReady`/`SudoAuth`, and `tui_data.go` runs the background collectors.

**Install and self-repair** (`install.go`, `selfheal.go`, `uninstall.go`): the service and tray always run the installed copy `~/.local/lib/cloudvault/cloudvault`, never the repo build. When the dashboard opens it installs a newer launched build there, restarts the service, rewrites a wrong `ExecStart`, repairs command links, and restarts the tray. `~/.local/bin/cloudvault` links to the repo build on purpose.

**Tailscale** (`tailscale.go`, `hostname.go`, `qr.go`): embedded tsnet with an interactive login flow. The hostname is always `cloudvault[-suffix]`, because VaultDrive clients find servers by that prefix.

**Other backend pieces**: `firewall.go` reads ufw state without sudo and toggles it with sudo. `tray*.go` is the fyne systray with Linux/other build tags. `thumbnail*.go` and `video.go` handle previews. `reset.go` handles Reset All, after which the server locks itself.

**Web app tests**: `npm test` runs the Vitest component and store tests (jsdom,
no browser); `src/test/helpers.ts` drives the same components at a phone and a
desktop width with real mouse and touch events. `npm run test:e2e` runs
Playwright against the real binary at three viewports (`frontend/e2e/`):
`e2e/serve.sh` starts a throwaway server with its own temp HOME, storage and
sample files, and `e2e/fixtures.ts` hides the per-device differences (double tap
vs double click, action sheet vs pointer menu, overflow menu vs toolbar). The
iPhone project runs on Chromium because Playwright's WebKit needs libraries
Arch/CachyOS does not ship (libicu74, libenchant-2-2, libflite1,
libmanette-0.2-0); install those and set `CLOUDVAULT_E2E_WEBKIT=1` to add the
real Safari engine as well.

**Frontend** (`frontend/src`): Vue 3 + TypeScript + Pinia + vue-router + Tailwind 4. `api/client.ts` is the single API client, `stores/` holds state (files, upload, auth, system, toast), and `views/` holds Explorer, Login and Trash. Vite builds into `backend/ui/dist` (not committed). A custom Vite plugin copies PDF.js cmaps, fonts and wasm into `dist/pdfjs`, so nothing loads from a CDN. Only `VITE_PUBLIC_*` env vars reach the bundle, and `check:bundle` fails if the built bundle contains host paths, internal addresses, tailnet names, secrets or source maps.

## Conventions

- On every implementation, you need to commit, build, and update bin (`scripts/build.sh` to update `./cloudvault`).
- Never commit real hostnames, IPs, emails or personal paths. Use placeholders such as `192.0.2.x`, `example.ts.net`, `user@example.com` and `test-password`.
- Before committing, run gofmt, go vet, `go test -race ./...`, the frontend checks and `scripts/build.sh`.
- After building, the running service still uses the old installed copy until the new build is copied to `~/.local/lib/cloudvault/cloudvault` and `sudo systemctl restart cloudvault` runs. Check the result with `/api/ping`, which reports the version.
- Update `CHANGELOG.md` and the README sections when user-visible behaviour changes.
