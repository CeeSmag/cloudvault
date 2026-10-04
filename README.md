# CloudVault — Terminal-Executed Self-Hosted Web File Manager

CloudVault is a lightweight, zero-dependency, self-hosted personal cloud storage and web file manager. It compiles into a single, standalone static binary with an embedded modern Single Page Application (SPA), requiring **no Docker**, external databases, or runtime dependencies.

CloudVault features an interactive `btop`-style terminal management dashboard, a zero-config self-installation wizard, native KDE Plasma / FreeDesktop system tray integration, automated Tailscale HTTPS mesh networking, and a full system uninstaller.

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

---

## 2. Interactive Terminal Dashboard (`btop`-Style)

Running `cloudvault` in any interactive terminal opens a rich `btop`-inspired terminal user interface (TUI) featuring live telemetry, colored status boxes, and one-key system management:

```text
╭── CloudVault System ───────────────────────────────────╮  ╭── Tailscale Mesh & Proxy ──────────────────────────────╮
│ CPU:  [████████░░░░░░░░░░░░░░░░░░░░░░░░]   24.2%       │  │ Mesh Status:     ● CONNECTED                           │
│ RAM:  [████████████░░░░░░░░░░░░░░░░░░░░]   31.5%       │  │ Tailscale IP:    100.64.0.10                        │
│ Disk: [████████████████░░░░░░░░░░░░░░░░]   45.8%       │  │ MagicDNS Domain: my-node.example.ts.net                │
│ Pool: 48.2 GB used / 512.0 GB total                   │  │ HTTPS Serve URL: https://my-node.example.ts.net        │
│ Net:  ▲ 14.2 MB/s   ▼ 88.6 KB/s                        │  │ Proxy Target:    127.0.0.1:8080 (Encrypted Proxy)      │
│ Status:  ● ONLINE                                      │  │ Active Devices:  3 Mesh Peers Connected                │
│ Systemd Service: Active (running) - PID 146572         │  │                  ● my-node [This PC]                   │
│ Uptime: 12d:35m:15s                                    │  │                  ● remote-laptop [Online]              │
│ CloudVault Uptime: 00d:15m:22s                         │  │ Tunnel Traffic:  ⡠⡀⢄⠔⡰⡡⢂⠔⡠⡀⢄⠔ [WireGuard Mesh]       │
╰────────────────────────────────────────────────────────╯  ╰────────────────────────────────────────────────────────╯
╭── Configuration & Quick Actions ───────────────────────────────────────────────────────────────────────────────────╮
│ [1]  Start CloudVault & Tailscale Services [Running: ● ONLINE] ✓                                                   │
│ [2]  Stop CloudVault & Tailscale Services (Close Port & Sever Access)                                              │
│ [3]  Set Master Access Password [●●●●●●●●] (Configured) ✓                                                          │
│ [4]  Download & Setup Tailscale (Pacman) [Installed: YES] ✓                                                        │
│ [5]  Configure Root Storage Directory [~/cloudvault] (Set) ✓                                                       │
│ [6]  Configure Ports & Tailscale HTTPS Proxy [127.0.0.1:8080 -> 443] ✓                                             │
│ [7]  Enable CloudVault Run on Startup [systemd: YES] ✓                                                             │
│ [8]  Enable Tailscale Run on Startup [systemd: YES] ✓                                                              │
│ [9]  Set Max Upload File Limit & Chunk Size [5000 MB]                                                              │
│ [10] Trash Bin Auto-Pruning Retention TTL [30 Days]                                                                │
│ [11] Toggle Desktop System Tray Integration [KDE Plasma: ON] ✓                                                     │
│ [12] Provision HTTPS / MagicDNS Certificates [Auto-Renew: ON] ✓                                                    │
│ [13] Apply Settings & Launch Web Application (or press Enter)                                                      │
│ [99] Uninstall CloudVault & Tailscale (Complete Cleanup)                                                           │
╰────────────────────────────────────────────────────────────────────────────────────────────────────────────────────╯

 [1] Start  [2] Stop  [3-13] Settings  [r] Restart  [o] Web  [99] Uninstall  [q] Quit 

[⠋ LIVE MONITOR ACTIVE] Refreshing 1s • Enter option [1-13, r, o, 99, q] or [Enter]:
```

### Dashboard Menu Options

| Key | Action | Description |
|---|---|---|
| `[1]` / `[start]` | **Start Services** | Launches `cloudvault.service` & `tailscaled.service`, opens the listening port, and restores the Tailscale HTTPS serve proxy. |
| `[2]` / `[stop]` | **Stop Services** | Halts `cloudvault.service` & `tailscaled.service`, closes the listening port, and severs remote Tailscale access. |
| `[3]` | **Configure Master Password** | Prompts securely to update the web login authentication password. |
| `[4]` / `[t]` | **Tailscale Download & Setup** | Installs Tailscale via `pacman` and authenticates node on your Tailnet. |
| `[5]` | **Configure Storage Directory** | Relocates the local folder where all files and trash are stored. |
| `[6]` | **Configure Listening Port** | Updates the network listening address (e.g. `127.0.0.1:8080`, `:8080`). |
| `[7]` | **CloudVault Autostart** | Toggles `systemctl enable/disable cloudvault.service`. |
| `[8]` | **Tailscale Autostart** | Toggles `systemctl enable/disable tailscaled.service`. |
| `[9]` | **Max Upload Limit** | Configures maximum multipart file upload threshold. |
| `[10]` | **Trash Bin Retention** | Configures auto-pruning TTL retention days. |
| `[11]` | **Desktop System Tray** | Toggles KDE Plasma D-Bus StatusNotifierItem integration dynamically. |
| `[12]` | **HTTPS / MagicDNS** | Provisions or auto-renews Tailscale HTTPS certificates. |
| `[13]` / `[0]` | **Apply & Launch Web App** | Applies configuration and opens web application or foreground monitor. |
| `[r]` | **Restart Service** | Restarts `cloudvault.service` via systemd. |
| `[o]` | **Open Web UI** | Opens the CloudVault web client in your default web browser (`xdg-open`). |
| `[99]` | **Complete Uninstaller** | Complete cleanup tool to remove CloudVault, Tailscale, and restore system state. |
| `[q]` | **Quit Dashboard** | Exits the terminal UI while keeping the web service active in the background. |

---

## 3. Desktop System Tray Integration (KDE Plasma / FreeDesktop)

CloudVault includes a native D-Bus FreeDesktop `StatusNotifierItem` (SNI) implementation built directly into the binary with zero CGo dependencies.

### Features
- **Dynamic Tray Status**: Displays an icon with live status in KDE Plasma, GNOME (with AppIndicator), XFCE, and other FreeDesktop-compliant system trays.
- **Context Menu Actions**:
  - **Open Dashboard**: Spawns your desktop terminal emulator (`konsole`, `alacritty`, `kitty`, `ptyxis`, `gnome-terminal`, `xterm`) running `cloudvault`.
  - **Open Web UI**: Opens the CloudVault web client in your default web browser (`xdg-open`).
  - **Restart Server**: Instantly reloads the background service.
  - **Stop Server**: Halts the web server.
  - **Exit / Hide Tray**: Unregisters cleanly from D-Bus `StatusNotifierWatcher` without crashing or restarting the desktop shell.
- **Live In-Memory Sync**: Toggling tray integration from Option `[11]` in the dashboard synchronizes instantly with the running daemon over an internal loopback API (`POST /api/system/tray`) without needing to restart the server.

---

## 4. Tailscale HTTPS Mesh Networking

CloudVault provides seamless zero-config remote access across your private Tailscale network (Tailnet) with valid HTTPS certificates:

- **First-Time Pacman Installer**: If Tailscale is not detected on Arch Linux / CachyOS systems, the dashboard prompts to download and install it automatically via `pacman -Sy --noconfirm tailscale` with a secure sudo prompt.
- **Tailscale Serve Proxy**: Automatically runs `tailscale serve` to expose CloudVault over an encrypted, authenticated HTTPS domain (e.g. `https://your-machine.example.ts.net`) with automatic Let's Encrypt certificates managed by Tailscale.
- **Zero Port Forwarding**: Access your files securely from your phone, laptop, or remote workstation without opening router ports or exposing your IP address to the public internet.

---

## 5. Complete System Uninstaller (`[99]`)

To completely remove CloudVault and all associated components, select Option `[99]` from the dashboard. The uninstaller executes an automated 7-step rollback:

1. **Desktop System Tray**: Unexports and removes the KDE Plasma `StatusNotifierItem` D-Bus registration.
2. **Systemd Service**: Stops, disables, and deletes `/etc/systemd/system/cloudvault.service`, followed by `systemctl daemon-reload`.
3. **Tailscale Proxy**: Resets `tailscale serve` configurations and disconnects the node mesh.
4. **Tailscale Daemon**: Stops and disables `tailscaled.service`.
5. **Tailscale Package**: Uninstalls Tailscale via `pacman -Rns --noconfirm tailscale` and cleans `/var/lib/tailscale`.
6. **Command PATH Symlinks**: Removes binaries from `/usr/local/bin/cloudvault` and `~/.local/bin/cloudvault`.
7. **Configuration & Storage Cleanup**:
   - Removes configuration file (`~/.config/couldvault-config.json`).
   - **Storage Safety Guarantee**: The user's storage directory (`~/cloudvault`) is **strictly preserved by default**. To prevent accidental data loss, the user must explicitly type `delete-storage` when prompted; otherwise, all files remain untouched.

---

## 6. Web Application & Features

### Core Runtime & POSIX Metadata
- **Single Static Binary**: Built with Go and `//go:embed`, bundling HTML, CSS, JavaScript, icons, and PDF worker into one portable executable.
- **POSIX Metadata Preservation**:
  - File uploads accept client-side timestamps (`mtime`) and apply them directly via `os.Chtimes`.
  - Copy and cut operations replicate original file permissions (`os.Chmod`) and timestamps.
  - Linux `syscall.Stat_t` extracts accurate `ctime`, `mtime`, and permission masks (`-rw-r--r-- (0644)`).

### Security & Authentication
- **Single-Password Gate**: Clean, centered login card with instant visual validation.
- **Cryptographic Session Cookies**: Issues `SameSite=Lax`, `HttpOnly` session cookies signed with HMAC-SHA256 (32-byte cryptographically random secret generated per server lifecycle).
- **Strict Path Sandboxing**: All file paths are sanitized against directory traversal attacks (`..`).
- **Logout Support**: One-click logout button clearing session cookies.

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
  - **Video Player**: Streamable HTML5 player with byte-range HTTP streaming (`206 Partial Content`), timeline scrubber, volume, and playback speed controls (MP4, WebM, MKV).
  - **Embedded PDF.js Reader**: Page-by-page navigation, direct page jump, zoom controls (fit-to-width, fit-to-page, manual %), and in-document text search with match highlighting.
  - **Text & Code Editor**: Monospace editor for `.txt`, `.md`, `.json`, `.log`, `.js`, `.py`, `.sh`, `.yml`, etc., with word-wrap toggle and `Ctrl+S` save support.
  - **Trash Bin Inspector**: Review deleted items, days remaining until auto-purge, restore items to original paths, or empty trash.

---

## 7. Persistent Configuration (`~/.config/couldvault-config.json`)

All configuration is stored dynamically in `/home/[user]/.config/couldvault-config.json` and auto-reloaded:

```json
{
  "master_password": "your-secure-password",
  "listen_addr": "127.0.0.1:8080",
  "storage_dir": "/home/user/cloudvault",
  "trash_dir": "/home/user/cloudvault/.trash",
  "max_upload_mb": 5000,
  "trash_ttl_days": 30,
  "tray_enabled": true
}
```

| Field | Type | Description |
|---|---|---|
| `master_password` | String | Master password for web authentication. |
| `listen_addr` | String | Network address and listening port (e.g. `127.0.0.1:8080` or `:8080`). |
| `storage_dir` | String | Root directory for file storage (defaults to `~/cloudvault`). |
| `trash_dir` | String | Directory where trashed files and metadata manifests are staged. |
| `max_upload_mb` | Integer | Maximum upload size threshold in megabytes (MB). |
| `trash_ttl_days` | Integer | Retention window before trashed files are permanently auto-purged. |
| `tray_enabled` | Boolean | Whether the KDE Plasma / FreeDesktop system tray icon is enabled. |

---

## 8. Optional CLI Overrides (Headless & Automation)

While running `cloudvault` interactively is recommended, command-line flags remain available for headless scripts, Docker containers, and CI/CD pipelines:

```bash
cloudvault --password "your-password" --addr ":8080" --dir "~/cloudvault"
```

| Flag | Default | Description |
|---|---|---|
| `--dashboard` | `false` | Force open the interactive terminal dashboard. |
| `--server` | `false` | Run directly in headless web server mode (bypasses dashboard). |
| `--install` | `false` | Force execute the PATH self-installation wizard. |
| `--no-install` | `false` | Skip self-installation checks. |
| `--password` | `~/.config/couldvault-config.json` | Master password override for single-gate web access. |
| `--addr` | `:8080` | Network address and listening port. |
| `--dir` | `~/cloudvault` | Host OS directory where files are stored. |
| `--trash-dir` | `<dir>/.trash` | Staging path for trashed files with 30-day retention. |
| `--max-upload` | `5000` | Maximum upload size threshold in megabytes (MB). |

---

## 9. REST API Specification

### Authentication Endpoints
- `POST /api/login`: Authenticate with `{ "password": "..." }`, sets `cv_session` cookie.
- `POST /api/logout`: Clears session cookie.

### File System API (Protected)
| Method | Endpoint | Description |
|---|---|---|
| `GET` | `/api/fs/list?path=<DIR>` | Returns directory entries with metadata (`name`, `path`, `is_dir`, `size_bytes`, `mime_type`, `created_at`, `modified_at`, `permissions`) |
| `POST` | `/api/fs/upload` | Multipart file upload with client `mtimes` preservation |
| `POST` | `/api/fs/new` | Creates empty directory or file (`path`, `type`: "directory"\|"file", `content`) |
| `POST` | `/api/fs/rename` | Renames file or directory (`src`, `dest`) |
| `POST` | `/api/fs/copy` | Recursively duplicates file or folder tree with permissions and timestamps |
| `POST` | `/api/fs/cut` | Moves file or folder (`src`, `dest`) |
| `POST` | `/api/fs/trash` | Moves item to `.trash/` with 30-day retention manifest |
| `GET` | `/api/fs/trash` | Lists trashed items with deletion and expiration timestamps |
| `POST` | `/api/fs/trash/restore` | Restores trashed item back to original path (`id`) |
| `DELETE` | `/api/fs/trash` | Purges individual item (`?id=...`) or empties all trash (`?all=true`) |
| `DELETE` | `/api/fs/permanent` | Recursively removes file or folder directly from disk |
| `GET` | `/api/fs/raw?path=<FILE>` | Streams file content with HTTP Range byte streaming (`206 Partial Content`) |
| `GET` | `/api/fs/thumbnail?path=<FILE>` | Generates and streams downscaled image thumbnail with HTTP cache headers |
| `GET` | `/api/fs/content?path=<FILE>` | Reads raw text content for code/text editor |
| `POST` | `/api/fs/content` | Saves text content back to file (`path`, `content`) |
| `GET` | `/api/fs/search` | Queries file or directory names recursively (`query`, `mode`, `path`, `recursive`) |
| `GET` | `/api/fs/stats` | Returns total bytes used, file count, directory count, trash count |

### System & Daemon Management API (Protected / Loopback)
| Method | Endpoint | Description |
|---|---|---|
| `POST` | `/api/system/tray` | Toggles or syncs KDE Plasma system tray state in-memory (`{ "enabled": true/false }`) |

---

## 10. Building from Source & Testing

### Build Binary
Requires Go 1.22+:
```bash
git clone https://github.com/your-username/cloudvault.git
cd cloudvault
go build -ldflags="-s -w" -o cloudvault .
```

### Run Automated Test Suite
CloudVault includes a comprehensive 17-point integration test suite testing all endpoints, POSIX timestamp preservation, range streaming, search, and trash lifecycle:
```bash
chmod +x test_server.sh
./test_server.sh
```
