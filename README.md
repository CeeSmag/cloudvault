# CloudVault

A self-hosted personal cloud and web file manager for Linux, in one Go binary: the web app, the
server, a terminal dashboard, an embedded Tailscale node for remote access, a tray icon and a
self-installer. VaultDrive is its desktop client.

## Install and first run

```bash
cloudvault
```

- Started from outside your `PATH`, it offers to install itself (recommended: `~/.local/bin`, or
  system-wide `/usr/local/bin` with the `cloudvault` systemd service).
- On first launch, and after Reset All Settings, it asks for a master password (at least 8
  characters) before it serves any file.
- The service and the tray always run the installed copy, `~/.local/lib/cloudvault/cloudvault`.
  Opening the dashboard updates that copy when you launched a newer build, and repairs the service
  and the command links.

## The dashboard

`cloudvault` with no flags opens it. Three tabs:

1. **Monitor**: the machine and the service, Tailscale status, and live network and disk graphs.
2. **First-Time Setup**:
   - `[1]`–`[6]` the setup steps: master password, storage folder, start the server (`s`), start at
     boot, Local Network Access (listen address and ufw firewall), Remote Access (Tailscale, with a
     QR-code login; `t`).
   - `[7]` Open Web App (`o`), `[8]` Restart Server (`r`), `[9]` Stop Server (`x`).
   - `[10]` Storage Limits, `[11]` Keep Deleted Files, `[12]` Trash, `[13]` Video Transcoding,
     `[14]` Junk File Filter, `[15]` Web App, `[16]` Diagnostics & Logs (`d`), `[18]` Upload
     Workers.
   - `[97]` Stop CloudVault and Exit (`Ctrl+Q`), `[98]` Reset All Settings, `[99]` Uninstall.
3. **Theme**: `[19]` spacing, `[20]` colour theme, `[21]` refresh rate, `[22]` display mode
   (Unicode, or plain symbols for the Linux console), `[23]` background, `[24]` transparent
   background.

Keys: `Tab` switches tabs, the arrows move, typing a number and `Enter` opens that row from
anywhere, `l` follows the service's journal, `+`/`-` change the refresh rate, `q` leaves the
dashboard (the service keeps running), `Ctrl+Q` stops the service and the tray and leaves.

Rows that need administrator rights ask for the sudo password first. Settings the server reads when
it starts restart a running server when saved; a row marked `not applied` waits for a restart. What
must not be stopped halfway, such as a start or a restart, goes on to its end when you leave or close
the terminal. When it fails, the dashboard says why, and `r` tries again.

## Remote access and the local network

- **Tailscale** (`[6]`): CloudVault runs its own Tailscale node, without root or a TUN device. Log in
  with the QR code or link shown in the terminal (also over SSH) or with an auth key. The device is
  always named `cloudvault` or `cloudvault-<suffix>`, which is how VaultDrive finds it. HTTPS uses
  automatic Let's Encrypt certificates on your tailnet.
- **Local network** (`[5]`): listen on `0.0.0.0:8080` (your network) or `127.0.0.1:8080` (this
  computer only), and allow or block the port in ufw.

## Configuration

`~/.config/couldvault-config.json` (the "could" spelling is the real file name). The dashboard
edits it; you rarely need to.

| Field | Default | Meaning |
|---|---|---|
| `master_password` | (asked on first run) | Argon2id hash of the master password |
| `listen_addr` | `0.0.0.0:8080` | where the server listens |
| `storage_dir` | `~/VaultStorage` | where files are kept |
| `storage_limit_mb` | `0` | cap on the storage folder; `0` = the free disk minus the reserve |
| `disk_reserve_mb` | `1024` | disk space always left free (at least 500) |
| `trash_ttl_days` | `30` | days before the trash is emptied |
| `ignore_os_junk` | `true` | hide `Thumbs.db`, `.DS_Store` and `._*`, and drop them on upload |
| `webapp_enabled` | `true` | serve the web app (the API and VaultDrive work either way) |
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
cloudvault config show|get|set|path   # Inspect or update config (secrets are always redacted)
cloudvault completion bash|zsh|fish   # Print shell completions
man cloudvault                        # Full cloudvault(1) manual page
```

Installing CloudVault automatically installs the `cloudvault(1)` man page, desktop entry, SVG icon, and Bash/Zsh/Fish completions into XDG user dirs (`~/.local/share/...`) or FHS system dirs (`/usr/local/share/...`). Local CLI and dashboard IPC uses a `0600` Unix domain socket (`$XDG_RUNTIME_DIR/cloudvault/control.sock`) with `SO_PEERCRED` UID verification and HMAC Bearer auth, falling back to loopback HTTP if unavailable. An Arch Linux `PKGBUILD` is provided in [`packaging/arch/PKGBUILD`](packaging/arch/PKGBUILD).

## Web app and API

The web app has grid and list views, search, resumable uploads with checksums, a trash with restore,
and built-in viewers: images, video (streamed, transcoded on the fly with GPU acceleration), PDF and
a text editor. The full API, for VaultDrive and other clients, is in
[`docs/client-api.md`](docs/client-api.md); the security model is in [`SECURITY.md`](SECURITY.md).

## Development

Go (version in `go.mod`) and Node.js 20+. `scripts/build.sh` builds the web app and the binary into
`./cloudvault`. The commands, tests and project map are in [`CLAUDE.md`](CLAUDE.md), and the rules
every change follows in [`RULES.md`](RULES.md).

## License

[MIT](LICENSE)
