# CloudVault — Terminal-Executed Self-Hosted Web File Manager

CloudVault is a lightweight, zero-dependency, self-hosted personal cloud storage and web file manager. It compiles into a single, standalone static binary with an embedded modern Single Page Application (SPA), requiring **no Docker**, external databases, or runtime dependencies.

CloudVault features an interactive `btop`-style terminal management dashboard, a zero-config self-installation wizard, automated embedded Tailscale HTTPS mesh networking, and a full system uninstaller.

---

## 1. Quick Start & First-Time Execution

### Run Anywhere
Simply execute the single binary from any terminal:
```bash
cloudvault
```

### Self-Installation Wizard
When executed for the first time outside of standard system command paths, CloudVault automatically detects this and presents an interactive setup wizard:
```text
╭────────────────── CloudVault First-Time Setup & Installation ──────────────────╮
│ CloudVault is running from: ~/Downloads/cloudvault                             │
│ It is not yet installed into your system command PATH.                         │
│                                                                                │
│ Would you like to install CloudVault so you can run 'cloudvault'               │
│ from any terminal window (Bash, Zsh, Fish) on this system?                     │
│                                                                                │
│   [1] Install system-wide (/usr/local/bin/cloudvault) [Recommended]            │
│       Available to all users on this system (requires sudo)                    │
│                                                                                │
│   [2] Install for current user only (~/.local/bin/cloudvault)                  │
│       No sudo required • User-level installation                               │
│                                                                                │
│   [3] Run once without installing (Skip)                                       │
│                                                                                │
│   [4] Quit                                                                     │
╰────────────────────────────────────────────────────────────────────────────────╯
```
- **Option 1 [Recommended]**: Symlinks/installs to `/usr/local/bin/cloudvault`. Available system-wide and required for systemd background service execution.
- **Option 2**: Installs to `~/.local/bin/cloudvault` for single-user environments without requiring root permissions.
- **Option 3**: Skips installation and proceeds immediately into the dashboard.
- **Option 4 / 'q'**: Exits CloudVault immediately without making changes.

Once installed, simply open any terminal shell (Bash, Zsh, Fish) and type:
```bash
cloudvault
```

### Installed copy and self-repair
The service and the tray always run a fixed installed copy, `~/.local/lib/cloudvault/cloudvault`, never a build inside a project or download folder, so moving, renaming or deleting that folder cannot break the service. Every time the dashboard opens (and before `[3] Start the Server`) it:
- installs the launched build there when it is newer (and restarts a running service to apply it);
- rewrites the service unit if its `ExecStart` is not the installed copy, and clears a failed / start-limit state;
- re-points broken `cloudvault` command links and the tray's login entry to the installed copy;
- starts the service and tray again after `Ctrl+Q`, and starts the tray if it is not running.

`[3] Start the Server` reports a service that did not start (with the `journalctl` command to see why) instead of assuming success.

### Master Password
CloudVault has no built-in password. On the first run (and after **Reset All Settings**) the dashboard asks for a new master password (any length but not empty, typed twice) before anything else; the server refuses to start without one.

---

## 2. Interactive Terminal Dashboard (`btop`-Style)

Running `cloudvault` in any interactive terminal opens a rich `btop`-inspired terminal user interface (TUI) featuring live telemetry, colored status boxes, and one-key system management:

```text
╭─┐ CloudVault v2026.10.19.3 │ cloudvault-host │ Linux (8 Cores) │ Load: 0.27 │ 15:04:05 ┌────────────────────────────────────╮
╭─┐ CloudVault System ┌───┐ ● ONLINE ┌────────────────────╮  ╭─┐ Tailscale Mesh & Proxy ┌───┐ ● CONNECTED ┌────────────╮
│ CPU      [■■■■■■■■■■■■■■■■■■■■■■■■■■■]   12.5%          │  │ IP Addr  192.0.2.10 (WireGuard)                         │
│ RAM      [■■■■■■■■■■■■■■■■■■■■■■■■■■■]   39.7% (12.4G)  │  │ Endpoint https://cloudvault.example.ts.net              │
│ Disk     [■■■■■■■■■■■■■■■■■■■■■■■■■■■]   44.3% (931.5G) │  │ Proxy    127.0.0.1:8080 → Port 443 (TLS)                │
│ Storage  System 412.3 GB used │ 519.1 GB free          │  │ Peers    1 online: cloudvault [Embedded]                │
│          Vault  38.2 GB used │ 509.1 GB free           │  │ SSL Cert Active (Let's Encrypt / MagicDNS) ✓            │
│          Trash  1.2 GB · 14 items                       │  │ Traffic  ≤5M/s · 120s (WireGuard Mesh)                  │
│ Net      ▲ 340.0 KB/s   ▼ 1.2 MB/s                      │  │                                                         │
│ Daemon   PID 4242 │ Port 127.0.0.1:8080                 │  │                                 ⡇                       │
│ Uptime   System: 3d 04h 05m │ App: 01h 02m 03s          │  │ ⣤⣤⣤⣤⣤⣤⣤⣀⣀⣀⣀⣀⣀⣀⣀⣀⣀⣀⣀⣀⣀⣀⣤⣤⣤⣤⣤⣤⣤⣤⣤⣤⣧⣄⣀⣀⣀⣀⣀⣀⣀⣀⣀⣀⣀⣀⣀⣀⣠⣤⣤⣤⣤⣤⣤ │
│                                                         │  │ Status   Serving Remote HTTPS Mesh                      │
╰─┘ cloudvault.service └──────────────────────────────────╯  ╰─┘ wireguard mesh └──────────────────────────────────────╯
╭─┐ First-Time Setup ┌───┐ ● 6/6 ready ┌───────────────────────────────────────────────────────────────────────────────╮
│ ❯ [1] Set Master Password                                                                                    [✓ Set] │
│   [2] Choose Storage Folder                                                                       [✓ …/VaultStorage] │
│   [3] Start the Server                                                                                   [✓ Running] │
│   [4] Start Automatically at Boot                                                                             [✓ On] │
│   [5] Local Network Access                                                                          [○ This PC only] │
│   [6] Remote Access (Tailscale)                                                                        [✓ Connected] │
╰─┘ steps in order • ↑↓ move • ↵ open └────────────────────────────────────────────────────────────────────────────────╯
╭─┐ Quick Actions ┌───┐ [6 tools] ┌───────────────────────╮  ╭─┐ Settings ┌───┐ [7 options] ┌──────────────────────────╮
│   [7]  Open Web App       [o]                           │  │   [10] Storage Limits       [Max · 1 GB reserve]        │
│   [8]  Restart Server     [r]                           │  │   [11] Keep Deleted Files   [30 days]                   │
│   [9]  Stop Server        [x]                           │  │   [13] Video Transcoding    [Auto - AMD iGPU]           │
│   [12] Trash              [1.2 GB]                      │  │   [14] Junk File Filter     [ON]                        │
│   [16] Diagnostics & Logs [d · debug log OFF]           │  │   [18] Upload Workers       [Auto - 8 / 8 threads]      │
│                                                         │  │   [17] Reset All Settings   [Caution]                   │
│                                                         │  │   [99] Uninstall CloudVault [Danger]                    │
╰─┘ ↵ open • Tab next panel └─────────────────────────────╯  ╰─┘ ↵ open • [99] uninstall └─────────────────────────────╯
 ⠋ LIVE 1s │ [↑↓] Move [↵] Open [Tab] Panel [d] Diagnostics [o] Web [r] Restart [Ctrl+Q] Stop & Exit [q] Quit           
```

**Junk File Filter.** `[14]` opens a pop-up with ON and OFF and a short explanation. ON (the default) hides desktop junk (`Thumbs.db`, `.DS_Store`, files starting with `._`, ...) from lists and search and throws it away when it is uploaded; OFF stores and shows it like any other file. Choosing a different value saves it and restarts the server; files that are already stored are never deleted. The same setting is `ignore_os_junk` in the configuration file, and `--ignore-os-junk` / `--ignore-os-junk=false` override it for one run.

**Upload Workers.** `[18]` opens a pop-up with three choices: `[1]` **Evaluate System** (inspects CPU threads, storage drive rotational type, and network interface to display bottleneck analysis and optimal tuning), `[2]` **Automatic (Recommended)** (auto-evaluates and applies optimal concurrency on every server startup), and `[3]` **Manual Input** (allows setting custom workers bounded between `1` and the evaluator's detected safe hardware ceiling). Saving a changed value updates `upload_workers` and `upload_workers_mode` in the configuration file and restarts the server; clients and the web UI dynamically adapt their concurrency to match.

The dashboard is organized into four dedicated pages so system telemetry and menus never crowd each other:
1. **Monitor** (`1`): Real-time telemetry in two full panels — **CloudVault System** and **Tailscale Mesh & Proxy** with an expanded multi-row WireGuard throughput waveform.
2. **First-Time Setup** (`2`): The six setup steps (`[1]`–`[6]`) in sequential order with status badges and checklist indicators.
3. **Quick Actions & Settings** (`3`): Administrative tools and system settings in two balanced panels — **Quick Actions** (`[7]`, `[8]`, `[9]`, `[12]`, `[15]`, `[16]`) on the left and **Settings** (`[10]`, `[11]`, `[13]`, `[14]`, `[18]`, `[17]`, `[99]`) on the right.
4. **Theme** (`4`): Visual layout options — **`[19] Section Gap`** opens a slider pop-up (`0`–`10` spaces, default `2`) to adjust horizontal spacing between side-by-side panels and updates the dashboard immediately on save.

The layout adapts to the window: side-by-side panels on wide terminals, stacked panels on narrower ones, and a compact summary on small ones (below 40×10 only a "terminal too small" notice is shown; `q` still quits). The traffic graph on the Monitor page always shows the last 120 seconds, with its scale next to it (for example `≤5M/s · 120s`).

**Moving around.** `Tab` / `Shift+Tab` switches between the four pages (`Monitor` → `First-Time Setup` → `Quick Actions & Settings` → `Theme`). Inside pages with menus, one row is highlighted with `❯`: `↑`/`↓` (or `j`/`k`) move the highlight, `←`/`→` switch between the two panels on Page 3, `Enter` opens the item, and `Home`/`End` jump to the ends. Typing a number moves the highlight straight to that entry from anywhere on the dashboard — automatically navigating to its page (`1` jumps to Setup `[1]`, `8` jumps to Actions `[8]`, `19` jumps to Theme `[19]`, `99` jumps to Settings `[99]`) — and `Enter` opens it, so nothing happens by accident and nothing waits on a timer. The letter shortcuts in the table below still work from anywhere on the dashboard.

**Mouse and selection.** The dashboard never captures the mouse, so it stays the terminal's: dragging selects text on every page and copying it out works exactly as it does anywhere else. Nothing needs a click, since every entry has a number. The wheel and a two-finger gesture still scroll everything long — the live logs, the active streams and the report viewers — because the dashboard asks the terminal to turn wheel notches into arrow keys while it is open (DEC private mode 1007, restored on exit), which also means the scroll direction and speed are your terminal's, one line a notch. A terminal that does not do this leaves the keyboard: `↑`/`↓`, `PgUp`/`PgDn` and `Home`/`End` scroll the same views.

**Live Logs.** The page opens on the newest line and keeps following it, like `journalctl -f`: scroll up for older entries, `End` to come back to live, `Home` for the oldest line in the window. While you are scrolled up the lines you are reading stay put, however much arrives meanwhile, and the panel's bottom bar says `live` or `scrolled −12`. A line too long for the window wraps onto as many rows as it needs, set in by two spaces, so a long path or error is never cut off.

The dashboard is built with [Bubble Tea](https://github.com/charmbracelet/bubbletea).

### Dashboard Menu Options

The dashboard has three lists. **First-Time Setup** (`[1]`–`[6]`) is the order to set CloudVault up in; every step shows whether it is done: **green ✓** set, **red ✗** still needs to be set, **red ⚠** set but something is wrong (for example *Firewall blocks 8080* or *Not responding*), **grey ○** optional and not used. The panel title counts the finished steps (*5/6 ready*); when the window is short the lists scroll around the highlight instead of hiding entries, and the list without the highlight is the one that gives up rows first. **Quick Actions** (`[7]`, `[8]`, `[9]`, `[12]`, `[15]`, `[16]`) runs and checks the server, and **Settings** (`[10]`, `[11]`, `[13]`, `[14]`, `[18]`, `[17]`, `[99]`) changes how it behaves and holds the dangerous options. The two sit side by side on wide terminals and stack on narrower ones. No option appears in two lists or in a sub-menu as well.

**Storage rows.** In the *CloudVault System* panel, `Storage` has three lines. `System` is what the whole disk holds and has left (the disk the storage folder is on). `Vault` is what CloudVault's own files take and how much more it may use: the free disk space minus the reserve, or less when a storage limit is closer (see `[10] Storage Limits`), the same number VaultDrive reads as `upload_available_bytes`. `Trash` is what deleted files still take; it counts in `System` but not in `Vault`. Walking a big storage folder takes a while, so `Vault` and `Trash` are measured every 30 seconds (and again after the trash is emptied) and read `measuring…` until the first measurement is done. Sizes count in 1024s, like the `Disk` row.

| Key | Action | Description |
|---|---|---|
| `[1]` | **Set Master Password** | The web app password (masked pop-up, any length but not empty; applies after a restart). ⚠ when the running server still uses an older one. |
| `[2]` | **Choose Storage Folder** | The folder where files and the trash are kept. ✗ when it does not exist yet, ⚠ when it is not a folder or not writable. |
| `[3]` / `[s]` | **Start the Server** | Starts `cloudvault.service` (repairing the installation first). ⚠ when systemd says it runs but it does not answer. |
| `[4]` | **Start Automatically at Boot** | Turns `systemctl enable/disable cloudvault` on or off. |
| `[5]` | **Local Network Access** | Sub-menu: `[1]` who can connect (`0.0.0.0:8080` default = local network, `127.0.0.1:8080` = this computer only, shown as ○ optional); `[2]` allows or blocks the port in ufw (needs sudo): *allow* adds a rule for your home network only (tagged `cloudvault`), *block* lists and removes every rule that allows the port, after confirmation. ⚠ when the firewall blocks the port. |
| `[6]` / `[t]` | **Remote Access (Tailscale)** | Sub-menu: turn Tailscale on/off, log in (QR code or link), optional auth key, device name, HTTPS certificate, forget this device (see [below](#remote-access-tailscale-submenu-6)). ○ while Tailscale is off. |
| `[7]` / `[o]` | **Open Web App** | Opens the web app in your default browser (`xdg-open`). |
| `[8]` / `[r]` | **Restart Server** | Restarts `cloudvault.service`, e.g. after changing the password or storage folder. **No sudo**: the dashboard asks the server to restart itself (it sends the service, which runs as your user, `SIGUSR1`; the server shuts down cleanly and systemd starts it again, about 5 seconds). Only when that cannot work (the service is stopped, or an older version runs that does not know the request) does it fall back to `sudo systemctl restart`. Settings that apply at startup (`[10]`, `[13]`, `[14]`, `[15]`) restart the server the same way when saved; while a saved value is not in effect yet, its row shows `[not applied]` and this row `[r · restart to apply]`. If a restart fails, the footer says the value is saved but not in effect. |
| `[9]` / `[x]` | **Stop Server** | Stops `cloudvault.service`; start at boot is unchanged. |
| `[10]` | **Storage Limits** | How much of the disk CloudVault may fill. A pop-up explains it and offers three choices: `[1]` **Max Storage** (the default) lets the storage folder use the free disk space minus the reserve; `[2]` **Storage Limit** caps what the folder holds, its files and its trash together (e.g. `20GB`); `[3]` **Reserve Limit** is the disk space always kept free for the system (default 1 GB). Both sizes are at least 500 MB, and they are checked against the disk as it is now: a limit cannot be more than what is stored plus the free space minus the reserve, a reserve not more than the free space. A value out of range opens a warning that offers the nearest allowed one (`Esc` goes back to correct it); a limit below what is already stored, or a reserve that leaves the limit out of reach, asks first. When there is no room, uploads, copies and saves are refused with "storage is full" (`507 storage_full`); nothing is ever deleted. A file of any size is accepted while it fits. The badge shows the mode and turns amber when under 5% is left and red when full. Saving restarts the server. |
| `[11]` | **Keep Deleted Files** | Days files stay in the trash before they are removed for good (default 30). |
| `[12]` | **Trash** | Shows how much the trash holds and opens a pop-up that explains what the trash is, with two choices: `[1]` **Delete Trash** removes everything in it for good after you type `delete` (a running server does it itself; files that are not in the trash are never touched), and `[2]` **Restore Trash**, which is listed but does nothing yet. |
| `[13]` | **Video Transcoding** | Pop-up selector for on-the-fly HLS video transcoding with `dGPU`/`iGPU` detection: `[1]` **Automatic (Recommended)** prioritizes discrete GPU (`dGPU`) → integrated GPU (`iGPU`) → `CPU`, and `[2]` **Manual Encoder** lists only the GPUs actually available on the machine (e.g. `Nvidia dGPU`, `AMD dGPU`, `AMD iGPU`, `Intel iGPU`) plus `CPU`. |
| `[14]` | **Junk File Filter** | Pop-up with ON (default) and OFF: hide desktop junk such as `Thumbs.db` and `.DS_Store` and drop it on upload, or store and show it like any other file. Saving a changed value restarts the server. |
| `[18]` | **Upload Workers** | Pop-up with 3 choices: `[1]` **Evaluate System** (inspects CPU, drive, network), `[2]` **Automatic (Recommended)** (auto-evaluates and applies on every boot), and `[3]` **Manual Input** (bounded between `1` and the evaluator ceiling). Saving a changed value restarts the server. |
| `[19]` | **Section Gap** | Theme option on Page 4 (`Theme`): opens an interactive slider (`0` min to `10` max spaces, default `2`) controlling horizontal border padding between side-by-side panels. Saving updates the dashboard immediately. |
| `[16]` / `[d]` | **Diagnostics & Logs** | Health check (including Video Transcoding & FFmpeg verification), live logs, recent errors, active streams, detailed debug logging on/off, and saving a diagnostic report. |
| `[17]` | **Reset All Settings** | Danger: see [below](#remote-access-tailscale-submenu-6). |
| `[99]` | **Uninstall CloudVault** | Type `uninstall`, then press Enter to keep your files (or type `delete-storage`); the dashboard closes and the cleanup runs in the terminal. |
| `[l]` | **Follow the Logs** | Follows `journalctl -u cloudvault` in the terminal; `Ctrl+C` returns. |
| `[q]` | **Quit Dashboard** | Exits the terminal UI while keeping the web service active in the background. |
| `Ctrl+Q` | **Stop & Exit** | Stops the CloudVault service, closes the tray icon and exits the dashboard, after a warning and an `Enter` confirmation (`Esc` cancels). Startup at boot is **not** changed, and the next time the dashboard opens it starts the service and the tray again. Works from every dashboard screen, and from inside any pop-up. |
| `[m]` | **Refresh Now** | Re-reads the config and runs the probes again, instead of waiting for the next second. |
| `[?]` | **Keys** | Shows the navigation keys in the footer. |

**Pop-ups, not prompts.** Every setting and question opens as a pop-up over the live dashboard, which keeps updating underneath: values in an editor (secrets masked; `Enter` saves, `Esc` cancels without changes), toggles flash their result in the footer, `[5]` Local Network Access and `[6]` Remote Access are sub-views with their own menu, and dangerous actions ask for confirmation or a typed word. Only two things hand the terminal over: the **sudo password** prompt (when an action needs administrator rights and sudo has no cached credentials) and following the logs live with `[l]`. Both give the terminal back exactly as they found it.

### System tray icon

On a Linux desktop, CloudVault shows a tray icon with a **green dot** while the server answers and a **red dot** while it does not (checked every 3 seconds). Clicking the icon opens this dashboard in a terminal window (Konsole on KDE, Console or GNOME Terminal on GNOME); right-click for *Open web app* and *Quit tray icon*.

- Installing the systemd service adds `~/.config/autostart/cloudvault-tray.desktop`, so the tray starts at every login (`cloudvault --tray` starts it by hand). The full uninstaller removes it.
- **KDE Plasma** shows it out of the box. **GNOME** needs the *AppIndicator and KStatusNotifierItem Support* extension (enabled by default on Ubuntu).
- With no desktop session or no tray available, the tray exits quietly and is not retried until it is launched again.

---

## 3. Tailscale HTTPS Mesh Networking

CloudVault provides seamless zero-config remote access across your private Tailscale network (Tailnet) with valid HTTPS certificates:

- **In-Process tsnet Node**: CloudVault embeds Tailscale directly inside the process without needing root permissions, TUN adapters, or host daemons.
- **Tailscale HTTPS**: Exposes CloudVault over an encrypted, authenticated HTTPS domain (e.g. `https://cloudvault.example.ts.net`) with automatic Let's Encrypt certificates managed by Tailscale.
- **Zero Port Forwarding**: Access your files securely from your phone, laptop, or remote workstation without opening router ports.

### Remote Access (Tailscale) submenu (`[6]`)

The top line shows the login state: *Logged in as `<account>` (`<tailnet>`), IP …*, *Not logged in* or *Waiting for login approval*. When logged in, **Login method** shows how: *Auth key*, *QR code / web link* (Tailscale does not tell CloudVault which of the two was used), or *Web link (opened from the dashboard)* when the link was opened with `[o]`. A node that is online with an auth key counts as logged in; no login is asked for.

| Key | Action |
|---|---|
| `[1]` | **Turn Tailscale On / Off**: `tailscale_enabled` alone starts the node; no key needed. |
| `[2]` | **Log In (QR code or web link)**: the main way to log in. The running service requests a login link from Tailscale (usually 6–9 s; if none arrives in about 12 s the node retries with a forced login) and the dashboard shows it as a QR code with the link printed below, so it works over SSH and on headless servers. Scan it with the Tailscale app or the phone camera, or open the link, and approve the server. Keys: `q`/`Esc` cancel (the saved settings stay unchanged), `r` new link, `o` open in a browser (only with a desktop session). |
| `[3]` | **Log In with an Auth Key (optional)**: log in with a pre-authorized key instead. Not required. |
| `[4]` | **Device Name**: the name is always `cloudvault` or `cloudvault-<your name>` (VaultDrive finds the server by this prefix); you only type the part after it. |
| `[5]` | **HTTPS Certificate On / Off**: automatic Let's Encrypt certificates over port 443. |
| `[6]` | **Forget This Device (log in fresh)**: delete this server's Tailscale identity so it registers as a new device. |

- **Re-login overwrites the existing login.** When the server is already logged in, `[2]` (and saving a key with `[3]`) first warns that the current Tailscale identity is deleted and a new device registered, and continues only when you type `yes`. VaultDrive clients lose the connection until the new login completes; remove the old device in the Tailscale admin console, otherwise the new one may be named `cloudvault-1`.
- **Hostname rule:** input is lower-cased; spaces, dots and underscores become `-`; other characters are dropped; a typed `cloudvault-` prefix is not doubled; the full name is at most 63 characters. Blank keeps the current name, `-` returns to plain `cloudvault`. Older configs with a name lacking the prefix are fixed at startup (`myserver` → `cloudvault-myserver`, with a warning in the log). A new name applies when the node restarts; Tailscale adds `-1` if the name is already taken in the tailnet.
- **Reset All Settings** (dashboard `[13]`, type `reset` to confirm) deletes the config file (master password, port, storage path setting, upload and trash limits, Tailscale settings) and the Tailscale identity. Stored files, the trash and the installed program or service are **not** touched. A running service stops its Tailscale node first and then refuses all access until it is set up again (new master password) and restarted.

---

### Local network access

CloudVault listens on `0.0.0.0:8080` by default, so devices at home can open `http://<this-pc's-ip>:8080` (the dashboard's `[3] Start the Server` and `[5] Local Network Access` show the exact addresses). If a firewall is active, allow the port from your home network only, for example with ufw:

```bash
sudo ufw allow from 192.168.1.0/24 to any port 8080 proto tcp
```

The dashboard does this for you: `[5] Local Network Access` → `[2]`.

Local network access is **plain HTTP**: passwords and files are not encrypted on your Wi-Fi. Tailscale (above) is encrypted, connects directly when both devices are at home, and also works away from home. To allow only this computer, set `127.0.0.1:8080` in `[5]` → `[1]`. Reserve the PC's address in your router so it does not change.

## 4. Complete System Uninstaller (`[99]`)

To completely remove CloudVault and all associated components, select Option `[99]` from the dashboard. The uninstaller executes an automated cleanup:

1. **Systemd Service**: Stops, disables, and deletes `/etc/systemd/system/cloudvault.service`, followed by `systemctl daemon-reload`.
2. **Tailscale Proxy & Mesh**: Disconnects embedded node and resets legacy proxies if present.
3. **Tailscale Daemon**: Stops and disables `tailscaled.service` if present.
4. **Tailscale Package**: Uninstalls Tailscale via `pacman -Rns --noconfirm tailscale` (optional prompt).
5. **Command PATH Symlinks**: Removes binaries from `/usr/local/bin/cloudvault` and `~/.local/bin/cloudvault`.
6. **Configuration & Tailscale Cleanup**:
   - Removes configuration file (`~/.config/couldvault-config.json`).
   - Wipes embedded Tailscale credentials and node state (`~/.config/cloudvault-tsnet`).
   - **Storage Safety Guarantee**: The user's storage directory (`~/VaultStorage`, or `~/cloudvault` on older installs) is **strictly preserved by default**. To prevent accidental data loss, the user must explicitly type `delete-storage` when prompted; otherwise, all files remain untouched.

---

## 5. Web Application & Features

### Core Runtime & POSIX Metadata
- **Single Static Binary**: Built with Go and `//go:embed`, bundling the HTML, CSS, JavaScript and icons of the web UI into one portable executable.
- **POSIX Metadata Preservation**:
  - File uploads accept client-side timestamps (`mtime`) and apply them directly via `os.Chtimes`.
  - Copy and cut operations replicate original file permissions (`os.Chmod`) and timestamps.
  - Linux `syscall.Stat_t` extracts accurate `ctime`, `mtime`, and permission masks (`-rw-r--r-- (0644)`).

### Permanent Item IDs
- Every file and folder has a permanent, opaque ID (`item-ids`) that survives renames, moves, trash and restore and is never reused. It is stored on the item itself (extended attribute `user.cloudvault.id`) and indexed in `<storage>/.cache/index/items.db`, which can always be rebuilt from the folder. Listings, properties, search, tree, the answers of create/rename/move/copy/upload/trash/restore and the change feed carry `id` and `parent_id`.
- Requests can name an item by ID too (`ops-by-id`): `id`, `dest_parent_id`, `parent_id` and `ids` instead of paths, resolved by the server under its namespace lock, so a change queued offline ("rename item X") lands wherever X is now, also after a folder above it was renamed. If the index and the disk disagree (a change made on the server that the rescan has not seen yet) the answer is `409 id_stale` and nothing changes. See `docs/client-api.md` 4.16.
- A client that was away longer than the change journal reaches back (50,000 events) can ask for `changes?catchup=1` and get what changed from the index (`feed-catchup`) instead of listing everything again; when the index cannot vouch for the whole gap the answer is the usual `reset`.
- Limits: an editor on the server machine that saves by renaming a new file over the old one gives the file a new ID; copies made with tools that drop extended attributes (`rsync` without `-X`, some backups) renew the IDs; on a file system without user extended attributes the IDs last as long as the index does (`/api/ping` then lacks `item-ids-durable`).

### Security & Authentication
- **Single-Password Gate**: one master password; failed logins are rate limited per client.
- **Signed Session Cookies**: `HttpOnly`, `SameSite=Lax` (`Secure` over HTTPS) cookies signed with HMAC-SHA256; the 32-byte key is stored with `0600` permissions.
- **Strict Path Sandboxing**: every path is resolved inside the storage root; `..`, NUL bytes and symlinks escaping the root are rejected.
- **Method & CSRF protection**: each route accepts only its intended HTTP methods, and cross-site state-changing requests are refused.
- **No host disclosure**: generic JSON errors with a request ID, no server-identifying headers, no directory listings, no source maps; diagnostics endpoints are local-only.
- **Browser hardening**: strict Content-Security-Policy; user files opened directly are served in a sandbox so uploaded HTML/SVG cannot run scripts.
- See [`SECURITY.md`](SECURITY.md) for the security model and how to report issues.

### 30-Day Trash Lifecycle
- Trashing an item relocates it to `.trash/` alongside a `<id>.meta.json` manifest recording original path, deletion timestamp, and 30-day expiration timestamp.
- A background worker runs on startup and every hour to automatically purge expired items from disk.
- Trash Bin Inspector UI supports instant restoration to original folders or permanent deletion.

### Frontend Single Page Application (SPA)
- **Responsive Layout**: Fluid desktop and mobile layout with Grid View and List View toggles.
- **Top Navigation Bar**:
  - In-app **Back** and **Forward** buttons controlling internal folder navigation history.
  - Clickable interactive **Breadcrumbs** allowing one-click navigation up the directory tree.
  - **Dual-Mode Search System**: Toggle switch between **[ Directory Search | File Search ]**, real-time current folder filtering, and recursive subfolder search.
  - **Sorting Engine**: Sort by Name, Date Modified, Date Created, Size, and File Type with Ascending/Descending toggles.
- **Mouse & Touch Interaction**:
  - **Desktop**: Right-click context menus for canvas (New Folder, New File, Paste, Properties) and items (Open, Edit, Download, Copy, Cut, Rename, Move to Trash, Delete Permanently, Properties).
  - **Mobile Touch**: Long-press gesture (> 500ms with cancel on scroll) opening a responsive slide-up Bottom Sheet with large touch targets ($\ge 44\text{px}$).
- **Drag-and-Drop & Upload Drawer**:
  - Viewport-wide drag-and-drop dropzone indicator.
  - Floating upload drawer displaying real-time transfer speed (`MB/s`), completion percentage, transferred bytes, and an **Abort/Cancel** trigger.
- **Integrated Viewers & Editors**:
  - **Image Lightbox**: PNG, JPEG, GIF, WebP, SVG with zoom in/out, 90° rotation, keyboard arrow navigation, and sibling cycling.
  - **Video Player**: Universal HTML5 + HLS (`hls.js` / native iOS Safari `.m3u8`) player with direct byte-range streaming (`206 Partial Content`), on-the-fly VOD HLS segment generation with instant seeking for `.mkv`/`.avi`/`.mov`, embedded MKV WebVTT subtitles, and automatic/manual GPU hardware acceleration (`nvenc`, `vaapi`, `qsv`, `cpu`).
  - **PDF Reader** (PDF.js, works on phones): all pages with continuous scrolling, page number / previous / next, search inside the document with highlighted matches, zoom (buttons, fit width/page, pinch), rotate, selectable text and links, password-protected PDFs, and it reopens at the last page read.
  - **Text & Code Editor**: Monospace editor for `.txt`, `.md`, `.json`, `.log`, `.js`, `.py`, `.sh`, `.yml`, etc., with word-wrap toggle and `Ctrl+S` save support.
  - **Trash Bin Inspector**: Review deleted items, days remaining until auto-purge, restore items to original paths, or empty trash.

---

## 6. Persistent Configuration (`~/.config/couldvault-config.json`)

All configuration is stored dynamically in `/home/[user]/.config/couldvault-config.json` and auto-reloaded:

```json
{
  "master_password": "your-secure-password",
  "listen_addr": "0.0.0.0:8080",
  "storage_dir": "/home/user/VaultStorage",
  "trash_dir": "/home/user/VaultStorage/.trash",
  "storage_limit_mb": 0,
  "disk_reserve_mb": 1024,
  "trash_ttl_days": 30,
  "tailscale_enabled": true,
  "tailscale_auth_key": "",
  "tailscale_hostname": "cloudvault",
  "tailscale_https": true,
  "rescan_minutes": 5,
  "debug": false
}
```

| Field | Type | Description |
|---|---|---|
| `master_password` | String | Master password for web authentication. |
| `listen_addr` | String | Network address and listening port. Default `0.0.0.0:8080` (all networks); `127.0.0.1:8080` limits access to this computer. |
| `storage_dir` | String | Root directory for file storage (defaults to `~/VaultStorage`; an older `~/cloudvault` that already holds a storage keeps being used). |
| `trash_dir` | String | Directory where trashed files and metadata manifests are staged. |
| `storage_limit_mb` | Integer or size | The most the storage folder may hold (files and trash), in megabytes or as a size such as `"20GB"`. `0` (the default) is Max Storage: the free disk space minus the reserve. Otherwise at least `500`; a smaller or negative value is corrected when the file is read, with a warning in the log. |
| `disk_reserve_mb` | Integer or size | Free disk space that is never used, in megabytes (default `1024`, i.e. 1 GB), so a full storage folder cannot take the system down. At least `500`; a smaller value (including `0`) is raised to 500 with a warning. A value that is not a size falls back to the default. |
| `trash_ttl_days` | Integer | Retention window before trashed files are permanently auto-purged. |
| `tailscale_enabled` | Boolean | Whether embedded Tailscale node starts automatically. |
| `tailscale_auth_key` | String | Optional pre-authorized Tailscale key (login normally uses the QR code / link in `[6]` → `[2]`). |
| `tailscale_hostname` | String | Device name in your tailnet: `cloudvault` or `cloudvault-<suffix>` (the prefix is enforced). |
| `tailscale_https` | Boolean | Whether to expose auto-managed HTTPS certificates on port 443. |
| `rescan_minutes` | Integer | How often (default `5`) the server reads the folders that clients listed within the last hour again, to put files added, changed or removed directly in the storage folder (outside the API) into the change feed. `0` switches it off. The rescan works in small batches and waits while API requests run. With item IDs a `mv` made on the server is reported as one `rename` of the same item, and new files and folders get their ID. |
| `debug` | Boolean | Enables verbose diagnostic logging and telemetry. |

---

## 7. Optional CLI Overrides (Headless & Automation)

While running `cloudvault` interactively is recommended, command-line flags remain available for headless scripts, Docker containers, and CI/CD pipelines:

```bash
cloudvault --password "your-password" --addr ":8080" --dir "~/VaultStorage"
```

| Flag | Default | Description |
|---|---|---|
| `--dashboard` | `false` | Force open the interactive terminal dashboard. |
| `--server` | `false` | Run directly in headless web server mode (bypasses dashboard). |
| `--tray` | `false` | Show the server status icon in the desktop system tray. |
| `--install` | `false` | Force execute the PATH self-installation wizard. |
| `--no-install` | `false` | Skip self-installation checks. |
| `--password` | `~/.config/couldvault-config.json` | Master password override for single-gate web access. |
| `--addr` | `:8080` | Network address and listening port. |
| `--dir` | `~/VaultStorage` | Host OS directory where files are stored. |
| `--trash-dir` | `<dir>/.trash` | Staging path for trashed files with 30-day retention. |
| `--storage-limit` | `0` | The most the storage folder may hold, e.g. `20GB` (a bare number is megabytes); `0` is Max Storage. At least `500MB` otherwise. |
| `--disk-reserve` | `1GB` | Free disk space that is never used, e.g. `1GB`; at least `500MB` (smaller values are raised, with a warning). Files of any size are accepted while they fit. |
| `--debug`, `--livedebug` | `false` | Enable verbose diagnostic logging (opens live streaming logs directly in dashboard mode). |

---

## 8. REST API Specification

> [!NOTE]
> For the complete API reference, parameter schemas, resumable upload protocols, concurrency rules, and client implementation guides, see the dedicated **[Client Application Developer Guide](docs/client-api.md)**.

### Authentication Endpoints
- `GET /api/ping` (no authentication): `{"app":"cloudvault","version":"…","commit":"…","auth_required":true,"vault_id":"…","features":[…]}` (`vault_id` with `item-ids`). Discovers server identity and negotiated capabilities (`dir-etag`, `list-paging`, `os-junk-filter`, `resume-if-match`, `cut-no-overwrite`, etc.).
- `POST /api/login`: Authenticate with `{ "password": "..." }`, sets `cv_session` cookie and returns Bearer `token` with `expires_at`.
- `POST /api/logout`: Clears session cookie.
- `GET /api/session`: `200 {"authenticated":true,"expires_at":…}` with a valid session or Bearer token, `401` otherwise (lightweight check).

### File System API (Protected)
| Method | Endpoint | Description |
|---|---|---|
| `GET` | `/api/fs/list?path=<DIR>` | Returns directory entries with metadata. Supports `?item_count=1` (opt-in child count), `?limit=N&cursor=str` (alphabetical pagination with `X-Next-Cursor`), and `ETag`/`If-None-Match` caching (304 Not Modified). Child directories carry `dir_etag` (`dir-etag`), a tag of the folder's own entry only: it changes when an entry is added, removed or renamed directly inside, not when a file inside is rewritten or something changes deeper down, so it must not be used to skip a tree. |
| `GET` | `/api/fs/changes?since=<seq>&epoch=<id>&wait=<s>` | Change feed (`changes-feed`): what changed after a sequence number, as `{epoch, seq, events, reset, more}`. Without `since` it only returns the current position; with `wait` (up to 30 s) it holds the request until something changes. `GET /api/fs/list` and `/api/fs/properties` send `X-CloudVault-Epoch` and `X-CloudVault-Seq`. The journal is kept in `<storage>/.cache/journal/changes.log`. |
| `GET` | `/api/fs/tree?path=<DIR>&limit=N&cursor=<path>` | Everything below a folder, depth first in name order, in pages (`X-Next-Cursor`; `tree-listing`). |
| `GET` | `/api/fs/properties` | Metadata of one item incl. `sha256`, `damaged` and `dir_seq` (`dir-seq`: highest change-feed seq at or below the item; `trash`/`cut`/`rename`/`permanent` accept `If-Dir-Seq` + `If-Dir-Epoch` and answer `412 dir_changed` when something inside changed). |
| `POST` | `/api/fs/batch` | Up to 500 `mkdir`/`rename`/`cut`/`copy`/`trash` operations in order, one result each (`batch-ops`); each operation behaves as its single route, may carry its own `key` (idempotent replay), `stop_on_error` skips the rest after a failure; honours `Idempotency-Key` as a whole. |
| `POST` | `/api/fs/stat` | Metadata of up to 200 paths in one request (`{"paths":[…]}` → `{"results":[{path, exists, entry}]}`; `batch-stat`). |
| `POST` | `/api/fs/upload` | Multipart file upload (file part named `files`) with client `mtimes` preservation and `conflict=overwrite\|rename\|skip`. Also supports chunked resumable uploads via `Upload-ID` and `Upload-Offset` with 24h idle expiry and double `If-Match` validation. Declare `Upload-Length` and `X-Checksum-Sha256` and the server refuses a short or damaged file (`422 size_mismatch` / `checksum_mismatch`) instead of publishing it. |
| `GET` | `/api/fs/checksum?path=<FILE>` | SHA-256 of a stored file (`?refresh=1` re-reads it to detect silent damage). Downloads carry `X-Checksum-Sha256` / `Repr-Digest` when it is recorded. |
| `POST` | `/api/fs/new` | Creates empty directory or file (`path`, `type`: "directory"\|"file", `content`). `new`, `mkdir`, `rename`, `copy`, `cut`, the trash routes and `permanent` accept an `Idempotency-Key` header (`idempotency-key`): repeating a request with the same key returns the first answer without doing it again, for 24 hours and across server restarts (`idempotency-persistent`). |
| `POST` | `/api/fs/rename` | Renames file or directory (`src`, `dest`); honors `If-Match` |
| `POST` | `/api/fs/copy` | Recursively duplicates file or folder tree with permissions and timestamps; honors `If-Match`. A copy onto an existing file replaces it and moves the old file to the trash (`replaced_trash_id`); onto an existing folder it is 409 `destination_exists`. |
| `POST` | `/api/fs/cut` | Moves file or folder (`src`, `dest`); guards against overwrite (409 `destination_exists` unless `"overwrite": true`). Supports batch moves (`paths`) with per-item status; honors `If-Match`. With `overwrite` the replaced item goes to the trash first and the answer names it (`replaced_trash_id`). |
| `POST` | `/api/fs/touch` | Sets an item's modification time on its own (`path`, `mtime_ms`, optional `atime_ms`); honors `If-Match` |
| `POST` | `/api/fs/trash` | Moves item to `.trash/` with 30-day retention manifest, or deletes it outright with `"permanent": true`; honors `If-Match` |
| `GET` | `/api/fs/trash` | Lists trashed items with deletion and expiration timestamps |
| `POST` | `/api/fs/trash/restore` | Restores trashed item back to original path (`id`) |
| `DELETE` | `/api/fs/trash` | Purges individual item (`?id=...`) or empties all trash (`?all=true`) |
| `DELETE` | `/api/fs/permanent` | Recursively removes file or folder directly from disk |
| `GET` | `/api/fs/raw?path=<FILE>` | Streams file content with HTTP Range byte streaming (`206 Partial Content`) |
| `GET` | `/api/fs/thumbnail?path=<FILE>` | Generates and streams downscaled image thumbnail with HTTP cache headers |
| `GET` | `/api/fs/content?path=<FILE>` | Reads raw text content for code/text editor |
| `POST` | `/api/fs/content` | Saves text content back to file (`path`, `content`) |
| `GET` | `/api/fs/search` | Queries file or directory names recursively (`query`, `mode`, `path`, `recursive`) |
| `GET` | `/api/fs/stats` | Returns total bytes used, file count, directory count, trash count and trash bytes |
| `GET` | `/api/fs/video/info?path=<FILE>` | Probes video stream metadata (duration, codecs, pixel format, subtitle tracks, faststart status) |
| `GET` | `/api/fs/video/hls/index.m3u8?path=<FILE>` | Generates on-the-fly VOD HLS playlist (`.m3u8`) for universal mobile & desktop playback |
| `GET` | `/api/fs/video/hls/segment?path=<FILE>&seg=<N>` | Generates and serves on-demand MPEG-TS HLS segment `<N>` with instant `-ss` seeking |
| `DELETE` | `/api/fs/video/hls?path=<FILE>` | Stops an active HLS transcode session and cleans up temporary segment cache |
| `GET` | `/api/fs/video/subtitles?path=<FILE>&track=<N>` | Extracts embedded text subtitles (`srt`, `ass`, `vtt`) on the fly as WebVTT |
| `GET` | `/api/fs/video/stream?path=<FILE>` | Fragmented MP4 pipe stream |

### WebDAV (removed)
WebDAV at `/dav/` was removed on 2026-10-19. Every method on `/dav` answers `404` with a JSON `not_found`. Mounted drives and rclone no longer work; use the web app, VaultDrive or the JSON API above. The reason is integrity: WebDAV was the one write path without length or checksum checks, so an interrupted `PUT` could leave a truncated file.

### System & Diagnostics API (local only)
These endpoints serve the terminal dashboard. They require authentication **and** a direct request from the
same machine (loopback, no proxy headers); requests through Tailscale, a reverse proxy or the network get `404`.

| Method | Endpoint | Description |
|---|---|---|
| `GET` | `/api/system/health` | Health summary for local monitoring |
| `GET` | `/api/system/debug` | Doctor report (sanitised) |
| `POST` | `/api/system/debug` | Toggle verbose debugging (`{"verbose": true}`) |
| `GET` | `/api/system/logs` | In-memory ring buffer of recent log entries |
| `POST` | `/api/system/logs/clear` | Clear the log buffer |
| `GET` / `POST` | `/api/system/tailscale` | Embedded Tailscale status (incl. `backend_state`, `auth_url`, `login_name`, `tailnet`) / update auth key, hostname (normalised to the `cloudvault` prefix; the saved name is returned), HTTPS, reset node |
| `POST` | `/api/system/tailscale/login` | Start an interactive login (`{"force": true}` replaces an existing login; `{"cancel": true}` stops it) |
| `POST` | `/api/system/reset` | Reset all settings (config file and Tailscale identity) and lock the server until it is set up again |

### Errors
Every response carries an `X-Request-ID` header. Errors are JSON:
```json
{ "error": "Failed to read directory", "request_id": "3f9c2a7e1b0d4c55" }
```
Messages are generic by design; the server log holds the details under the same request ID.

Some errors add a machine-readable `code`:

| Status | `code` | Meaning |
|---|---|---|
| `401` | `no_password` | No credentials were sent (no `Authorization`, `X-CloudVault-Token`, `X-API-Key` or `cv_session` cookie). |
| `401` | `bad_password` | Credentials were sent but did not match. |
| `429` | `rate_limited` | Too many wrong passwords from this IP; retry after the `Retry-After` seconds. |

Wrong passwords on `/api/login` and in API headers (`Bearer`, `X-CloudVault-Token`, `X-API-Key`) all count towards one limit of 10 per minute per IP. Requests made directly from the server machine itself (the dashboard) are not throttled; requests through a proxy are.

---

## 9. Building from Source & Testing

### Repository layout
```text
cmd/cloudvault/  Main application entrypoint and embedded UI assets (ui/dist)
internal/        Domain packages: api, auth, config, diag, storage, system, tailscale, tray, tui
web/             Vue 3 + Vite + Tailwind single-page app (builds into cmd/cloudvault/ui/dist)
web/e2e/         Playwright browser tests (PC, Android and iPhone viewports)
scripts/         build.sh, smoke-test.sh, status.sh
docs/            Client API reference (client-api.md) and design tokens (design-tokens.md)
RULES.md         Mandatory Go architecture, domain-driven structure, and coding rules
```

See [RULES.md](RULES.md) for architecture rules, standard layout specifications, domain-driven guidelines, and Go coding standards.

### Build
Requires Go 1.27+ and Node.js 20+:
```bash
scripts/build.sh            # builds the UI, then the binary at ./cloudvault
scripts/build.sh --backend  # rebuild only the Go binary
```

### Test
```bash
go vet ./... && go test -race ./...                         # Go unit/integration tests
(cd web && npm run lint && npm run type-check && npm test)
scripts/smoke-test.sh                                       # end-to-end HTTP smoke test against ./cloudvault
```

#### Browser tests for the web app
The web interface is also driven in a real browser at three screen sizes — a PC
(1440x900, mouse and keyboard), an Android phone and an iPhone (touch, no
hover) — against the built binary, covering sign-in, browsing, search, sorting,
both view modes, selection, copy/cut/paste, rename, trash and restore,
uploads with conflicts, every preview type, the editor and the responsive
layout:
```bash
scripts/build.sh                                # the tests use the built binary
(cd web && npx playwright install chromium)     # once
(cd web && npm run test:e2e)                    # all three devices
(cd web && npm run test:e2e:phone)              # phones only
```
The test server runs with its own temporary HOME, storage and sample files, so
a real installation is never touched. Playwright's WebKit build additionally
needs `libicu74`, `libenchant-2-2`, `libflite1` and `libmanette-0.2-0`; with
those installed, `CLOUDVAULT_E2E_WEBKIT=1` adds a real Safari-engine run.

### Frontend development
```bash
go run ./cmd/cloudvault --server   # API on port 8080 (all networks)
(cd web && npm run dev)            # Vite dev server on :5173, proxies /api and /files
```

## License

[MIT](LICENSE)
