# CloudVault Client Application Developer Guide

This document is the authoritative API and protocol specification for developers building client applications that interact with a CloudVault server (such as desktop synchronization clients, mobile applications, CLI utilities, and third-party integrations).

---

## 1. Overview & Core Principles

CloudVault is a single-binary, self-hosted personal cloud storage and web file manager. Client applications can interact with CloudVault through two protocols:
1. **RESTful JSON API**: High-performance HTTP API with granular POSIX metadata, streaming, resumable uploads, ETags, and atomic collision controls.
2. **WebDAV (`/dav/`)**: Standard WebDAV interface with RFC 4331 quota extensions, compatible with OS network drives and tools like `rclone`.

### Fundamental Guarantees
- **Path Sandboxing**: All filesystem paths are rooted at `/` representing the server's storage folder (`~/VaultStorage`). Any attempt to traverse above root (`..`), inject NUL bytes, or resolve symlinks escaping the storage directory is rejected with HTTP `400` or `403`.
- **Atomic Operations & Integrity**: State-changing endpoints support `If-Match` headers for concurrency control.
- **POSIX Metadata**: File uploads, copies, and touches support client-specified timestamps (`mtime`) with millisecond precision.
- **Safe Error Handling**: Error payloads are JSON with consistent machine-readable codes and opaque request IDs (`X-Request-ID`). Host operating system paths are never leaked.

---

## 2. Server Discovery & Capability Negotiation

### Hostname & Network Discovery
- **Tailscale Mesh**: When exposed over Tailscale, the server's MagicDNS name defaults to `cloudvault` or `cloudvault-<suffix>`. Clients discovering devices in a Tailnet can filter by the `cloudvault` hostname prefix.
- **Default Port**: Local network and LAN access default to TCP port `8080`. Tailscale HTTPS uses standard port `443`.

### Capability Negotiation (`GET /api/ping`)
Before authenticating, clients should probe `/api/ping` to verify that the host is a CloudVault instance, identify the server version, and discover active feature flags.

```http
GET /api/ping HTTP/1.1
Host: 192.0.2.10:8080
```

**Response (HTTP 200 OK)**:
```json
{
  "app": "cloudvault",
  "version": "1.2.1",
  "commit": "8468f2d",
  "auth_required": true,
  "features": [
    "token-expired-code",
    "token-expiry",
    "not-found-codes",
    "resume-if-match",
    "upload-session-idle-expiry",
    "upload-session-persistent",
    "cut-no-overwrite",
    "dir-etag",
    "list-paging",
    "os-junk-filter"
  ]
}
```

#### Feature Flags Reference
| Flag | Description |
|---|---|
| `token-expired-code` | Expired sessions return HTTP 401 with `{"code": "token_expired"}` instead of generic authentication failure. |
| `token-expiry` | `POST /api/login` and `GET /api/session` include `expires_at` (Unix millisecond timestamp). |
| `not-found-codes` | Missing paths return HTTP 404 with `{"code": "not_found"}`. |
| `resume-if-match` | Upload resumes check `If-Match` both at resume start and before final commit. |
| `upload-session-persistent` | Active chunked uploads persist across server restarts via sidecar metadata. |
| `upload-session-idle-expiry`| Inactive upload sessions expire after 24 hours of idle time. |
| `cut-no-overwrite` | `POST /api/fs/cut` protects against overwriting destinations unless `"overwrite": true` is set. |
| `dir-etag` | Directory listings support strong `ETag` / `If-None-Match` caching, and child directories include `dir_etag`. |
| `list-paging` | `GET /api/fs/list` supports alphabetical cursor pagination (`?limit=N&cursor=...`) returning `X-Next-Cursor`. |
| `os-junk-filter` | Server automatically filters desktop junk (`Thumbs.db`, `.DS_Store`, etc.) from listings and discards them on upload. |

---

## 3. Authentication & Sessions

CloudVault uses a single master password set during initial server installation.

### Sign-In (`POST /api/login`)
Clients authenticate by submitting the master password:

```http
POST /api/login HTTP/1.1
Host: 192.0.2.10:8080
Content-Type: application/json

{
  "password": "test-password"
}
```

**Response (HTTP 200 OK)**:
```json
{
  "success": true,
  "token": "c2Vzc2lvbjoxNzkyNTg4MDkxfGJiMzExZTQzMTZhMWZmMzFlZWRmYTk2MzgwOTRiNWMxYzcyY2QwNjQ0YmI0YmJkZjRjOTllOGExOGIxNmRiYzc=",
  "expires_at": 1792588091000
}
```
*Response also sets `cv_session` cookie (`HttpOnly; SameSite=Lax; Path=/`).*

### Using the Bearer Token in Client Requests
Desktop and mobile applications should use the returned `token` in the `Authorization` header:
```http
Authorization: Bearer <token>
```
Alternative supported headers: `X-CloudVault-Token: <token>` or `X-API-Key: <token>`.

### Session Verification (`GET /api/session`)
A lightweight, fast check to verify whether credentials or cookies remain valid:
```http
GET /api/session HTTP/1.1
Authorization: Bearer <token>
```
**Response (HTTP 200 OK)**:
```json
{
  "authenticated": true,
  "expires_at": 1792588091000
}
```

### Sign-Out (`POST /api/logout`)
Clears the session cookie on the client side:
```http
POST /api/logout HTTP/1.1
```

### Rate Limiting & Auth Errors
- **Limit**: 10 failed login attempts per minute per IP address. Exceeding this returns HTTP `429 Too Many Requests` with a `Retry-After` header.
- **Exemption for Expired Tokens**: Requests failing with `token_expired` do **not** consume rate-limit attempts.
- **Error Codes**:
  - `no_password`: Missing authentication credentials.
  - `bad_password`: Incorrect master password or invalid token signature.
  - `token_expired`: The session token has expired.

---

## 4. Filesystem API

### 4.1. Directory Listings (`GET /api/fs/list`)

Returns entries within a directory.

```http
GET /api/fs/list?path=/Documents&item_count=1 HTTP/1.1
Authorization: Bearer <token>
```

#### Query Parameters
- `path`: Directory path (default `/`).
- `item_count=1`: (Optional) Includes the count of direct children for subdirectories (`item_count`). Omit this unless needed, as calculating counts requires reading child entries.
- `limit=N`: (Optional) Maximum number of entries to return (integer $\ge 1$).
- `cursor=<name>`: (Optional) Name cursor for pagination. Returns items strictly greater than `cursor` alphabetically.

#### Response Headers
- `ETag`: Strong ETag representing the directory's contents.
- `X-Next-Cursor`: Name of the last item in the page when more items remain (only when `limit` was specified).

#### Caching with `If-None-Match`
Clients should cache directory listings and send `If-None-Match: <etag>`. If unchanged, the server returns **HTTP 304 Not Modified** with an empty body:
```http
GET /api/fs/list?path=/Documents HTTP/1.1
If-None-Match: "34-1700000000"
```

#### Response Body (HTTP 200 OK)
```json
[
  {
    "name": "Projects",
    "path": "/Documents/Projects",
    "is_dir": true,
    "size_bytes": 0,
    "size": 0,
    "mime_type": "inode/directory",
    "mimeType": "inode/directory",
    "created_at": 1700000000000,
    "modified_at": 1700000000000,
    "permissions": "drwxr-xr-x (0755)",
    "etag": "\"0-1700000000000000000\"",
    "dir_etag": "dir-1700000000-3",
    "item_count": 3
  },
  {
    "name": "notes.md",
    "path": "/Documents/notes.md",
    "is_dir": false,
    "size_bytes": 1024,
    "size": 1024,
    "mime_type": "text/markdown",
    "mimeType": "text/markdown",
    "created_at": 1700000000000,
    "modified_at": 1700000000000,
    "permissions": "-rw-r--r-- (0644)",
    "etag": "\"1024-1700000000000000000\""
  }
]
```

> [!TIP]
> **Subdirectory Invalidation (`dir_etag`)**: Directory items include a `dir_etag` field (e.g. `"dir-<mtime>-<count>"`). When scanning for changes, clients can compare `dir_etag` with local cache to determine whether a subtree has changed without recursing into it.

---

### 4.2. File Retrieval & Streaming

#### Raw Binary & Range Streaming (`GET /api/fs/raw`)
Downloads or streams file content. Full HTTP Range support enables seeking in media players and resumable downloads.

```http
GET /api/fs/raw?path=/Documents/video.mp4 HTTP/1.1
Authorization: Bearer <token>
Range: bytes=0-1048575
```

**Response (HTTP 206 Partial Content)**:
```http
Content-Range: bytes 0-1048575/52428800
Content-Length: 1048576
Content-Type: video/mp4
ETag: "52428800-1700000000000000000"
```

#### Text Content (`GET /api/fs/content`)
Retrieves the raw UTF-8 text content of a file (used for text and code editing):
```http
GET /api/fs/content?path=/Documents/notes.md HTTP/1.1
```

#### Thumbnails (`GET /api/fs/thumbnail`)
Returns a scaled-down image thumbnail (JPEG/PNG/WebP):
```http
GET /api/fs/thumbnail?path=/Photos/pic.jpg HTTP/1.1
```

---

### 4.3. File Uploads

#### Standard Multipart Upload (`POST /api/fs/upload`)
Uploads one or more files in a single `multipart/form-data` request:

```http
POST /api/fs/upload HTTP/1.1
Authorization: Bearer <token>
Content-Type: multipart/form-data; boundary=----Boundary

------Boundary
Content-Disposition: form-data; name="path"

/Documents
------Boundary
Content-Disposition: form-data; name="conflict"

overwrite
------Boundary
Content-Disposition: form-data; name="mtimes"

1700000000000
------Boundary
Content-Disposition: form-data; name="files"; filename="report.pdf"
Content-Type: application/pdf

<binary content>
------Boundary--
```

#### Upload Form Fields
- `path`: Destination directory.
- `files`: File part(s). Field name must be `files`.
- `conflict`: (Optional) Collision strategy:
  - `overwrite`: (Default) In-place truncate/replace existing file.
  - `rename`: Automatically append numeric suffix if file exists (e.g., `report (1).pdf`).
  - `skip`: Do not write if file already exists; returns file in `"skipped": [...]`.
- `mtimes`: (Optional) Unix millisecond modification timestamp corresponding to each file in `files`.
- `If-Match`: (Optional, single file only) Verifies existing file ETag before overwriting.

**Response (HTTP 200 OK)**:
```json
{
  "success": true,
  "directory": "/Documents",
  "uploaded": ["report.pdf"],
  "skipped": [],
  "etag": "\"1048576-1700000000000000000\"",
  "bytes": 1048576
}
```

---

### 4.4. Resumable & Chunked Uploads

For large files or unstable network connections, CloudVault provides an atomic chunked upload protocol.

#### Resumable Upload Lifecycle
1. **Initiate Session**: Send `Upload-ID` (matching `^[A-Za-z0-9_-]{1,64}$`), destination `path`, file `name`, and optional `If-Match`.
2. **Transmit Chunks**: Stream chunks to `POST /api/fs/upload` with `Upload-ID` and byte offset `Upload-Offset`.
3. **Commit**: When the final chunk completes, the file is atomically moved to the destination.
4. **Abort**: Send `DELETE /api/fs/upload?upload_id=<id>` to cancel and purge cached spool files.

#### Upload Chunk Request
```http
POST /api/fs/upload HTTP/1.1
Authorization: Bearer <token>
Upload-ID: session-abc-123
Upload-Offset: 5242880
Content-Type: application/octet-stream
X-File-Path: /Documents/large-video.mp4

<binary chunk bytes>
```

#### Check Upload Status (`GET /api/fs/upload/status` or `HEAD /api/fs/upload`)
Query the current offset received by the server:
```http
GET /api/fs/upload/status?upload_id=session-abc-123 HTTP/1.1
```
**Response**:
```json
{
  "upload_id": "session-abc-123",
  "offset": 5242880,
  "idle_seconds": 12
}
```

> [!IMPORTANT]
> **Resilience Guarantees**:
> - **Server Persistence**: Incomplete sessions survive server restarts via sidecars in `<storage>/.cache/uploads/<id>.meta.json`.
> - **Concurrency Guard**: Simultaneous concurrent upload streams to the same `Upload-ID` return HTTP `409 upload_in_progress`.
> - **Idle Expiration**: Inactive upload sessions are automatically reaped after 24 hours of inactivity.
> - **Double ETag Validation**: If `If-Match` is specified, the target file is validated before accepting chunk 0, and re-validated before committing the final file.

---

### 4.5. File & Folder Operations

#### Create File or Folder (`POST /api/fs/new`)
```http
POST /api/fs/new HTTP/1.1
Content-Type: application/json

{
  "path": "/Documents/Projects",
  "type": "directory"
}
```
*For text files, pass `"type": "file"` and optional `"content": "hello"`.*

#### Save Text Content (`POST /api/fs/content`)
```http
POST /api/fs/content HTTP/1.1
If-Match: "\"123-456\""
Content-Type: application/json

{
  "path": "/Documents/notes.md",
  "content": "# Updated Notes\nNew text..."
}
```

#### Move / Cut (`POST /api/fs/cut`)
Moves or renames files or directories.
```http
POST /api/fs/cut HTTP/1.1
Content-Type: application/json

{
  "src": "/Documents/old.txt",
  "dest": "/Documents/new.txt",
  "overwrite": false
}
```
*If `dest` exists and `overwrite` is `false`, returns HTTP `409 destination_exists`.*

##### Batch Move
```http
POST /api/fs/cut HTTP/1.1
Content-Type: application/json

{
  "paths": ["/Documents/a.txt", "/Documents/b.txt"],
  "dest": "/Archive",
  "overwrite": true
}
```
**Batch Response**:
```json
{
  "success": true,
  "moved": ["/Documents/a.txt"],
  "failed": [
    { "path": "/Documents/b.txt", "error": "Destination exists", "code": "destination_exists" }
  ]
}
```

#### Copy (`POST /api/fs/copy`)
Duplicates a file or directory tree recursively with original permissions and timestamps:
```http
POST /api/fs/copy HTTP/1.1
Content-Type: application/json

{
  "src": "/Documents/template.docx",
  "dest": "/Documents/report.docx"
}
```

#### Timestamp Modification (`POST /api/fs/touch` or `/api/fs/times`)
Explicitly sets modification and access timestamps on an item:
```http
POST /api/fs/touch HTTP/1.1
Content-Type: application/json

{
  "path": "/Documents/report.pdf",
  "mtime_ms": 1700000000000,
  "atime_ms": 1700000000000
}
```

---

### 4.6. Trash Lifecycle & Deletion

CloudVault uses a two-stage deletion model: moving items into `.trash/` with a 30-day retention manifest, followed by automatic or manual purging.

#### Move to Trash (`POST /api/fs/trash`)
```http
POST /api/fs/trash HTTP/1.1
Content-Type: application/json

{
  "path": "/Documents/obsolete.docx"
}
```
*To bypass the trash and delete immediately from disk, pass `"permanent": true`.*

#### List Trash Contents (`GET /api/fs/trash`)
```http
GET /api/fs/trash HTTP/1.1
```
**Response**:
```json
[
  {
    "id": "1700000000_525761f3_obsolete.docx",
    "name": "obsolete.docx",
    "original_path": "/Documents/obsolete.docx",
    "is_dir": false,
    "size_bytes": 2048,
    "deleted_at": 1700000000,
    "expires_at": 1702592000
  }
]
```

#### Restore from Trash (`POST /api/fs/trash/restore`)
Restores the trashed item back to its original path:
```http
POST /api/fs/trash/restore HTTP/1.1
Content-Type: application/json

{
  "id": "1700000000_525761f3_obsolete.docx"
}
```

#### Purge Trash (`DELETE /api/fs/trash`)
- Delete single item: `DELETE /api/fs/trash?id=1700000000_525761f3_obsolete.docx`
- Empty entire trash: `DELETE /api/fs/trash?all=true`

#### Permanent Deletion (`DELETE /api/fs/permanent`)
Directly removes a file or directory tree from disk without trashing:
```http
DELETE /api/fs/permanent?path=/Documents/scratch HTTP/1.1
```

---

### 4.7. Search (`GET /api/fs/search`)

Searches filenames and directory names across the storage root or within a subfolder:
```http
GET /api/fs/search?query=quarterly&mode=file&path=/Documents&recursive=true HTTP/1.1
```

#### Query Parameters
- `query`: Search string (case-insensitive substring match).
- `mode`: `file`, `directory`, or `all` (default `all`).
- `path`: Root path for search scope (default `/`).
- `recursive`: `true` or `false` (default `true`).

---

### 4.8. Storage Accounting (`GET /api/fs/stats`)

Provides disk and storage metrics used by clients to calculate free space and quota:

```http
GET /api/fs/stats HTTP/1.1
```

**Response**:
```json
{
  "disk_total_bytes": 1000000000000,
  "disk_used_bytes": 450000000000,
  "disk_free_bytes": 550000000000,
  "disk_reserve_bytes": 10737418240,
  "upload_available_bytes": 539262581760,
  "max_upload_bytes": 5242880000,
  "max_upload_mb": 5000,
  "vault_bytes": 420000000000,
  "file_count": 14200,
  "dir_count": 850,
  "trash_bytes": 30000000000,
  "trash_count": 120
}
```

#### Space Calculation Guidelines for Clients
1. **Available Space**: Use `upload_available_bytes` (`disk_free_bytes` minus the 10 GB system reserve). Do not use `disk_free_bytes` directly, as uploads will be rejected before the disk is 100% full to protect system stability.
2. **Single Upload Limit**: Use `max_upload_bytes`. This reflects `max_upload_mb` capped by `upload_available_bytes`.
3. **Capacity Display**: Display total capacity as `vault_bytes + upload_available_bytes` and used space as `vault_bytes`.

---

## 5. WebDAV Interface (`/dav/`)

CloudVault exposes the entire storage folder over standard WebDAV at `/dav/`.

### Client Configuration
- **URL**: `https://<tailscale-hostname>.ts.net/dav/` (or `http://<ip>:8080/dav/`)
- **Username**: Any string (ignored).
- **Password**: Master password.
- **Header Auth**: Alternatively, clients can supply `Authorization: Bearer <master_password_or_token>`.

### WebDAV Capabilities & Behavior
- **RFC 4331 Quota**: Supports `PROPFIND` requesting `quota-available-bytes` and `quota-used-bytes`, allowing mounted drives (`rclone`, Windows Map Network Drive) to show actual used and free space.
- **Timestamp Preservation**: Supports the `X-OC-Mtime` header on `PUT` requests to set modification time on upload.
- **Trash on Delete**: `DELETE` requests move files into CloudVault's 30-day trash rather than deleting permanently.
- **Hidden Internal Directories**: `.trash`, `.cache`, and upload spool files are hidden from WebDAV directory listings.

---

## 6. Error Codes & Status Reference

All error responses return a standardized JSON structure:
```json
{
  "error": "Destination file already exists",
  "code": "destination_exists",
  "request_id": "8468f2d8a012"
}
```

### Complete Code Reference
| HTTP Status | `code` | Meaning & Suggested Client Action |
|---|---|---|
| `400` | `invalid_path` | Path is empty, invalid, contains NUL, or escapes root. Validate local path before retrying. |
| `400` | `invalid_upload_id` | `Upload-ID` does not match `^[A-Za-z0-9_-]{1,64}$`. |
| `401` | `no_password` | Request lacks credentials. Prompt user to sign in. |
| `401` | `bad_password` | Master password or token signature is invalid. |
| `401` | `token_expired` | Session token has expired. Renew session via `POST /api/login`. |
| `403` | `permission_denied`| Server filesystem permissions prevented reading or writing. |
| `404` | `not_found` | File or folder does not exist at the specified path. |
| `409` | `destination_exists`| Move or rename target already exists. Prompt user to overwrite or rename. |
| `409` | `upload_in_progress`| Another client/thread is actively streaming to this `Upload-ID`. |
| `412` | `etag_mismatch` | Target file has changed since the client's `If-Match` tag was acquired. Refresh file metadata. |
| `413` | `request_too_large` | File size exceeds server's `max_upload_mb` policy limit. |
| `429` | `rate_limited` | Too many failed sign-in attempts. Back off for `Retry-After` seconds. |
| `507` | `insufficient_storage`| Server storage disk is full or reserve is exhausted. Alert user to free disk space. |
