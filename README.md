# CloudVault — Terminal-Executed Self-Hosted Web File Manager

CloudVault is a lightweight, zero-dependency, self-hosted personal cloud storage and web file manager. It compiles into a single static Go binary with an embedded Vue 3 Single Page Application (SPA), a `btop`-inspired terminal dashboard (built on the dashygotui library), an embedded Tailscale node (`tsnet`), a desktop system-tray indicator, and a self-installer.

---

## 1. Quick Start & First-Time Setup

Run the binary from any terminal:
```bash
cloudvault
```

- **Self-Installation Wizard**: When launched outside standard `PATH` directories, CloudVault offers to install itself system-wide (`/usr/local/bin/cloudvault`), for the current user (`~/.local/bin/cloudvault`), or run once without installing.
- **Installed Copy & Self-Repair**: The background service and desktop tray always run from `~/.local/lib/cloudvault/cloudvault`. When the dashboard opens, it automatically updates that binary if a newer build was launched, repairs `cloudvault.service` (`ExecStart`) and command symlinks, and ensures the tray is running.
- **Master Password**: On first launch (or after **Reset All Settings**), CloudVault prompts for a master password before serving any files. The password is stored as an Argon2id hash (`$argon2id$v=19$...`) in `~/.config/couldvault-config.json`.

---

## 2. Interactive Terminal Dashboard (`btop`-Style)

Running `cloudvault` with no flags opens a three-tab dashboard:

1. **Monitor**: `CloudVault System` (CPU, RAM, disk, storage, network, the service and uptime), Tailscale status (`Endpoint`, `Peers`, `SSL Cert`), `Network Monitor` and `Disk I/O Activity` live graphs, in a 2x2 grid (a compact summary on small terminals).
2. **First-Time Setup**:
   - **Setup steps (`[1]`–`[6]`)**: master password, storage folder, start the server (`s`), start at boot, Local Network Access (a window with the listen address and the ufw firewall), Remote Access (a window with the Tailscale settings and a live QR-code login; `t`).
   - **Quick Actions**: `[7]` Open Web App (`o`), `[8]` Restart Server (`r`), `[9]` Stop Server (`x`).
   - **Settings**: `[10]` Storage Limits, `[11]` Keep Deleted Files, `[12]` Trash, `[13]` Video Transcoding, `[14]` Junk File Filter, `[15]` Web App, `[16]` Diagnostics & Logs (a window; `d`), `[17]` Reset All Settings, `[18]` Upload Workers, and `[99]` Uninstall CloudVault.
3. **Theme**: `[19]` spacing, `[20]` colour theme, `[21]` refresh rate, `[22]` display mode (Unicode, or the plain set for the Linux console; auto-detected by default), `[23]` background (the theme colours the terminal, paints every cell, or leaves it alone) and `[24]` a one-key transparent background. Pickers preview as you move and save on Enter, in `~/.config/couldvault-config.json`.

Rows that need administrator rights ask for the sudo password in the terminal first. Settings the server reads at start (storage limits, junk filter, transcoding, upload workers) restart a running server when saved; a row marked `[not applied]` waits for a restart.

### Navigation & Shortcuts
- `Tab` / `Shift+Tab`: Switch pages.
- `↑`/`↓` (or `j`/`k`), `←`/`→`: Move highlight across menu rows and side-by-side panels; `Enter` opens the selected item.
- Number jump: Type any option number (`1`–`24`, `99`) from anywhere to jump straight to that item, then `Enter`.
- `o` Open Web App · `r` Restart Server (via `SIGUSR1` without sudo when running under systemd) · `d` Diagnostics & Logs · `l` Follow `journalctl` logs · `+`/`-` Adjust refresh rate · `Ctrl+Q` Stop service, tray & exit · `q` Quit dashboard (service keeps running).

---

## 3. Tailscale HTTPS Mesh & Local Network Access

- **Embedded `tsnet` Node**: Runs in-process without root privileges or host TUN devices.
- **Interactive Login (`[6]` → `[2]`)**: Displays a QR code and login URL directly in the terminal (works over SSH), or accepts an optional auth key (`[6]` → `[3]`).
- **Device Name (`[6]` → `[4]`)**: Enforces the `cloudvault` or `cloudvault-<suffix>` prefix used by VaultDrive client discovery.
- **HTTPS Certificates (`[6]` → `[5]`)**: Automatic Let's Encrypt TLS certificates on port 443 over your tailnet.
- **Local Network (`[5]`)**: Toggle between `0.0.0.0:8080` (LAN) and `127.0.0.1:8080` (localhost only), and manage `ufw` LAN rules.

---

## 4. Security & Storage Architecture

- **Argon2id Password Hashing & Revocable Session Tokens**:
  - The master password is stored as a salted Argon2id hash in `~/.config/couldvault-config.json` (plaintext values are automatically migrated on load).
  - `POST /api/login` issues HMAC-SHA256 signed session tokens (`session:<nonce>:<expires>.<sig>`) bound to the current password hash, accepted via `cv_session` (`HttpOnly`, `SameSite=Lax`, `Secure` over HTTPS) or `Authorization: Bearer` / `X-CloudVault-Token` / `X-API-Key`.
  - `POST /api/logout` revokes the session token immediately on the server in addition to clearing the cookie, and changing the master password invalidates all existing tokens.
  - Per-IP login throttling (10 failed attempts/min) automatically prunes expired entries.
- **Kernel-Enforced Path Containment (`os.Root`)**:
  - Every storage path is validated against traversal (`..`, NUL bytes, escaping symlinks) and opened/statted through Go's `*os.Root` (`RESOLVE_BENEATH`), closing TOCTOU symlink race windows between path checks and file opens.
- **Durable Namespace Operations & Serialization**:
  - Mutating operations (`mkdir`, `new`, `rename`, `cut`, `copy`, `trash`, `restore`, `permanent`, upload placement) serialize their check-and-act critical section under a namespace lock and `fsync` modified parent directories before replying.
- **Permanent Item IDs & Change Journal**:
  - Every file and folder receives a permanent ID (`user.cloudvault.id` xattr + `<storage>/.cache/index/items.db`) and every mutation is recorded in `<storage>/.cache/journal/changes.log` to power `GET /api/fs/changes`, cheap `304` listing ETags, and ID-based operations (`ops-by-id`, `feed-catchup`).
- **Structured Error Logging & No Host Disclosure**:
  - Every HTTP response carries `X-Request-ID`, and every `5xx` error logs its underlying cause with `request_id` while returning sanitized JSON to clients. See [`SECURITY.md`](SECURITY.md).

---

## 5. Web Application Features

- **Responsive Explorer**: Desktop grid/list views, breadcrumbs, back/forward history, directory/file search, multi-column sorting, desktop right-click context menus, and mobile long-press bottom sheets.
- **Resumable Uploads & Integrity**: Drag-and-drop upload drawer with real-time throughput, `conflict=overwrite|rename|skip`, `Upload-Length` and `X-Checksum-Sha256` verification, persistent resumable sessions (`Upload-ID`, `Upload-Offset`), and `Repr-Digest` download headers.
- **Built-In Viewers & Editors**:
  - **Image Lightbox**: PNG, JPEG, GIF, WebP, SVG with zoom and rotation.
  - **Video Player**: HTML5 byte-range streaming + on-the-fly VOD HLS (`.m3u8`) transcoding with WebVTT subtitles and automatic `dGPU`/`iGPU`/`CPU` hardware acceleration (`nvenc`, `vaapi`, `qsv`).
  - **PDF Reader**: Bundled local PDF.js viewer with search, zoom, rotation, and page memory (zero external CDN requests).
  - **Code & Text Editor**: In-browser editor with `Ctrl+S` save and `If-Match` concurrency protection.
  - **Trash Bin Inspector**: 30-day retention with `.trash/<id>.meta.json` manifests, one-click restore, and automatic hourly expiry purge.

---

## 6. Configuration & CLI Flags

Configuration is stored in `~/.config/couldvault-config.json`:

| Field | Default | Description |
|---|---|---|
| `master_password` | *(required)* | Argon2id hash of the master password (`$argon2id$v=19$...`). |
| `listen_addr` | `"0.0.0.0:8080"` | HTTP listen address (`127.0.0.1:8080` for localhost only). |
| `storage_dir` | `"~/VaultStorage"` | Root directory for hosted files. |
| `trash_dir` | `"<storage_dir>/.trash"` | Trash directory for deleted items and `.meta.json` manifests. |
| `storage_limit_mb` | `0` | Storage cap in MB or size string (`"20GB"`). `0` = Max Storage (free disk minus reserve); minimum `500` when set. |
| `disk_reserve_mb` | `1024` | Free disk space always kept untouched (minimum `500` MB). |
| `trash_ttl_days` | `30` | Days before trashed items are permanently purged. |
| `ignore_os_junk` | `true` | Hide `Thumbs.db`, `.DS_Store`, `._*` from listings and discard on upload. |
| `webapp_enabled` | `true` | Serve the embedded Vue 3 web application at `/`. |
| `upload_workers_mode` | `"auto"` | `"auto"` (hardware evaluator) or `"manual"` (`upload_workers`). |
| `rescan_minutes` | `5` | Background rescan interval for out-of-band filesystem edits (`0` = off). |
| `tailscale_enabled` | `false` | Enable embedded Tailscale node (`tailscale_hostname`, `tailscale_https`). |
| `debug` | `false` | Enable verbose diagnostic logging. |

### CLI Flags
```bash
cloudvault --server --password "your-password" --addr "0.0.0.0:8080" --dir "~/VaultStorage"
```
Supported flags: `--dashboard`, `--server`, `--tray`, `--install`, `--no-install`, `--password`, `--addr`, `--dir`, `--trash-dir`, `--storage-limit`, `--disk-reserve`, `--ignore-os-junk`, `--webapp`, `--debug`, `--live-logs` (`--livedebug`, `--live-debug`, `--logs`).

---

## 7. REST API Reference

For full endpoint schemas, resumable upload flows, item IDs (`item-ids`, `ops-by-id`), change feed (`changes-feed`, `feed-catchup`), idempotency keys, batch operations, and error codes, see **[`docs/client-api.md`](docs/client-api.md)**.

- **Public**: `GET /api/ping`, `POST /api/login`
- **Session**: `POST /api/logout`, `GET /api/session`
- **Filesystem (`/api/fs/*` & `/files/*`)**: `list`, `changes`, `tree`, `properties`, `stat`, `batch`, `upload`, `upload/status`, `upload/abort`, `checksum`, `new`, `mkdir`, `rename`, `copy`, `cut`, `touch`, `trash`, `trash/restore`, `permanent`, `raw`, `download`, `thumbnail`, `content`, `search`, `stats`, `video/info`, `video/stream`, `video/subtitles`, `video/hls/*`
- **Local System (`/api/system/*`, loopback only)**: `health`, `settings`, `debug`, `logs`, `logs/clear`, `tailscale`, `tailscale/login`, `reset`

---

## 8. Building & Testing

### Repository Layout
```text
cmd/cloudvault/  Main entrypoint (main.go, server.go, setup.go, install.go) and embedded UI (ui/dist)
internal/        Domain packages: api, auth, config, diag, storage, system, tailscale, tray, tui
web/             Vue 3 + TypeScript + Pinia + Tailwind 4 SPA and Playwright e2e suite (web/e2e/)
scripts/         build.sh, smoke-test.sh, status.sh
docs/            Client API spec (client-api.md), item ID design (item-ids-plan.md), design tokens
RULES.md         Mandatory Go architecture, domain-driven package layout, and coding standards
```

### Build & Verify
Requires Go 1.27+ and Node.js 20+:
```bash
scripts/build.sh            # Build web UI + Go binary -> ./cloudvault
scripts/build.sh --backend  # Rebuild Go binary only

gofmt -l . && go vet ./... && go test -race ./...
(cd web && npm run lint && npm run type-check && npm test && npm run build && npm run check:bundle)
HOME="$(mktemp -d)" scripts/smoke-test.sh
```

## License

[MIT](LICENSE)
