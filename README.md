# CloudVault

A self-hosted personal cloud for Linux, in one Go binary: the server, a terminal dashboard, an embedded
Tailscale node for remote access, a tray icon and a self-installer. The web app for browsers is installed
from the dashboard and has a repository of its own, [cloudvault-web](https://github.com/CeeSmag/cloudvault-web).
VaultDrive is its desktop client.

## Install and first run

Download the binary for your CPU architecture and run it. The first command selects the right one of two:
`amd64` for PCs and servers with an Intel or AMD CPU, and `arm64` for ARM hosts such as a Raspberry Pi with a
64-bit system.

```bash
curl -fLo cloudvault "https://github.com/CeeSmag/cloudvault/releases/latest/download/cloudvault-linux-$(uname -m | sed 's/x86_64/amd64/; s/aarch64/arm64/')"
chmod +x cloudvault
./cloudvault
```

If `curl` is missing, install it first: `sudo apt install curl`, or with dnf, zypper or pacman.

This first download is protected only by the HTTPS connection to GitHub, not by the release signature:
CloudVault verifies that signature itself, from the first update on. To verify the checksum, compare the
output of `sha256sum cloudvault` with the `sha256` of your architecture in
[release.txt](https://github.com/CeeSmag/cloudvault/releases/latest/download/release.txt).

After the setup and a new login to your desktop or shell, the command is:

```bash
cloudvault
```

- On a new host it opens in the **Setup Wizard**: read the summary, press Enter, set the master password
  (at least 8 characters) and select the disk for the storage directory. It then installs the binary and
  the systemd service, starts the service, adds a firewall rule (ufw or firewalld) for the LAN subnet
  only, downloads the web app from github.com, installs FFmpeg and Poppler with apt, dnf, zypper or
  pacman, and ends with the LAN URL and its QR code. Nothing is changed before you press Enter. The Setup
  Wizard opens again after Reset Configuration. Run CloudVault as your own user, not with `sudo`: it asks
  for the sudo password when it needs root privileges.
- Without a prompt, for scripts: `cloudvault config set master_password -` reads the password from
  standard input, then `cloudvault install`, `cloudvault service install` or `cloudvault serve`.
- The service and the tray icon always run the installed binary, `~/.local/lib/cloudvault/cloudvault`.
  Opening the dashboard updates that binary when you launched a newer build, and repairs the systemd unit
  and the symlinks of the command.

Known limits:

- The service does not start from a home directory with a space, `=`, `%` or an apostrophe in its path.
- The FFmpeg packages of Fedora and openSUSE are built without HEVC, the format of iPhone videos. A full
  build is in RPM Fusion (Fedora) and Packman (openSUSE); CloudVault adds no third-party repositories by itself.
- Where `sudo` does not cache credentials (`timestamp_timeout=0`), the dashboard cannot run privileged
  actions. Use `cloudvault start` and `cloudvault service boot on` in a terminal, which ask each time.

## The dashboard

`cloudvault` with no flags opens it. Four pages:

1. **Overview**: service status, free disk space, server URLs, and open issues with their fix under Action
   Required (`Enter` shows the details, `f` opens the row that fixes it). `[7]` Open Web App (`o`), `[8]`
   Restart Service (`r`), `[9]` Stop Service (`x`).
2. **Settings**:
   - `[1]` Master Password, `[2]` Storage Path, `[3]` Start Service (`s`), `[4]` Start on Boot, `[5]`
     LAN Access (listen address and firewall rule), `[6]` Tailscale (remote access, login with a QR code,
     URL or auth key; `t`).
   - `[10]` Storage Limits, `[11]` Trash Retention, `[12]` Empty Trash, `[13]` Transcoding, `[14]` Junk
     File Filter, `[15]` Web App (installs, enables, disables and removes it), `[16]` Diagnostics (health
     checks, errors, live log, active streams, report; `d`), `[17]` Setup Wizard (runs all setup steps, and
     verifies them later; `u`), `[18]` Upload Workers, `[25]` FFmpeg Tools, `[26]` Disable Sleep, `[27]`
     Update (release notes and installation), `[28]` Update Check.
   - `[97]` Stop Service and Exit (`Ctrl+Q`), `[98]` Reset Configuration, `[99]` Uninstall CloudVault.
3. **Monitor**: CPU, RAM, disks and network of the host, and graphs of the Tailscale I/O and the disk I/O.
4. **Appearance**: `[19]` spacing, `[20]` color theme, `[21]` refresh rate, `[22]` display mode
   (Unicode, or ASCII glyphs for the Linux console), `[23]` background, `[24]` transparent
   background.

[`CHANGELOG.md`](CHANGELOG.md) lists the names that these pages and rows had up to version 2027.1.1.12.

Keys: `Tab` switches pages, the arrows move, typing a number and `Enter` opens that row from
anywhere, `/` finds a row by a word, `?` explains it, `l` follows the log, `+`/`-` change the refresh
rate, `q` closes the dashboard (the service keeps running), `Ctrl+Q` stops the service and the tray icon
and closes the dashboard.

Rows that need root privileges ask for the sudo password first. Settings that the server reads only at
startup restart a running service when saved, or ask first; rows with a pending change show
`Restart required`.

Tasks that take longer than a moment open a pop-up with a progress bar; an update, a restart and the
installation of the web app also show their steps. `Esc` closes it while the task continues in the
background; `Enter` on the row shows it again. Tasks that cannot be canceled, such as a start or a restart,
run to completion even when you quit or close the terminal. When a task fails, the pop-up shows the error,
and `r` retries it.

## Updates

- The server checks the GitHub releases once every 24 hours. An available update is shown on the Overview
  page, in the top line and as a yellow dot on the tray icon, and the desktop shows one notification per
  version. No data is sent; GitHub sees only the public IP address. `[28]` Update Check, or
  `cloudvault config set update_check false`, turns this off.
- `[27]` Update, or `cloudvault update`, shows the release notes and asks for confirmation before it
  installs. A running service restarts, with a few seconds of downtime. No sudo password is needed, and a
  stopped service stays stopped.
- Only releases signed with the key of this project are installed, and never an older version. If the new
  version does not start or fails the health check, CloudVault rolls back to the previous version
  automatically, also after a power loss. The tray icon uses the new version from the next login.
- A CloudVault that was installed by a package manager or built from source is not replaced: it reports
  the available update and how to install it.

## Remote access and the local network

- **Tailscale** (`[6]`): CloudVault runs its own Tailscale node, without root or a TUN device. Log in
  with the login URL or its QR code shown in the terminal (also over SSH), or with an auth key. The
  hostname is always `cloudvault` or `cloudvault-<suffix>`, which is how VaultDrive finds the node. HTTPS
  uses automatic Let's Encrypt certificates on your tailnet. Log Out also deletes a saved auth key.
- **LAN** (`[5]`): listen on `0.0.0.0:8080` (all interfaces) or `127.0.0.1:8080` (localhost only), and add
  or remove the rule for the port in ufw or firewalld.

## Configuration

`~/.config/couldvault-config.json` (the "could" spelling is the real file name). The dashboard
edits it; you rarely need to.

| Field | Default | Meaning |
|---|---|---|
| `master_password` | (set in the Setup Wizard) | Argon2id hash of the master password |
| `listen_addr` | `0.0.0.0:8080` | listen address (IP address and port) |
| `storage_dir` | `~/VaultStorage` | storage directory |
| `storage_limit_mb` | `0` | maximum size of the storage directory; `0` = no limit: the free disk space minus the reserved disk space |
| `disk_reserve_mb` | `1024` | reserved disk space (at least 500) |
| `trash_ttl_days` | `30` | trash retention in days |
| `ignore_os_junk` | `true` | hide `Thumbs.db`, `.DS_Store` and `._*`, and skip them on upload |
| `webapp_enabled` | `true` | serve the web app (the API for clients such as VaultDrive is always available) |
| `update_check` | `true` | check the GitHub releases once every 24 hours |
| `tailscale_enabled` | `false` | run the Tailscale node |

Flags override the file:

```bash
cloudvault serve --password "test-password" --addr 127.0.0.1:8080 --dir ~/VaultStorage
```

`--dashboard`, `--server` (or `serve`), `--tray`, `--install`, `--no-install`, `--password`, `--addr`, `--dir`,
`--trash-dir`, `--storage-limit`, `--disk-reserve`, `--ignore-os-junk`, `--webapp`, `--debug`,
`--logs` (also `--live-logs`, `--livedebug`, `--live-debug`; opens the dashboard on the live log).

## Command-line interface & Linux integration

In addition to the interactive dashboard (`cloudvault`), operational subcommands work cleanly over SSH, in scripts, and in CI (all honor `NO_COLOR`, TTY detection, and `--json` where applicable):

```bash
cloudvault status [--json]            # Service, endpoint, storage, and Tailscale status
cloudvault start|stop|restart|reload  # Lifecycle control (reload sends SIGHUP with zero drops)
cloudvault service install --user     # Opt-in rootless systemd --user unit (default: system unit)
cloudvault doctor [--json]            # Live or offline storage, FFmpeg, and hardware diagnostics
cloudvault logs [-n 50] [-f] [--json] # Inspect server logs or follow systemd journal
cloudvault tailscale status|url|...   # Control embedded Tailscale remote access
cloudvault webapp install|remove      # Install or remove the web app
cloudvault update [--check|--yes]     # Check for updates, and install them after confirmation
cloudvault config show|get|set|path   # Inspect or update config (secrets are always redacted)
cloudvault completion bash|zsh|fish   # Print shell completions
man cloudvault                        # Full cloudvault(1) manual page
```

Installing CloudVault automatically installs the `cloudvault(1)` man page, desktop entry, SVG icon, and Bash/Zsh/Fish completions into XDG user dirs (`~/.local/share/...`) or FHS system dirs (`/usr/local/share/...`). Local CLI and dashboard IPC uses a `0600` Unix domain socket (`$XDG_RUNTIME_DIR/cloudvault/control.sock`) with `SO_PEERCRED` UID verification and HMAC Bearer auth, falling back to loopback HTTP if unavailable. An Arch Linux `PKGBUILD` is provided in [`packaging/arch/PKGBUILD`](packaging/arch/PKGBUILD).

## Web app and API

The web app has grid and list views, search, resumable uploads with checksums, a trash with restore,
and built-in viewers: images, video (streamed, transcoded on the fly with GPU acceleration), PDF and
a text editor.

It is not part of the binary: the Setup Wizard, `[15]` Web App or `cloudvault webapp install` downloads
it (about 3 MB, once) from github.com, which sees the public IP address of the host, as with every
download. Each CloudVault version is pinned to one version of the web app and its SHA-256 checksum: any
other file is discarded. It is stored in `~/.local/share/cloudvault/web/`, and a running server detects
without a restart when it is installed, replaced or removed. Until it is installed, browsers get a
placeholder page. After an update of CloudVault the previous web app stays in use until the matching
version is installed.

The full API, for VaultDrive and other clients, is in
[`docs/client-api.md`](docs/client-api.md); the security model is in [`SECURITY.md`](SECURITY.md).

## Development

Go (version in `go.mod`) is all you need: `scripts/build.sh` builds `./cloudvault`. The commands, tests
and project map are in [`CLAUDE.md`](CLAUDE.md), and the rules every change follows in
[`RULES.md`](RULES.md). How a release is made is in
[`docs/releasing.md`](docs/releasing.md). What comes later is in [`ROADMAP.md`](ROADMAP.md).

### CloudVault and its web app at once

You need Node.js 24 too, and both repositories side by side, `cloudvault` and `cloudvault-web`. In
`cloudvault-web`, after `npm ci`:

```bash
(cd ../cloudvault && scripts/build.sh)
npm run build
CLOUDVAULT_BIN=../cloudvault/cloudvault e2e/serve.sh    # http://127.0.0.1:8799, password: test-password
```

That is a CloudVault for tests, with an empty home and some sample files. It serves the web app that you have
just built, and never sees your real one. To see each change of the web app at once, leave it running and start
`CLOUDVAULT_URL=http://127.0.0.1:8799 npm run dev` in a second terminal. `just e2e` in `cloudvault` runs the
browser tests with both.

A change that needs both sides goes out in two steps: first a new version of `cloudvault-web`, then a CloudVault
that names it in `internal/release/web.go`.

## License

[MIT](LICENSE)
