# CLAUDE.md

Guidance for AI agents working in this repository.

1. Read [RULES.md](RULES.md): the layout, the package rules, test safety, versions, `main` only.
2. Read [HANDOFF.md](HANDOFF.md): the server/client contract shared with the VaultDrive repos.

CloudVault is a self-hosted file manager in one Linux-only Go binary: the HTTP server, a terminal
dashboard, an embedded Tailscale node (tsnet), a tray icon and a self-installer. The web app has a
repository of its own, [cloudvault-web](https://github.com/CeeSmag/cloudvault-web).

## Commands

Go (version in `go.mod`).

```bash
scripts/build.sh                 # ./cloudvault

gofmt -l . && go vet ./... && go test -race ./...
go test -race -run TestName ./internal/api/
go run honnef.co/go/tools/cmd/staticcheck@latest ./...
go run golang.org/x/vuln/cmd/govulncheck@latest ./...
go tool dashygotui check internal/dashboard         # the dashboard library's rules

HOME="$(mktemp -d)" scripts/smoke-test.sh           # HTTP end to end against ./cloudvault
just e2e                         # browser tests of ../cloudvault-web against ./cloudvault (needs Node.js 24)
```

- How to work on CloudVault and the web app at once is in [README.md](README.md#cloudvault-and-its-web-app-at-once).
- Manual runs use a throwaway home and never port 8080 (the live service):
  `d=$(mktemp -d); env -i PATH="$PATH" TERM="$TERM" HOME="$d" XDG_RUNTIME_DIR="$d" ./cloudvault --no-install --password test-password --addr 127.0.0.1:8792`.
- Optional script and test variables are listed in `.env.example`.

## Where things are

- **Modes & CLI** (`cmd/cloudvault/`, `internal/cli/`): no args opens the dashboard, on a new computer in the window that sets it up (`system.NotSetUp`, `addons/setup_map.go`); `serve` / `--server` (or `--password`) runs the server with systemd `sd_notify` (`READY=1`, `WATCHDOG=1`, `RELOADING=1`, `STATUS=`), `SIGHUP` live config reload, and a `0600` `$XDG_RUNTIME_DIR/cloudvault/control.sock` Unix control socket (`SO_PEERCRED` + HMAC Bearer); `--tray`; `--install`; and operational subcommands (`status`, `start`, `stop`, `restart`, `reload`, `service`, `doctor`, `logs`, `tailscale`, `webapp`, `update`, `config`, `completion`, `install`, `version`, `help`). Flags override `~/.config/couldvault-config.json` (the "could" spelling is the real name), where the password is an Argon2id hash.
- **Linux Assets & Term Style** (`internal/assets/`, `internal/termstyle/`, `internal/config/xdg.go`): embeds `cloudvault(1)` (`docs/cloudvault.1`), `cloudvault.svg`, `.desktop` entry, and Bash/Zsh/Fish completions; honors `XDG_CONFIG_HOME`, `XDG_DATA_HOME`, `XDG_STATE_HOME`, `XDG_CACHE_HOME`, `XDG_RUNTIME_DIR`, and `NO_COLOR`. Systemd supports both system-wide `/etc/systemd/system/cloudvault.service` (default) and rootless `--user` units.
- **API** (`internal/api`, contract in `docs/client-api.md`; `ping_features_test.go` keeps its
  feature table in step with the code): `/api/fs/*` and `/files/*` need a session and resolve every
  path through `os.Root`; `/api/system/*` answers only authenticated requests from this machine
  (the dashboard), 404 otherwise. Sessions are HMAC-signed, bound to the password hash and
  revocable.
- **Storage & Atomics** (`internal/storage`, `internal/fsatomic`): `internal/fsatomic` centralizes atomic file writes (`WriteFileAtomic`) and directory `fsync`s (`SyncDir`). `internal/storage` owns trash with `.trash/<id>.meta.json` manifests, permanent item IDs (`itemindex`), instance-scoped upload sessions, and the change journal. Every change to the storage folder calls a `record*` helper from `journal_record.go` after it succeeded, or `TestJournal_EveryMutationPathRecordsOrIsListed` fails.
- **Dashboard** (`internal/dashboard`, on [dashygotui](https://github.com/CeeSmag/dashygotui),
  pinned in `go.mod`):
  - `dashboard.go` is the frame, with no app logic: the type names, `State` (the `Snapshot` that
    `Poll` fills, plus the `Service`, `Tailscale`, `Diag` and `Settings` interfaces), `Config`
    (services passed in `Config.Initial`), `Run`, the header, how a row stands (`Step`, `Applied`,
    `OnOff`), and `Rights` (`sudo -v` in the terminal first, when `NeedsSudo` says so).
  - What must not be stopped halfway is a `Job` with `MustFinish`; its commands run `detached`.
  - A message from below the dashboard names a row with a constant of `internal/rows`, never by its
    number; the dashboard fills it in, and the command line prints it through `rows.Plain`.
  - `addons/` holds one file per feature, `<name>_<kind>.go` (a window is `<name>_subpage.go` plus
    `<name>_<element>_sub<kind>.go`), and the map (`addons.go`, `*_map.go`), the only place rows
    are placed, numbered or given keys. Run `go tool dashygotui rules` before changing it.
  - What it knows and does lives in `internal/system`, `internal/tailscale`, `internal/diag`,
    `internal/config` (`DashboardStore`) and `internal/api/localapi`; their actions have the
    shapes `RunTask` and `modal.Edit.Save` take.
  - A change that adds one feature passes `go tool dashygotui check -changed -strict internal/dashboard`.
    A hook in `.claude/settings.json` runs the check after every edit. What the library lacks goes
    in `GAPS.md`, for the owner; never work around it.
  - Tests: `internal/dashboard/fakebackend` records every call; `dashtest` drives the dashboard
    (`d.Execs`/`d.FinishExec` for the sudo prompt and the journal); `TestAudit` draws every page,
    window, view and option at every size in Unicode and TTY mode.
- **Self-repair** (`internal/system/selfheal.go`, `unit.go`, `uninstall.go`): the service and tray
  run the installed copy `~/.local/lib/cloudvault/cloudvault`, never the repo build. Opening the
  dashboard installs a newer build there, fixes a wrong `ExecStart` and broken command links, and
  restarts what needs it. `~/.local/bin/cloudvault` links to the repo build on purpose.
- **Releases** (`internal/release`, `scripts/release.sh`, `.github/workflows/release.yml`,
  `docs/releasing.md`): `release.txt` lists the files of a version, under its Ed25519 signature;
  `release.Open` takes only what a key in `keys.pem` has signed. The private keys are the owner's:
  never ask for one, and make none but throw-away ones in tests.
- **Updates** (`internal/system/update.go`, `internal/release/look.go`): only the server's daily look and
  a look that the owner asks for go to GitHub; everybody else reads `release.FoundPath()`. The new
  program gets ready by itself (`cloudvault update --prepare`), so what it needs is its own affair. The
  version before has to be able to go on with every file that the new one writes while it starts.
- **Never change**, since every installed CloudVault relies on it: `version` in `/api/ping` without a login;
  `cloudvault.old` and `.tried` and what they mean; `--server` in the service file; what `cloudvault version`
  prints, and `update --prepare`; version numbers of this form that always rise; the form of `release.txt`, the
  names of the files in it, and where they are (`latest/download/`, `download/v<version>/`).
- **Tailscale** (`internal/tailscale`): the hostname is always `cloudvault[-suffix]`; VaultDrive
  finds servers by that prefix.
- **Web app** (`internal/release/web.go`, `internal/api/spa.go`): `release.Web` names the one version
  of cloudvault-web that this CloudVault installs, with its size and fingerprint; both come from the
  release page there. It lies in `$XDG_DATA_HOME/cloudvault/web/<version>/`. Until it is there, the
  server gives out the version of before or `internal/api/index.html`, which says that there is none.
  The CI job `webapp-e2e` installs it and runs its browser tests.

## After a change

Verify, commit on `main`, run `scripts/build.sh` (RULES.md sections 6 to 8). The live service keeps
the old installed copy until the new build is copied to `~/.local/lib/cloudvault/cloudvault` and
`sudo systemctl restart cloudvault` runs; `/api/ping` reports the running version.
