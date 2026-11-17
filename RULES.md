# Rules

Mandatory for everyone who changes this repository, people and AI agents.

## 1. Layout

```text
cmd/cloudvault/   entrypoint: flags, bootstrap, mode dispatch, installer, first-run setup;
                  ui/dist is the embedded web bundle (built, not committed), ui/fallback its stand-in
internal/         all application code, one package per domain:
  api/            HTTP routes, handlers, middleware, security headers; api/localapi is the
                  dashboard's client of the local server
  auth/           sessions, tokens, rate limiting
  config/         the JSON config: load, save, normalise, migrate; the dashboard's settings store
  dashboard/      the terminal dashboard on dashygotui: dashboard.go (the frame) and addons/
  diag/           log buffer, health report, journal, diagnostics probes
  storage/        files, uploads, trash, item IDs, change journal (storage/junk: OS junk files)
  system/         service, unit, firewall, metrics, self-repair, uninstall, settings actions
  tailscale/      embedded tsnet node, login, status and actions
  tray/           desktop tray icon
web/              the Vue 3 + TypeScript app and its tests
scripts/          build.sh, version.sh, smoke-test.sh, status.sh
docs/             client-api.md (the API contract), design-tokens.md (the web palette)
```

- `cmd/` stays thin: parse, load, wire, start. Behaviour belongs in `internal/`.
- No top-level `pkg/`.

## 2. Packages

- Name a package for its domain. Never `utils`, `helpers`, `common`, `shared`, `misc` or `base`.
- One responsibility per package; dependencies go one way, never in a cycle. A sub-domain that
  stands alone gets a sub-package (`storage/junk`).
- The dashboard follows the dashygotui rules exactly (`go tool dashygotui rules`): `dashboard.go`
  holds no application logic, each feature is one file in `addons/`, and only the map places
  anything. What the dashboard knows and does lives in the domain packages. A missing library
  feature is written in `GAPS.md` and raised with the owner, never worked around.

## 3. Go code

- Wrap errors with context and `%w`: `fmt.Errorf("setting permissions on %s: %w", path, err)`.
  Inspect them with `errors.Is` / `errors.As`. Never drop one silently: a deliberate discard is
  `_ = f()` with a comment saying why.
- Domain failures are sentinel errors (`storage.ErrReserveExhausted`), mapped to JSON error codes
  in API responses (`not_found`, `destination_exists`, `insufficient_storage`).
- `gofmt -l .` prints nothing; `go vet ./...` and `staticcheck ./...` are clean.
- No mutable package-level state without a mutex or atomics.

## 4. Tests

- `go test -race ./...` passes (CI runs `-race -short`).
- Tests never touch the real system: `~/.config/couldvault-config.json`, `~/.config/cloudvault-tsnet`,
  the `cloudvault` service, sudo, systemctl, ufw, `/etc`, `/usr/local/bin` or the tray.
  - Each package that could reach them has a `TestMain` that points `HOME`, `XDG_*` and `TMPDIR`
    at a temporary directory, clears `DISPLAY`, `WAYLAND_DISPLAY` and `SUDO_USER`, and stubs every
    privileged command.
  - Code that runs sudo, systemctl, ufw or writes system paths does it through a package-level
    variable, and `TestMain` stubs it.
  - Network tests listen on `127.0.0.1:0` or use `127.0.0.1:1`, never `0.0.0.0:8080`.
- A behaviour change comes with its test.

## 5. Security and privacy

- API responses never reveal the host: no absolute paths, internal addresses, OS details, stack
  traces or raw errors. Errors over HTTP are generic and carry a `request_id`; the cause is logged.
- Never commit real hostnames, tailnet names, emails, IPs or passwords. Use `192.0.2.x`,
  `example.ts.net`, `cloudvault-host`, `user@example.com` and `test-password`.

## 6. Every change

1. `gofmt -l .`, `go vet ./...`, `go test -race ./...`, and `go tool dashygotui check internal/dashboard`.
2. For a web change: `(cd web && npm run lint && npm run type-check && npm test && npm run build && npm run check:bundle)`.
3. Commit (small, one concern, Conventional Commits: `feat:`, `fix:`, `refactor:`, `docs:`, `chore:`).
4. `scripts/build.sh`, so `./cloudvault` is the committed version.
5. Update `CHANGELOG.md` and `README.md` when what a user sees changes.

## 7. Versions

- A version is `YYYY.M.D.N`: the commit's UTC date, and its position among that day's commits on
  `main` (first-parent). Nobody types one: `scripts/version.sh` derives it, `scripts/build.sh`
  stamps it into the binary with the commit hash (`/api/ping` and the dashboard header show it).
- Build after committing; a build with uncommitted changes is `-dirty`, and a plain `go build` is
  `0.0.0-dev`. Never hard-code a version; tests never assert a real one.
- The version never signals compatibility. Clients read the `features` list of `/api/ping`; a
  contract change is announced there, in `CHANGELOG.md` and in `HANDOFF.md`.
- `web/package.json` has its own npm version; leave it alone.
- The count needs the full history: CI checks out with `fetch-depth: 0`.

## 8. Branches and history

- `main` is the only branch. Work on it directly: no feature branches, no worktrees, no merge
  commits, no pull requests. `git pull --ff-only`.
- Never rewrite pushed history (no force-push, no amending or rebasing a pushed commit): it would
  renumber the versions.
- If a branch turns up, do not merge it; delete it only when the owner says so.
