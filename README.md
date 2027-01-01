# CloudVault

A self-hosted personal cloud for Linux, in one Go binary: the server, a terminal dashboard, an embedded
Tailscale node for remote access, a tray icon and a self-installer. The web app for browsers is installed
from the dashboard and has a repository of its own, [cloudvault-web](https://github.com/CeeSmag/cloudvault-web).
VaultDrive is its desktop client.

## Install and first run

Fetch the finished program and start it. The first command picks the right one of two: `amd64` is for
ordinary computers, with an Intel or AMD processor, and `arm64` for a Raspberry Pi with a 64-bit system.

```bash
curl -fLo cloudvault "https://github.com/CeeSmag/cloudvault/releases/latest/download/cloudvault-linux-$(uname -m | sed 's/x86_64/amd64/; s/aarch64/arm64/')"
chmod +x cloudvault
./cloudvault
```

If `curl` is missing, install it first: `sudo apt install curl`, or with dnf, zypper or pacman.

This very first download is protected by the https of GitHub alone, and not by our signature: that one
CloudVault itself checks, from the first update on. To compare the fingerprint, `sha256sum cloudvault`
has to show the `sha256` that [release.txt](https://github.com/CeeSmag/cloudvault/releases/latest/download/release.txt)
names for your kind of computer.

Once it is set up and you have logged in again, the command is:

```bash
cloudvault
```

- On a new computer it opens in the window **Set Up**: read what will happen, press Enter, choose the
  master password (at least 8 characters) and the disk for the files. It then installs itself with its
  service, starts, opens the firewall (ufw or firewalld) for the home network only, downloads the web
  app from github.com, installs the video tools with apt, dnf, zypper or pacman, and ends with the
  address and a code for the phone. Nothing is
  changed before that Enter. It opens there again after Reset All Settings. Start it as yourself and
  not with `sudo`: it asks for the password of the computer when it needs it.
- For scripts, which are asked nothing: `cloudvault config set master_password -` reads the password from
  standard input, then `cloudvault install`, `cloudvault service install` or `cloudvault serve`.
- The service and the tray always run the installed copy, `~/.local/lib/cloudvault/cloudvault`.
  Opening the dashboard updates that copy when you launched a newer build, and repairs the service
  and the command links.

Known limits:

- The service does not start from a home folder with a space, `=`, `%` or an apostrophe in its path.
- The ffmpeg of Fedora and openSUSE leaves out HEVC, which iPhones record. The full one comes from RPM
  Fusion (Fedora) and Packman (openSUSE); CloudVault adds no foreign package sources by itself.
- Where `sudo` remembers no password (`timestamp_timeout=0`) the dashboard cannot do what needs it. Use
  `cloudvault start` and `cloudvault service boot on` in a terminal, which ask each time.

## The dashboard

`cloudvault` with no flags opens it. Four pages:

1. **My Cloud**: whether it runs, how much room is left, the addresses, and what to do about what is
   wrong (`Enter` says why, `f` goes there). `[7]` Open in the Browser (`o`), `[8]` Restart
   CloudVault (`r`), `[9]` Stop CloudVault (`x`).
2. **Settings**:
   - `[1]` Master Password, `[2]` Files Folder, `[3]` Start CloudVault (`s`), `[4]` Start With the
     PC, `[5]` At Home (who can connect, and the firewall), `[6]` Away From Home (Tailscale, with
     a QR-code login; `t`).
   - `[10]` Storage Limits, `[11]` Keep Deleted Files, `[12]` Trash, `[13]` Video Playback, `[14]`
     Hide Junk Files, `[15]` Browser Access (installs the web app, switches browsers on and off, and
     removes it), `[16]` Health and Logs (`d`), `[17]` Set Up or Check
     (the window Set Up, which also shows whether all of it still works; `u`), `[18]` Files at Once,
     `[25]` Video Tools, `[26]` Stay Awake, `[27]` New Version (what is new, and installs it), `[28]`
     Look for Updates.
   - `[97]` Stop CloudVault and Exit (`Ctrl+Q`), `[98]` Reset All Settings, `[99]` Uninstall
     CloudVault.
3. **Monitor**: how hard the computer works, remote access, and graphs of the remote traffic and the
   disks.
4. **Appearance**: `[19]` spacing, `[20]` colour theme, `[21]` refresh rate, `[22]` display mode
   (Unicode, or plain symbols for the Linux console), `[23]` background, `[24]` transparent
   background.

Keys: `Tab` switches pages, the arrows move, typing a number and `Enter` opens that row from
anywhere, `/` finds a row by a word, `?` explains it, `l` follows the log, `+`/`-` change the refresh
rate, `q` leaves the dashboard (the service keeps running), `Ctrl+Q` stops the service and the tray
and leaves.

Rows that need administrator rights ask for the sudo password first. Settings the server reads when
it starts restart a running server when saved, or ask first; a row marked `Restart` waits for one.

What takes longer than a moment opens a pop-up by itself, with a bar; an update, a restart and the web
app show their steps, too. `Esc` hides it and the work goes on; `Enter` on the row brings it back. What
must not be stopped halfway, such as a start or a restart, goes on to its end when you leave or close the
terminal. When it fails, the pop-up says why, and `r` tries again.

## Updates

- Once a day the server asks github.com whether there is a new version. My Cloud, the top line and
  a yellow dot on the icon beside the clock then say so, and the desktop shows one notification for each
  version. Nothing is sent about you or your computer, but github.com sees its internet address.
  `[28]` Look for Updates, or `cloudvault config set update_check false`, switches this off.
- `[27]` New Version, or `cloudvault update`, says what is new and asks before it installs. Your cloud is
  gone for some seconds then. No password is needed, and a cloud that is off stays off.
- Only a version that is signed with the key of this project is taken, never an older one. When the new
  one does not start, or stops answering at once, the one before comes back by itself, also after a power
  cut. The icon beside the clock uses the new version from the next login on.
- A CloudVault that came with a package of the system, or that you built from its source, is not replaced:
  it says that there is a new version, and what to do.

## Remote access and the local network

- **Tailscale** (`[6]`): CloudVault runs its own Tailscale node, without root or a TUN device. Log in
  with the QR code or link shown in the terminal (also over SSH) or with an auth key. The device is
  always named `cloudvault` or `cloudvault-<suffix>`, which is how VaultDrive finds it. HTTPS uses
  automatic Let's Encrypt certificates on your tailnet. Log Out also removes a saved auth key.
- **Local network** (`[5]`): listen on `0.0.0.0:8080` (your network) or `127.0.0.1:8080` (this
  computer only), and open or close the port in ufw or firewalld.

## Configuration

`~/.config/couldvault-config.json` (the "could" spelling is the real file name). The dashboard
edits it; you rarely need to.

| Field | Default | Meaning |
|---|---|---|
| `master_password` | (asked in the window Set Up) | Argon2id hash of the master password |
| `listen_addr` | `0.0.0.0:8080` | where the server listens |
| `storage_dir` | `~/VaultStorage` | where files are kept |
| `storage_limit_mb` | `0` | cap on the storage folder; `0` = the free disk minus the reserve |
| `disk_reserve_mb` | `1024` | disk space always left free (at least 500) |
| `trash_ttl_days` | `30` | days before the trash is emptied |
| `ignore_os_junk` | `true` | hide `Thumbs.db`, `.DS_Store` and `._*`, and drop them on upload |
| `webapp_enabled` | `true` | let browsers in (the API and VaultDrive work either way) |
| `update_check` | `true` | look for a new version once a day, and tell you |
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
cloudvault webapp install|remove      # Install the web app, which lets browsers in, or remove it
cloudvault update [--check|--yes]     # Install a new version after a question, or only look for one
cloudvault config show|get|set|path   # Inspect or update config (secrets are always redacted)
cloudvault completion bash|zsh|fish   # Print shell completions
man cloudvault                        # Full cloudvault(1) manual page
```

Installing CloudVault automatically installs the `cloudvault(1)` man page, desktop entry, SVG icon, and Bash/Zsh/Fish completions into XDG user dirs (`~/.local/share/...`) or FHS system dirs (`/usr/local/share/...`). Local CLI and dashboard IPC uses a `0600` Unix domain socket (`$XDG_RUNTIME_DIR/cloudvault/control.sock`) with `SO_PEERCRED` UID verification and HMAC Bearer auth, falling back to loopback HTTP if unavailable. An Arch Linux `PKGBUILD` is provided in [`packaging/arch/PKGBUILD`](packaging/arch/PKGBUILD).

## Web app and API

The web app has grid and list views, search, resumable uploads with checksums, a trash with restore,
and built-in viewers: images, video (streamed, transcoded on the fly with GPU acceleration), PDF and
a text editor.

It is not part of the program: Set Up, `[15]` Browser Access or `cloudvault webapp install` downloads
it (about 3 MB, once) from github.com, which sees the internet address of the computer then, as with
every download. Each CloudVault knows the one version that goes with it, and its SHA-256 fingerprint:
any other file is thrown away. It lies in `~/.local/share/cloudvault/web/`, and a running server
notices without a restart when it is installed, replaced or removed. Until it is there, browsers get a
page that says so. After an update of CloudVault the web app of before goes on until you install the
new one.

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
