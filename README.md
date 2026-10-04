# CloudVault — Terminal-Executed Self-Hosted Web File Manager

CloudVault is a lightweight, zero-dependency, self-hosted personal cloud storage and web file manager. It compiles into a single, standalone static binary with an embedded modern Single Page Application (SPA), requiring **no Docker**, external databases, or runtime dependencies.

---

## 1. Quick Start & Execution

### Run Anywhere
Simply run the binary:
```bash
cloudvault
```

On first run from any folder, CloudVault automatically:
1. **Self-Installs to PATH**: Installs itself system-wide to `/usr/local/bin/cloudvault` (or `~/.local/bin/cloudvault`) so you can type `cloudvault` in any terminal (Bash, Zsh, Fish).
2. **Interactive Setup Dashboard**: Opens a `btop`-style terminal UI to set your master password, storage directory, ports, autostart service, and Tailscale HTTPS mesh.
3. **Persistent Settings**: Saves all configurations to `config.json`.
4. **Systemd Service**: Runs in the background as a systemd service (`cloudvault.service`) and auto-starts on system boot.

---

### Optional CLI Overrides (Headless & Automation)
While running `cloudvault` interactively is recommended, command-line flags remain available for headless scripts, docker, and CI/CD pipelines:
```bash
cloudvault --password "your-password" --addr ":8080" --dir "./storage"
```

| Flag | Default | Description |
|---|---|---|
| `--dashboard` | `false` | Force open the interactive terminal dashboard |
| `--server` | `false` | Run directly in headless web server mode |
| `--install` | `false` | Force execute the PATH self-installation wizard |
| `--no-install` | `false` | Skip self-installation checks |
| `--password` | `config.json` | Master password override for single-gate web access |
| `--addr` | `:8080` | Network address and listening port |
| `--dir` | `./storage` | Host OS directory where files are stored |
| `--trash-dir` | `<dir>/.trash` | Staging path for trashed files with 30-day retention |
| `--max-upload` | `5000` | Maximum upload size threshold in megabytes (MB) |

---

## 2. Key Architecture & Features

### Core Runtime & System Architecture
- **Single Static Binary**: Built with Go and `//go:embed`, bundling HTML, CSS, JavaScript, icons, and PDF worker into one portable executable.
- **POSIX Metadata Preservation**:
  - Uploads accept client-side timestamps (`mtime`) and apply them directly via `os.Chtimes`.
  - Copy and cut operations replicate original file permissions (`os.Chmod`) and timestamps.
  - Linux `syscall.Stat_t` extracts accurate `ctime`, `mtime`, and permission masks (`-rw-r--r-- (0644)`).
- **Automated 30-Day Trash Lifecycle**:
  - Trashing an item relocates it to `.trash/` alongside a `<id>.meta.json` manifest recording original path, deletion timestamp, and 30-day expiration timestamp.
  - Background worker checks on startup and every hour to automatically purge expired items from disk.
  - Trash Bin Inspector UI supports instant restoration and permanent deletion.

### Security & Authentication
- **Single-Password Gate**: Clean, centered login card.
- **Cryptographic Session Cookies**: Issues `SameSite=Lax`, `HttpOnly` session cookies signed with HMAC-SHA256 (32-byte cryptographically random secret generated per server lifecycle).
- **Strict Path Sandboxing**: All file paths are sanitized against directory traversal attacks (`..`).
- **Logout Support**: One-click logout button clearing session cookies.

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

## 3. REST API Specification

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

---

## 4. Testing

Run the automated test suite:
```bash
chmod +x test_server.sh
./test_server.sh
```
Tests all 17 capabilities including authentication, timestamp preservation, range streaming, copy/cut, search, trash lifecycle, and logout.
