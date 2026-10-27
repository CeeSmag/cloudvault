# CloudVault Client Application Developer Guide

This document is the authoritative API and protocol specification for developers building client applications that interact with a CloudVault server (such as desktop synchronization clients, mobile applications, CLI utilities, and third-party integrations).

---

## 1. Overview & Core Principles

CloudVault is a single-binary, self-hosted personal cloud storage and web file manager. Client applications talk to it through one protocol:
**the RESTful JSON API**, a high-performance HTTP API with granular POSIX metadata, streaming, resumable uploads, ETags, and atomic collision controls. (WebDAV at `/dav/` was removed on 2026-10-19; see section 5.)

### Fundamental Guarantees
- **Path Sandboxing**: All filesystem paths are rooted at `/` representing the server's storage folder (`~/VaultStorage`). Any attempt to traverse above root (`..`), inject NUL bytes, or resolve symlinks escaping the storage directory is rejected with HTTP `400` or `403`.
- **Atomic Operations & Integrity**: State-changing endpoints support `If-Match` headers for concurrency control.
- **End-to-End Integrity**: Uploads can declare their length and SHA-256 and are verified before they become visible; downloads carry the file's SHA-256 when it is known; every write is flushed to disk before it is acknowledged. See [4.9](#49-file-integrity--checksums).
- **POSIX Metadata**: File uploads, copies, and touches support client-specified timestamps (`mtime`) with millisecond precision.
- **Safe Error Handling**: Error payloads are JSON with consistent machine-readable codes and opaque request IDs (`X-Request-ID`). Host operating system paths are never leaked.

---

## 2. Server Discovery & Capability Negotiation

### Hostname & Network Discovery
- **Tailscale Mesh**: When exposed over Tailscale, the server's MagicDNS name defaults to `cloudvault` or `cloudvault-<suffix>`. Clients discovering devices in a Tailnet can filter by the `cloudvault` hostname prefix.
- **Default Port**: Local network and LAN access default to TCP port `8080`. Tailscale HTTPS uses standard port `443`.

### Capability Negotiation (`GET /api/ping`)
The underscored names (`resumable_uploads` … `sha256_checksums`) are older flags that stay for existing clients; the dashed ones are documented below. Match flags by exact string and never compare `version` to decide what the server can do.

Before authenticating, clients should probe `/api/ping` to verify that the host is a CloudVault instance, identify the server version, and discover active feature flags.

```http
GET /api/ping HTTP/1.1
Host: 192.0.2.10:8080
```

**Response (HTTP 200 OK)**:
```json
{
  "app": "cloudvault",
  "version": "2026.10.19.3",
  "commit": "8468f2d",
  "auth_required": true,
  "vault_id": "k3m5qz7a2vb4n",
  "features": [
    "resumable_uploads", "video_streaming", "trash_management", "extended_thumbnails",
    "directory_etags", "sha256_checksums",
    "token-expired-code", "token-expiry", "not-found-codes", "resume-if-match",
    "upload-session-idle-expiry", "upload-session-persistent", "cut-no-overwrite",
    "dir-etag", "list-paging",
    "upload-length", "upload-checksum", "download-digest", "checksum-endpoint",
    "durable-writes", "resume-multipart", "damage-detection", "upload-takeover",
    "storage-limit", "changes-feed", "idempotency-key", "idempotency-persistent", "safe-replace", "trash-restore-info", "batch-ops", "event-origin", "dir-seq",
    "tree-listing", "batch-stat",
    "item-ids", "item-ids-durable", "ops-by-id", "feed-catchup"
  ]
}
```
`vault_id` and the flags `item-ids`, `item-ids-durable`, `ops-by-id` and `feed-catchup` are present only while the server has its item index open (see 4.15, 4.16 and 4.10). A client that sees a **different `vault_id`** than the one it stored for this server is talking to another storage folder (or to one whose index and marks were both lost): drop everything it keyed by item ID.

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
| `dir-etag` | Directory listings support strong `ETag` / `If-None-Match` caching, and child directories include `dir_etag`, a tag of **the folder's own entry only** (it does not cover what is inside; see the note in 4.1). |
| `list-paging` | `GET /api/fs/list` supports alphabetical cursor pagination (`?limit=N&cursor=...`) returning `X-Next-Cursor`. |
| `os-junk-filter` | Announced only while the server's `ignore_os_junk` setting is on (it is on by default; the owner can switch it in the dashboard). Desktop junk (`Thumbs.db`, `ehthumbs.db`, `.DS_Store`, `$RECYCLE.BIN`, `._*`, `.~lock.*`, ...) is hidden from listings and search, and an uploaded junk file is read and dropped: it is not stored and its name is listed in the answer's `skipped`. |
| `upload-length` | Uploads accept `Upload-Length` (total size). A resumable upload only completes when that many bytes have arrived; shorter requests answer `202`. |
| `upload-checksum` | Uploads accept a SHA-256 (`X-Checksum-Sha256` header or `sha256` form field) and are rejected with `422 checksum_mismatch` when the stored bytes differ. |
| `download-digest` | Downloads (`/files/*`, `/api/fs/raw`) carry `X-Checksum-Sha256` and `Repr-Digest` whenever the file's checksum is recorded. |
| `resume-multipart` | A continuation chunk may be a multipart body with one `files` part instead of a raw body. Before this flag a multipart continuation was copied as it was, writing the multipart framing into the file. |
| `checksum-endpoint` | `GET /api/fs/checksum` returns (and records) a file's SHA-256; `GET /api/fs/properties` includes `sha256` when it is cheap. |
| `durable-writes` | Uploads and saves are flushed to disk before they are acknowledged. |
| `damage-detection` | A refresh that finds bytes different from the recorded checksum (same size and time) keeps the record and marks the file damaged. `GET /api/fs/checksum` answers `changed`, `damaged`, `previous_sha256`; `GET /api/fs/properties` has `damaged`; `/api/fs/raw` and `/files/*` send `X-CloudVault-Damaged: 1`; `POST /api/fs/checksum?refresh=1&accept=1` adopts the bytes on disk. See 4.9. |
| `upload-takeover` | A new request for an `Upload-ID` that a stalled request still holds cancels the stalled one instead of answering `409 upload_in_progress` (see 4.4). |
| `storage-limit` | The owner may cap what the storage folder holds. `GET /api/fs/stats` has `storage_mode`, `storage_limit_bytes` and `storage_used_bytes`, and `upload_available_bytes` is the room left under both the cap and the disk. A write that does not fit answers `507 storage_full` (the cap) or `507 insufficient_storage` (the disk). |
| `idempotency-key` | `POST /api/fs/new`, `/mkdir`, `/rename`, `/copy`, `/cut`, the trash routes and `/api/fs/permanent` accept an `Idempotency-Key` header: a repeat of the same request returns the stored answer instead of doing it again. See 4.11. |
| `idempotency-persistent` | The answers kept for `Idempotency-Key` live 24 hours (up to 20,000 answers / 64 MB of bodies) and survive a server restart, so a queued request can be replayed hours later. Announced only while the server could open its answer file; without it the server keeps them in memory and does not announce the flag. See 4.11. |
| `safe-replace` | `POST /api/fs/cut` with `"overwrite": true` and `POST /api/fs/copy` onto an existing **file** never delete the old item: it goes to the trash first and the answer names it in `replaced_trash_id` (restore it with `POST /api/fs/trash/restore`). A failed move puts the old item back. `rename` never replaces anything. A copy onto an existing **folder** is `409 destination_exists` (no more silent merging). See 4.5. |
| `trash-restore-info` | `POST /api/fs/trash/restore` answers `restored_path` and `renamed`; an unknown id is `404 not_found`. See 4.6. |
| `batch-ops` | `POST /api/fs/batch` runs up to 500 `mkdir`, `rename`, `cut`, `copy` and `trash` operations in order and answers one result for each. See 4.13. |
| `event-origin` | Change-feed events carry `origin`: the `Idempotency-Key` (or a batch operation's own `key`) of the request that caused the change, so a client recognises the echo of its own work exactly. See 4.10. |
| `dir-seq` | `GET /api/fs/properties` has `dir_seq` (the highest change-feed seq of any event at or below the item), and `trash`, `cut`, `rename` and `permanent` accept `If-Dir-Seq` (+ `If-Dir-Epoch`): `412 dir_changed` and nothing is done if something below the folder changed since. See 4.14. |
| `tree-listing` | `GET /api/fs/tree` lists everything below a folder, depth first, in pages (`limit`, `X-Next-Cursor`). See 4.12. |
| `batch-stat` | `POST /api/fs/stat` returns the metadata of up to 200 paths in one request. See 4.12. |
| `item-ids` | (only while the item index is open) Every file and folder has a permanent, opaque `id`, and listings, properties, stat, search, tree, create/rename/cut/copy/upload answers and change-feed events carry it with the `parent_id`. `/api/ping` has `vault_id`. See 4.15. |
| `item-ids-durable` | (only with `item-ids`, and only when the file system holds user extended attributes) The IDs are stored on the items themselves, so they survive the loss of the server's index. Without it they last as long as the index does. See 4.15. |
| `ops-by-id` | (only while the item index is open) Every route that takes a `path` also takes the item's `id`; destinations take `dest_parent_id` + `name`, creations `parent_id` + `name`. The ID is turned into a path under the server's namespace lock, so a queued change lands wherever the item is now. See 4.16. |
| `feed-catchup` | (only while the item index is open) `GET /api/fs/changes?catchup=1` answers a position older than the 50,000 events the journal keeps from the item index (`catchup: true`) instead of `reset`, as long as the index can vouch for every change since. See 4.10. |
| `changes-feed` | `GET /api/fs/changes` tells a client what changed in the storage folder after a sequence number, optionally holding the request until something does (long-poll). See 4.10. |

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
- `X-CloudVault-Epoch` and `X-CloudVault-Seq` (`changes-feed`): the change journal's epoch and latest sequence number **as they were before the directory was read** (also on `304`, and on `GET /api/fs/properties`). The listing is at least as new as that `seq`: every change numbered up to it is already in it. Cache the listing together with these two values, then apply the events of `GET /api/fs/changes?since=<seq>&epoch=<epoch>` on top (section 4.10). A change that happened while the folder was being read can be in the listing and still come as an event later; events are idempotent.

#### Caching with `If-None-Match`
Clients should cache directory listings and send `If-None-Match: <etag>`. If unchanged, the server returns **HTTP 304 Not Modified** with an empty body:
```http
GET /api/fs/list?path=/Documents HTTP/1.1
If-None-Match: "34-1700000000"
```

A conditional request is cheap for the server: it remembers the ETag of each listing together with the journal position it was computed at, and answers `304` **without reading the folder** as long as no journal event can have changed that listing (a change in the folder, in a subfolder's own entries, a rename, an upload, ...). The ETag is the very value a full listing would give, for every combination of `limit`, `cursor` and `item_count` (each is remembered separately). Remembered answers expire after 3 minutes. A file that someone changes **directly on the server machine** (not through the API) invalidates it at once when it adds, removes or renames an entry of that folder (the cache checks the folder's own modification time); a change that leaves the folder's time alone (rewriting an existing file in place, or a change deeper down) is found by the periodic rescan (section 4.10) or when the answer expires. Use the change feed (4.10) rather than polling listings to learn about changes.

#### Response Body (HTTP 200 OK)
`id` and `parent_id` are present only with `item-ids` (4.15), and are left out for an item that has none (a symbolic link); `parent_id` is left out for the storage root.
```json
[
  {
    "id": "k3m5qz7a2vb4n",
    "parent_id": "q7x2d5r9c4hwa",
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
    "dir_etag": "\"dir-17979c1d1f8e3a40-4096\"",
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

> [!WARNING]
> **`dir_etag` describes the folder's own entry, not its content. Do not use it to skip a tree.**
> It is `"dir-<modification time of the folder in nanoseconds, hex>-<size of the folder entry in bytes>"`, quotes included, taken from the folder itself (`stat`). It therefore changes when an entry is **added, removed or renamed directly in that folder** (the file system updates the folder's time), and when the folder's time is set with `/api/fs/touch`. It does **not** change when
> - a file inside is rewritten in place (an upload with the default `conflict=overwrite` truncates and refills the existing file; a save through `/api/fs/content` replaces it), or touched,
> - anything changes in a subfolder (a file added two levels down only moves the time of the folder it was added to), or
> - a file is changed on the machine with no entry added or removed.
>
> So an unchanged `dir_etag` proves nothing about the files below. To learn what changed use the change feed (4.10), or list the folder: the `ETag` of a listing (above) does cover the name, kind, size and time of every direct entry. (A folder's size is whatever the file system reports, for instance `4096` on ext4 and `0` on btrfs; do not read meaning into it.)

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

**Integrity headers.** When the server knows the file's SHA-256 (it was verified at upload, or computed earlier by `GET /api/fs/checksum`) every response for that file carries it, including `206` ranged ones, where it always describes the **whole** file:
```http
X-Checksum-Sha256: 9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08
Repr-Digest: sha-256=:n4bQgYhMfWWaL+qgxVrQFaO/TxsrC4Is0V1sFbDwCgg=:
```
A download never waits for a hash to be computed, so the headers are simply absent for a file whose checksum is not recorded yet. Ask `GET /api/fs/checksum` first when the client wants to verify such a file. See [4.9](#49-file-integrity--checksums).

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
- `sha256`: (Optional) Hex SHA-256 of the corresponding file in `files`; repeat once per file, in the same order, like `mtimes`. A single-file upload may send `X-Checksum-Sha256` as a header instead.
- `upload_length`: (Optional, single file) The file's size in bytes; a single-file upload may send `Upload-Length` as a header instead.

`skipped` is always present (an empty list when nothing was skipped). It names the files that were accepted but not stored: files hit by `conflict=skip`, and desktop junk while `os-junk-filter` is announced. A request whose files were all skipped still answers `200 {"success":true,"uploaded":[],"skipped":[...],"etags":{}}`; for a resumable upload it also carries `"complete":true` and no session is kept.

Every file is checked against what was declared **before** any file of the request is published. A mismatch answers `422 size_mismatch` or `422 checksum_mismatch`, publishes nothing and leaves no spool file behind.

**Response (HTTP 200 OK)**:
```json
{
  "success": true,
  "directory": "/Documents",
  "uploaded": ["report.pdf"],
  "skipped": [],
  "etags": {"report.pdf": "\"1048576-1700000000000000000\""},
  "etag": "\"1048576-1700000000000000000\"",
  "bytes": 1048576,
  "sha256": "9f86d0…"
}
```
`etags` maps every stored file (its final name, as in `uploaded`) to its new ETag, read after the `mtimes` value was applied, so a client does not have to list the folder again; it is `{}` when nothing was stored. `etag` (and the `ETag` header) is the tag of the last stored file. `sha256` (and `checksums`, a name → digest map for multi-file requests) is present when the server verified a declared checksum.

---

### 4.4. Resumable & Chunked Uploads

For large files or unstable network connections, CloudVault provides a resumable upload protocol. A session is identified by an `Upload-ID` chosen by the client and holds exactly one file.

#### Resumable Upload Lifecycle
1. **Start**: `POST /api/fs/upload` as a normal multipart upload (see 4.3) plus the header `Upload-ID` (matching `^[A-Za-z0-9_-]{1,64}$`). The destination `path` is required. Declare the finished file with `Upload-Length` and `X-Checksum-Sha256` (strongly recommended, see below). The file part may contain the whole file or just its first chunk.
2. **Continue**: `POST /api/fs/upload` (or its alias `POST /api/fs/upload/resume`) with `Upload-ID`, `Upload-Offset` (must equal the number of bytes the server holds, and be above 0) and the next bytes as the raw body (`Content-Type: application/octet-stream`). A `multipart/form-data` body with one `files` part (and optionally the `upload_length` / `sha256` form fields) is accepted too, for clients that send every chunk that way (`resume-multipart`); a multipart body with no or several file parts answers `400 invalid_multipart`. Raw is preferred: it is simpler and cheaper.
3. **Commit**: When the declared number of bytes has arrived, the server verifies length and SHA-256, then atomically moves the file into place.
4. **Abort**: `DELETE /api/fs/upload?upload_id=<id>` cancels the session and deletes its data.

If the connection drops, the server keeps what it received. Ask for the offset with the status request below and continue from there.

#### Upload Chunk Request
```http
POST /api/fs/upload HTTP/1.1
Authorization: Bearer <token>
Upload-ID: session-abc-123
Upload-Offset: 5242880
Content-Type: application/octet-stream

<binary chunk bytes>
```

#### Responses
| Situation | Answer |
|---|---|
| Chunk accepted, file not complete (fewer than `Upload-Length` bytes held) | `202 Accepted` `{"success":true,"complete":false,"upload_id":"…","offset":N,"expected_size":M}` and header `Upload-Offset: N` |
| Last bytes arrived, length and checksum verified, file published | `200 OK` `{"success":true,"complete":true,"filename":"…","bytes":M,"sha256":"…","etag":"…","etags":{"…":"…"}}` |
| More bytes than declared, or the wrong length at the end | `422 size_mismatch`. The session and its data are deleted: start over. |
| SHA-256 of the finished file differs from the declared one | `422 checksum_mismatch`. The session and its data are deleted: start over. |
| `Upload-Offset` is not what the server holds | `409 offset_mismatch`. Ask for the status and continue from its offset. |
| `Upload-Length` or checksum differs from the one declared earlier | `409 declared_mismatch` |

> [!IMPORTANT]
> **Declare the length.** A request that ends cleanly is treated as the end of the file *unless* the session declared an `Upload-Length`. Without it the server cannot tell a client that stopped early from one that finished, and it will publish whatever it received. Send `Upload-Length` (and the checksum) on the first request; they may be repeated on later requests but must not change.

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
  "received_bytes": 5242880,
  "expected_size": 10485760
}
```
The offset is always the position the server can continue from.

> [!IMPORTANT]
> **Resilience Guarantees**:
> - **Durable progress**: The offset the server reports has been flushed to disk. While a long request is still streaming, progress is checkpointed every 64 MiB.
> - **Server Persistence**: Incomplete sessions survive server restarts and crashes via sidecars in `<storage>/.cache/uploads/<id>.meta.json`. After a crash the server cuts the spool back to its last checkpoint, so the reported offset may be lower than before the crash. A session whose data was lost is dropped (`404 upload_not_found`): start over.
> - **Concurrency Guard**: A new request for an `Upload-ID` that another request is still writing cancels that older request (`upload-takeover`), waits up to 5 seconds for it to stop and then takes the session. The offset then comes from the bytes the older request had stored, so a continuation with a stale `Upload-Offset` answers `409 offset_mismatch` and the client asks for the offset again. Only when the older request does not stop in time is the answer HTTP `409 upload_in_progress`.
> - **Idle Expiration**: Inactive upload sessions are automatically reaped after 24 hours of inactivity.
> - **Double ETag Validation**: If `If-Match` is specified, the target file is validated before accepting a chunk, and re-validated before committing the final file.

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
*If `dest` exists and `overwrite` is `false`, returns HTTP `409 destination_exists` and nothing changes. If `dest` is an existing folder, the item is moved **into** it (`/Archive/old.txt`), and that is the path checked.*

**Answer** (`safe-replace`):
```json
{ "success": true, "moved": ["/Documents/old.txt"], "etag": "\"...\"", "replaced_trash_id": "1700000000_525761f3_new.txt" }
```
`replaced_trash_id` is always present: empty when nothing stood at the destination. With `"overwrite": true` the old destination is **never deleted**: it is moved to the trash with a manifest first (a file over a file is hard-linked into the trash and then replaced atomically by `rename(2)`, so the destination exists at every moment; a folder, or a trash on another file system, is moved into the trash first and put back if the move then fails), so `POST /api/fs/trash/restore {"id": replaced_trash_id}` brings it back for the usual retention (30 days). The journal gets a `remove` for the replaced path and then the `rename`. A move that fails after the old item was set aside puts it back and answers the error; nothing is lost either way. Moving a folder into itself is refused before anything moves.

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
  ],
  "replaced_trash_ids": { "/Documents/a.txt": "1700000000_525761f3_a.txt" }
}
```
`replaced_trash_ids` (maps the moved path to the trash id of the item it replaced) is present only when something was replaced.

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
If `dest` is an existing folder the copy goes into it. Answer: `{"success": true, "etag": "...", "replaced_trash_id": ""}` (`safe-replace`). If a **file** already stands at the target and the source is a file, the copy replaces it: it is written next to it, fsynced and renamed over it (no half-written file is ever visible), and the old file goes to the trash (`replaced_trash_id`). If the target is a **folder**, or kinds differ (folder over file, file over folder), nothing changes and the answer is `409 destination_exists`: copying a folder onto a folder of the same name used to merge and overwrite the files inside without a trace; ask the user, then trash or rename the old one. Several sources (`"paths"`) answer `{"success": false, "failed": [{"path", "error", "code"}], "replaced_trash_ids": {...}}` with the items that could not be copied named in `failed` (before this, they were skipped silently).

**Durability**: an answer of `200` means the change is on disk: the affected folders (both parents of a move, the trash when an item went in or out) were fsynced before the answer. If the server cannot flush, it answers `500 internal_error` although the change **was made and is not rolled back**; the change feed shows it. After any `5xx` on a write, look at the state (`GET /api/fs/changes`, a listing or `POST /api/fs/stat`) before retrying; a blind retry then answers `409 destination_exists` or `404 not_found` for what had succeeded.

**Concurrency**: changes to the folder tree (new, mkdir, rename, cut, copy, trash, restore, delete and the commit of an upload) are applied one at a time on the server. When several requests race for one name, exactly one succeeds and the others get `409 destination_exists` (or `404 not_found` when the thing they work on was moved or trashed first); every request is checked and carried out as one step, so a queue that is replayed while a user is working cannot interleave with them. Nothing in this list waits for a copy to be written or a delete to finish: a big `copy` is built under a hidden name and appears whole, with a single `add` event.

#### Rename (`POST /api/fs/rename`)
Never replaces an existing item: the kernel refuses (`RENAME_NOREPLACE`), so even a file created at the same moment is not overwritten. `409 destination_exists`, nothing changes.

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

**Answer**: `{"success": true, "item": {"id": "1700000000_525761f3_obsolete.docx", "name": "obsolete.docx", "original_path": "/Documents/obsolete.docx", "is_dir": false, "size_bytes": 2048, "deleted_at": 1700000000, "expires_at": 1702592000}}`. **`item.id` is part of the contract**: keep it, it is what you pass to `trash/restore` to undo the delete (also `replaced_trash_id` from `cut`/`copy` is such an id). The item's manifest is written (and fsynced) **before** the item moves, and removed again if the move fails; if the manifest cannot be written the answer is `500` and the item stays where it was, so an item is never in the trash without being listed and restorable.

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
**Answer** (`trash-restore-info`): `{"success": true, "message": "Restored successfully", "restored_path": "/Documents/obsolete.docx", "renamed": false}`. When something already stands at the original path the item is **not** refused (`409` is not used): it comes back under another name, `restored_path` is that path (for example `/Documents/obsolete_restored_1700000100.docx`) and `renamed` is `true`; the existing item is never touched. Missing folders above the original path are created. An unknown, already restored or purged id (or an id with `/`, `\` or `..`) is `404 not_found`. Errors are the usual ones of the other routes (`403 permission_denied`, `500 internal_error`). The route honours `Idempotency-Key` (a repeat gets the stored answer; without the key a second restore of the same id is `404`). A trash folder entry whose item is gone is no longer listed.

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
  "disk_reserve_bytes": 1073741824,
  "upload_available_bytes": 86870912000,
  "storage_mode": "limit",
  "storage_limit_bytes": 536870912000,
  "storage_used_bytes": 450000000000,
  "vault_bytes": 420000000000,
  "file_count": 14200,
  "dir_count": 850,
  "trash_bytes": 30000000000,
  "trash_count": 120,
  "upload_workers": 4,
  "upload_workers_mode": "auto",
  "cpu_cores": 8
}
```

#### Space Calculation Guidelines for Clients
1. **Available Space**: Use `upload_available_bytes`: the room left for new data. It is `disk_free_bytes` minus the system reserve (`disk_reserve_bytes`, 1 GB by default, never less than 500 MB), or less when the owner set a storage limit and it is closer (`storage_mode: "limit"`: at most `storage_limit_bytes − storage_used_bytes`, where `storage_used_bytes` counts files and trash). Do not use `disk_free_bytes` directly, as uploads will be rejected before the disk is 100% full to protect system stability. With `storage_mode: "max"` there is no cap of its own and `storage_limit_bytes` is `0`.
2. **File Size**: There is no per-file size limit. A file of any size is accepted while it fits in `upload_available_bytes`; one that does not is refused with `507 storage_full` (the storage limit) or `507 insufficient_storage` (the disk) before its data is read when the request declares its length (`Upload-Length`, or `Content-Length`), or as soon as the room runs out otherwise.
3. **Capacity Display**: Display total capacity as used + free, with free = `upload_available_bytes`. Used space is `vault_bytes`, and clients may add `trash_bytes` to it: the trash still takes disk space until it is emptied or expires. `vault_bytes` never includes `.trash` or `.cache`, so the two figures do not overlap. Do not use `disk_total_bytes` or `disk_used_bytes` for a drive's size; they describe the whole server disk, not the vault.
4. **Upload Concurrency**: `upload_workers` is the server's configured maximum parallel upload stream count (auto-tuned based on CPU, drive, and network, or manually configured by the server owner via Dashboard Page 3 bounded between 1 and the evaluator hardware ceiling). `upload_workers_mode` is either `"auto"` or `"manual"`. Clients may read this to tune client-side worker pools.

### 4.9. File Integrity & Checksums

CloudVault checks a file's SHA-256 so a client can prove that what is stored is what it sent, and that what it downloaded is what is stored.

#### Checksum of a stored file (`GET /api/fs/checksum`)
```http
GET /api/fs/checksum?path=/Documents/report.pdf HTTP/1.1
```
```json
{
  "path": "/Documents/report.pdf",
  "algorithm": "sha256",
  "sha256": "9f86d081884c7d659a2feaa0c55ad015a3bf4f1b2b0b822cd15d6c15b0f00a08",
  "size_bytes": 1048576,
  "etag": "\"1048576-1700000000000000000\"",
  "cached": true,
  "changed": false,
  "damaged": false
}
```
- `cached: true` means the value was recorded earlier (at upload, or by a previous call) and the file's size and modification time still match; the file was not read.
- `refresh=1` forces the server to read the file again. Use it to detect silent damage to a stored file (disk bit rot). `sha256` is always the hash of the bytes the server read just now.
- Hashing reads the whole file, so a large file takes a while. The call is cancelled when the client disconnects, and the server hashes at most two files at a time.
- Directories answer `400`, missing paths `404 not_found`.

`GET /api/fs/properties` also carries `sha256` when it is free to give: already recorded, or the file is at most 32 MiB.

#### Damage detection (`damage-detection`)
The server records a file's SHA-256 together with its size and modification time. A refresh that reads **different bytes under the same size and time** is silent damage (bit rot), and since 2026-10-19 it is no longer hidden:
- The recorded (good) checksum is **kept**; it is not overwritten with the damaged one. The file is marked damaged. The mark belongs to the stored file: replacing the file by an upload removes it, and a changed size or time makes it expire. Setting the time through `/api/fs/touch` keeps record and mark.
- The `refresh=1` answer has `changed: true`, `damaged: true`, `previous_sha256` (the recorded good hash), `damaged_sha256` (what the bytes hash to now, also `sha256`) and `damaged_at` (Unix seconds). The same call without `refresh` answers from the record (`cached: true`, the good hash) and still has `damaged: true` with `damaged_sha256` and `damaged_at`.
- Downloads keep carrying the **good** `X-Checksum-Sha256` and `Repr-Digest`, so a whole-file download of a damaged file fails the client's digest check. Ranged reads cannot be checked that way, so a damaged file also sends `X-CloudVault-Damaged: 1` on `/api/fs/raw` and `/files/*` (the bytes are still served), and `GET /api/fs/properties` has `"damaged": true`.
- A refresh that reads the good bytes again (for example after a restore from backup) clears the mark.

**Keeping the damaged copy on purpose.** Send
```http
POST /api/fs/checksum?path=/Documents/report.pdf&refresh=1&accept=1&sha256=<hash you saw> HTTP/1.1
```
The server reads the file, and if it hashes to `sha256` (the parameter is optional) it records that hash and clears the mark; the answer has `accepted: true` and `previous_sha256`. If the file hashes to something else the answer is `409 accept_mismatch` and nothing changes; if it changed while being read, `409 file_changed`. `accept=1` needs `refresh=1` (`400 accept_requires_refresh`) and must be a `POST` (`400 accept_requires_post`), because it changes what the server vouches for.

Limits: records live in extended attributes, so a filesystem without `user.*` attributes records nothing and cannot detect damage; a file whose modification time is changed outside CloudVault loses its record; a copy of a damaged file starts without a record.

#### Recommended client behaviour
- **Upload**: hash the local file, send `Upload-Length` and `X-Checksum-Sha256` with the first request. On `422` re-read the local file and upload again; do not retry the same bytes blindly if the local file changed.
- **Download**: if the response has `X-Checksum-Sha256` (or `Repr-Digest`), hash the received bytes and compare. For a ranged or resumed download, hash the assembled file, not the range. When the header is absent, call `GET /api/fs/checksum`.
- **Sync clients**: keep the server's `sha256` next to your local copy; a later `checksum?refresh=1` that differs while `etag` is unchanged means the stored file was damaged. The server says so itself too (`damaged`, `previous_sha256`).

### 4.10. Change Feed (`GET /api/fs/changes`)

Announced by the `changes-feed` flag. A client that caches folder listings uses it to learn **what changed** instead of listing every folder again. The server keeps a numbered journal of the changes made through the API (and, with a delay of up to the rescan interval, of files added or removed on the machine itself, see below). Authentication and the rules of the other `/api/fs` routes apply; only `GET` and `HEAD` are accepted.

```http
GET /api/fs/changes?since=1042&epoch=9f2c0e5d7a3b4c1e8d6f5a4b3c2d1e0f&wait=25&limit=1000 HTTP/1.1
Authorization: Bearer <token>
```

#### Query parameters
| Parameter | Meaning |
|---|---|
| `since` | The sequence number you have applied. **Omit it to bootstrap**: you get no events, just the current `epoch` and `seq`. |
| `epoch` | The epoch you saw last (optional). If it differs from the server's, you get `reset: true`. |
| `wait` | Seconds to hold the request when nothing newer exists. Default `0`, maximum `30` (larger values are cut to 30). It ends the moment an event arrives, or when you disconnect. |
| `limit` | Maximum events per answer. Default `1000`, maximum `5000`. |
| `catchup` | `1` (or `true`) asks for a catch-up from the item index instead of `reset` when `since` is only too old (`feed-catchup`, below). Without it nothing changes. |

A value that is not a non-negative whole number answers `400` `invalid_request`.

#### Response (HTTP 200)
```json
{
  "epoch": "9f2c0e5d7a3b4c1e8d6f5a4b3c2d1e0f",
  "seq": 1045,
  "events": [
    {"seq": 1043, "op": "add", "path": "/Documents/new.txt", "is_dir": false, "size": 12, "mtime_ms": 1700000000123, "etag": "\"12-1700000000123456789\""},
    {"seq": 1044, "op": "rename", "path": "/Photos/2026", "from": "/Photos/Trip", "is_dir": true, "size": 4096, "mtime_ms": 1700000001000},
    {"seq": 1045, "op": "remove", "path": "/Documents/old.txt", "is_dir": false, "size": 7, "mtime_ms": 1699999999000}
  ],
  "reset": false,
  "more": false
}
```

- `epoch`: identifies this journal. It is created together with the journal file and **changes when the journal starts over** (file missing or damaged, or the server did not shut down cleanly). Sequence numbers only mean something inside one epoch.
- `seq`: the latest sequence number. Remember it, or the `seq` of the last event you applied if the answer was cut short (`more`).
- `events`: events with `seq` greater than `since`, oldest first, at most `limit`. Empty when you are up to date, when you bootstrap, and when `reset` is true.
- A request with `wait` is answered early, with no events and the same `epoch` and `seq` as before, when the server starts to shut down (restart, update). Treat it like a timeout and ask again (after a short pause, or when the connection fails: the server is coming back). The epoch survives a clean restart, so you do not have to list again.
- `more`: `true` when there are more events than `limit`; ask again with `since` = the last `seq` you got.
- `reset`: `true` (with an empty `events`) when you cannot continue from what you have: `epoch` is given and differs, `since` is older than the oldest event the server still keeps (it keeps the latest 50,000), or `since` is greater than the latest `seq`. Throw away what depends on the journal, list again, and start over from `epoch`/`seq` of this answer (or from the headers of your new listing, 4.1).

#### Events
| Field | Meaning |
|---|---|
| `seq` | Strictly increasing, starting at 1 in every epoch. |
| `op` | `add`, `change`, `remove` or `rename`. |
| `path` | Storage path with a leading slash, spelled as in the other endpoints. |
| `from` | Only for `rename`: the old path. |
| `is_dir`, `size`, `mtime_ms` | What the item is now (for `remove`: what it was, or `0` if unknown). `mtime_ms` is in Unix milliseconds, like `modified_at` in listings. |
| `etag` | Files only (not for `remove`): the same value as the listing's `etag`. |
| `id`, `parent_id` | (`item-ids`) The item's permanent ID and the ID of the folder it is in **after** the change; a `remove` carries the ID the item had (a trashed item keeps it, a deleted one never gets it again). Omitted for what has no ID (a symbolic link) and while the server rebuilds its index after a crash (the rescan then reports without IDs, below). The index row is written before the event is recorded, so an event never names an ID the server does not know. |
| `from_parent_id` | (`item-ids`) Only for `rename`: the ID of the folder the item came from (equal to `parent_id` for a rename in place). |
| `origin` | (`event-origin`) Only present when the change was caused by a request that carried an `Idempotency-Key`: that key. For a batch operation (4.13) it is the operation's own `key`, else the key of the batch request. Absent (never `""`) for changes found by the rescan, made by uploads, saves and touches, and by requests without a key. One request can cause several events (a `cut` that replaces a file gives a `remove` and a `rename`; a `mkdir` with new parents one `add` each): all carry its key. Use it to match the echo of your own queued operation instead of guessing from sizes and ETags; a replay of a stored answer causes no event. |

| What happened | Event |
|---|---|
| New file or folder; copy | `add` for the file, or for the root of the copied folder (the content below it is not listed) |
| Upload over an existing file, save, touch | `change` |
| Delete; move to the trash | `remove` |
| Rename; move (cut) | **one** `rename` for the moved root; a folder rename is a single event, so **invalidate by prefix** (everything under `from` is now under `path`) |
| Copy onto an existing file (`safe-replace`) | a `remove` of the replaced file at that path (with the ID it had, `item-ids`) **then** an `add` for the new file |
| Restore from the trash | `add` at the restored path (which may differ from the original if that name was taken) |
| A folder created on the way (an upload into a new folder) | `add` for each folder created, parents first |

Never reported: anything under `.trash` and `.cache`, upload and save temporary files, OS junk while `os-junk-filter` is on, and purging items that are already in the trash.

**Treat every event as "refresh this path".** An `add` can name something you already know (a copy over an existing entry, or an event for a change your own listing already contains). A `remove` for something you do not have, or a `rename` whose `from` you do not know, is not an error. Applying the same event twice is harmless.

#### Catching up from the index (`feed-catchup`)
Announced by `feed-catchup` (only while `item-ids` is). Without it, a client whose `since` fell out of the ring (50,000 events) must list everything again. With `catchup=1` the server answers such a request from its item index: every item remembers the `seq` of the last event about it, so the server can name what changed after `since` without keeping the events.

```http
GET /api/fs/changes?since=412&epoch=9f2c0e5d7a3b4c1e8d6f5a4b3c2d1e0f&catchup=1&limit=1000 HTTP/1.1
```
```json
{
  "epoch": "9f2c0e5d7a3b4c1e8d6f5a4b3c2d1e0f",
  "seq": 61780,
  "catchup": true,
  "events": [
    {"seq": 40113, "op": "add", "path": "/Photos/2026/img.jpg", "id": "k3m5qz7a2vb4n", "parent_id": "q2w4e6r8t0y1u", "is_dir": false, "size": 2048, "mtime_ms": 1700000000123, "etag": "\"2048-1700000000123456789\""},
    {"seq": 41002, "op": "remove", "path": "/Old/gone.txt", "id": "z7x5c3v1b9n2m", "parent_id": "a1s3d5f7g9h0j", "is_dir": false, "size": 7, "mtime_ms": 1699999999000}
  ],
  "reset": false,
  "more": false
}
```
When it is used: `catchup=1`, an explicit `epoch` equal to the server's, a `since` that is not ahead of the latest `seq` but older than the oldest event kept, and an index that can vouch for every change since (below). **Every other case is answered as before**: `reset: true` for another epoch, a `since` ahead of the server or below what the index can vouch for, or while the index is being rebuilt; the normal events when `since` is still inside the ring. Send `catchup=1` always if you like; it only matters when the answer would have been a `reset`.

What the events are: one per item whose last change is after `since`, in the order of that change (`seq` of the event = the `seq` of the item's last event, so several changes to one item are one event), at most `limit`, and never cutting events with the same `seq` across two answers.
- A live item is an **`add`** with its **current** `path`, `id`, `parent_id`, `is_dir`, `size`, `mtime_ms` and `etag` (files). It stands for add, change and rename alike.
- An item that was deleted, trashed, found missing by the rescan, or is below such a folder, is a **`remove`** with its `id`, `parent_id` and the last path the server still knows for it (`path` may be empty when even that is gone). Items below a folder that was trashed or deleted are not listed one by one unless they changed on their own: the folder's `remove` covers them.
- There is no `from`, no `from_parent_id`, no `origin`, and no events for what has no ID (symbolic links).
- `seq` of the answer: when `more`, the `seq` of the last event; ask again with `since` = that. When nothing is left, the journal's `seq` read **before** the index was queried: continue with `since` = `seq` from the normal feed. You may get an event twice (once here, once from the ring); events are idempotent.

What a client does with them (match by `id`, not by path):
- An `add` of an item you know whose `path` or `parent_id` differs: the item (and, for a folder, everything below it) **moved or was renamed**. Rebase what you hold under it by ID. Children of a renamed folder get no event of their own.
- An `add` of a **file** you know with another `etag`: its content changed; fetch it again.
- An `add` of an item you do **not** know: new. For a **folder** also **list it** (`GET /api/fs/list?id=`): a copied or restored folder's children are not listed one by one.
- A `remove`: drop the item by `id`. (A trashed item keeps its ID and can come back as an `add`.)

When the index cannot vouch, the answer is `reset`. It cannot for positions before: an event it could not give an ID to (a symbolic link, a change seen while the index was being rebuilt), the end of a rebuild of the index after a crash, a run of the server without the index, and the deletion of rows retired more than 30 days ago. After such a point the server vouches again for positions at or after it. A new epoch starts afresh: `catchup` is only possible within one epoch.

#### Long-poll loop
```
bootstrap:  GET /api/fs/changes                       -> epoch E, seq N
loop:       GET /api/fs/changes?since=N&epoch=E&wait=25
              events -> apply them, N = last event's seq (or the answer's seq when more=false)
              more   -> ask again at once
              reset  -> re-list what you cached, then bootstrap again
```
At most 64 requests may be waiting at the same time; further ones are answered `429` (`rate_limited`, with `Retry-After`). A waiting request is cancelled the moment the client disconnects. Idle proxies in front of the server must allow responses of more than 30 seconds.

#### Consistency with listings
`GET /api/fs/list` and `GET /api/fs/properties` carry `X-CloudVault-Epoch` and `X-CloudVault-Seq` (see 4.1). Take them from the response you cache; when you then apply the events after that `seq`, nothing is missed.

#### What the journal does not see
A change made by the API is recorded before the API answers. A file that someone adds, changes or removes **directly in the storage folder** (not through the API) is found by a periodic rescan: every 5 minutes (the owner's `rescan_minutes` setting; `0` switches it off) the server reads again the folders that a client listed within the last hour and compares them with what it showed (names, kinds, sizes and times). The differences become `add`, `change` and `remove` events, never twice for what the API already recorded. With `item-ids` they carry IDs, and a move is reported as a move:

- **A `mv` made on the server is ONE `rename` event** with the item's `id`, its new `parent_id` and the `from_parent_id` it left, also when the item went to another watched folder (`from` may be a folder nobody watches). A moved folder is one event, not one per child; the IDs of everything below it are unchanged.
- **An item that is missing** is a `remove` with its ID. The ID is not retired: if the same item (same mark, or, without `item-ids-durable`, the same inode) shows up later in a watched folder, it is an `add` with the same `id` (the `remove` was already sent), so an ID-keyed client may keep what it has for it for a while. Only a delete through the API, emptying or purging the trash, and the walk after a crash retire IDs.
- **A new file or folder** gets an `id` and `parent_id` in its `add`. Giving the ID changes the file's ctime, not its mtime, so its ETag stays as the event says.
- **A copy made with `cp -a`** carries the original's mark; the original keeps its ID and the copy is an `add` with a NEW `id`.
- **A file replaced by rename-over** (an editor's save) is a `remove` of the old `id` and then an `add` with a new one, in this order.
- The removes of a round are recorded after its adds and changes, so a remove can come later in the feed than the add of the next file; treat events as "refresh this path" as always.
- **A read that meets such a change announces it too.** If a listing, `properties`, `stat`, `tree` or `search` finds an item the server had down as lost (it came back) or as somewhere else (moved on the server machine before the rescan came round), the server records the event before it answers: an `add` with the item's `id` and `parent_id` for a lost item that is back, a `rename` (same `id`, `from`, `from_parent_id`) for a moved one, and, if the item took the name of another, a `remove` of that item's `id` first. The rescan does not report it a second time.
- While the server rebuilds its index (the walk after a crash, `item-ids` present but lookups not yet possible) the rescan reports without IDs, as before, and the walk then settles them.

Everything else about the rescan is unchanged: So such a change reaches the feed with a delay of up to the rescan interval, only for folders a client has listed (a folder nobody lists is not watched), and, when the file system is slow, in small batches. A subfolder whose own time changed shows up as a `change` of that folder. Do not rely on the feed alone for folders nobody lists, and list a folder again when you open it after a long time.

### 4.11. Idempotency Keys (`Idempotency-Key`)

Announced by the `idempotency-key` flag. A client that sent a create, rename, copy, move or delete and never saw the answer (the connection dropped) cannot tell whether it happened. Send the request with a unique `Idempotency-Key` header, and repeat it with the **same key and the same request** when in doubt: the server then returns the answer it gave the first time and does nothing again.

```http
POST /api/fs/rename HTTP/1.1
Authorization: Bearer <token>
Idempotency-Key: 6f1c0e0e-8c0e-4f43-9a58-1f3d6d2d6b9a
Content-Type: application/json

{"src": "/Documents/a.txt", "dest": "/Documents/b.txt"}
```

**Covered routes**: `POST /api/fs/new`, `/api/fs/mkdir`, `/api/fs/rename`, `/api/fs/copy`, `/api/fs/cut`, `POST /api/fs/trash` and `/api/fs/trash/restore`, `DELETE /api/fs/trash`, `POST`/`DELETE /api/fs/permanent` (and `/api/fs/delete`). **Not covered**: uploads (they have their own resume logic) and every `GET`/`HEAD`; a header on those is ignored.

| Rule | Behaviour |
|---|---|
| Key | 1 to 128 visible ASCII characters (`0x21`-`0x7E`: no space, no control characters, no non-ASCII), else `400` `invalid_idempotency_key`. Use a random UUID per operation. |
| Same key, same request | The stored status, body and headers (`ETag`, `Content-Type`, ...) are returned with the extra header `Idempotent-Replayed: true`. Nothing is carried out again and nothing is added to the change journal. |
| "Same request" | Same method, path and query, `If-Match` header and body bytes. |
| Same key, different request | `422` with `{"code": "idempotency_key_reuse"}`. Nothing is carried out. |
| First request still running | The repeat waits for it and gets its answer (`Idempotent-Replayed: true`). If it is still running after 30 seconds the repeat answers `409` `in_progress` with `Retry-After: 1`. |
| What is stored | Every answer below `500`, **including refusals** (`404`, `409`, `412`, ...): repeating a refused request with the same key gives the same refusal even if the cause is gone. Use a new key to try again. A `5xx` answer (or a crash) is **not** stored, so a repeat runs the request again. |
| How long | Without `idempotency-persistent`: 10 minutes, at most 2,000 keys, in memory (older servers). With it: **24 hours** after the request finished, at most 20,000 answers and 64 MB of stored bodies (the oldest finished one is dropped first), **kept across restarts** in `<storage>/.cache/idempotency/answers.log` (mode 0600, hidden like the journal). Answers larger than 1 MiB are not stored. Requests still running are not saved: a restart in the middle of one forgets it, and the repeat runs it. |
| Crash window | The file is fsynced in batches of at most 100 ms and when the server stops cleanly. If the machine loses power in the 100 ms after an answer, the answer is missing afterwards and the repeat runs the request again; it then fails the way any repeat does (`409 destination_exists`, `404 not_found`). Treat those as "probably done" when you replay a queue. |
| Damaged file | A missing or damaged answer file starts empty (a warning is logged); nothing else is affected. |
| Body size | A request body over 1 MiB on these routes answers `413` `request_too_large`. |

The key is not tied to a user: the server has one master password, so any client holding a session shares the key space. Generate keys that cannot collide.

### 4.12. Recursive Listing and Batch Stat (`tree-listing`, `batch-stat`)

For a client that has to learn a whole folder tree or check many names, instead of one `list` per folder or one `properties` per name.

#### Paged tree (`GET /api/fs/tree`)
```http
GET /api/fs/tree?path=/Documents&limit=1000&cursor=/Documents/Projects/a.txt HTTP/1.1
Authorization: Bearer <token>
```
| Parameter | Meaning |
|---|---|
| `path` | Folder to walk (default `/`). Its own entry is not listed; everything below it is. |
| `limit` | Entries per page. Default `1000`, maximum `5000` (larger values are cut to 5000); `0`, negative or not a number answers `400` `invalid_request`. |
| `cursor` | The `X-Next-Cursor` of the previous page. It must be a path below `path` (`400` `invalid_path` otherwise). |

The answer is a JSON array in **depth-first order**: a folder comes before its content, and the entries of every folder are in name order (the order of `GET /api/fs/list`). Each entry is
```json
{"name": "a.txt", "path": "/Documents/Projects/a.txt", "is_dir": false, "size": 1024, "mtime_ms": 1700000000123, "etag": "\"1024-1700000000123456789\""}
```
(`etag` for files only, the same value as in listings; `mtime_ms` is `modified_at`.) Response headers: `X-Next-Cursor` (the `path` of the last entry of this page, present only when more follow; send it back as `cursor`), and `X-CloudVault-Epoch` / `X-CloudVault-Seq` (4.1), taken before the first folder is read. The same entries are left out as in listings (`.trash`, `.cache`, temporary files, OS junk). A link to a folder is listed as a folder but not entered. The cursor is compared by path, not looked up, so a page can be resumed even if the entry it names was deleted between requests; but a tree that changes while you page can show an entry twice or miss one, so apply the change feed (4.10) from the `X-CloudVault-Seq` of your **first** page.

#### Batch stat (`POST /api/fs/stat`)
```http
POST /api/fs/stat HTTP/1.1
Authorization: Bearer <token>
Content-Type: application/json

{"paths": ["/Documents/a.txt", "/Documents/gone.txt", "/Photos"]}
```
```json
{
  "results": [
    {"path": "/Documents/a.txt", "exists": true, "entry": {"name": "a.txt", "path": "/Documents/a.txt", "is_dir": false, "size_bytes": 1024, "modified_at": 1700000000123, "etag": "\"1024-1700000000123456789\"", "...": "same fields as a listing entry"}},
    {"path": "/Documents/gone.txt", "exists": false},
    {"path": "/Photos", "exists": true, "entry": {"name": "Photos", "is_dir": true, "dir_etag": "...", "...": "..."}}
  ]
}
```
One result per path, in request order. `entry` is the object a listing gives for that item (without `item_count`). A path that cannot be looked at has `exists: false` and `error`: `invalid_path` (it escapes the storage folder or is malformed) or `permission_denied`; a missing item is just `exists: false`. At most 200 paths (`400` `too_many_paths`); an empty or malformed body is `400` `invalid_request`. The answer carries `X-CloudVault-Epoch` and `X-CloudVault-Seq`, read before any path is looked at. It only reads, although it is a `POST` (the list does not fit in a URL).

### 4.13. Batch Operations (`POST /api/fs/batch`, `batch-ops`)

For a client that queues renames, deletes and new folders while the server is unreachable and replays them later: one request, many operations, one result for each.

```http
POST /api/fs/batch HTTP/1.1
Authorization: Bearer <token>
Idempotency-Key: 0b7e5c2e-5a38-4b8e-9d51-0f6a8c1d2e44
Content-Type: application/json

{
  "stop_on_error": false,
  "ops": [
    {"id": "a1", "op": "mkdir",  "path": "/Photos/2026"},
    {"id": "a2", "op": "rename", "src": "/Photos/img.jpg", "name": "beach.jpg", "if_match": "\"3f-18c\"", "key": "op-a2"},
    {"id": "a3", "op": "cut",    "src": "/Inbox/a.pdf", "dest": "/Docs", "overwrite": true},
    {"id": "a4", "op": "copy",   "src": "/Docs/a.pdf", "dest": "/Backup/a.pdf"},
    {"id": "a5", "op": "trash",  "path": "/Old/scratch.txt", "permanent": false}
  ]
}
```

| Op | Fields | Same as |
|---|---|---|
| `mkdir` | `path` (and optionally `name`, joined to it) | `POST /api/fs/mkdir` |
| `rename` | `src` (or `path`), and `dest` or `name` (the new name in the same folder), `if_match` | `POST /api/fs/rename` |
| `cut` | `src` (or `path`), `dest`, `overwrite`, `if_match` | `POST /api/fs/cut` (single `src`) |
| `copy` | `src` (or `path`), `dest`, `if_match` | `POST /api/fs/copy` (single `src`) |
| `trash` | `path` (or `src`), `permanent`, `if_match` | `POST /api/fs/trash` |

Every operation is carried out by the handler of its single-request counterpart with the same JSON and `If-Match` header, so the validations, the errors (`not_found`, `destination_exists`, `etag_mismatch`, `permission_denied`, `insufficient_storage`, ...), the durability (4.5) and the **journal events are exactly those of the single calls**. `id` is yours (echoed back, any string, optional). At most **500** operations (`400 too_many_ops`) and a body of at most 1 MiB (`413 request_too_large`); an empty list is `400 invalid_request`. Operations run **in order**; each takes the server's namespace lock on its own, so other clients can work in between (the batch is not atomic).

**Answer** (`200` whenever the batch itself was understood, even if operations failed):
```json
{
  "results": [
    {"id": "a1", "ok": true,  "status": 200, "code": "", "replaced_trash_id": ""},
    {"id": "a2", "ok": true,  "status": 200, "code": "", "etag": "\"4a-18d\"", "replaced_trash_id": ""},
    {"id": "a3", "ok": true,  "status": 200, "code": "", "etag": "\"2a0-18d\"", "replaced_trash_id": "1700000000_525761f3_a.pdf"},
    {"id": "a4", "ok": false, "status": 409, "code": "destination_exists", "error": "Destination item already exists", "replaced_trash_id": ""},
    {"id": "a5", "ok": true,  "status": 200, "code": "", "item": {"id": "1700000100_9c1d02aa_scratch.txt", "original_path": "/Old/scratch.txt", "...": "..."}, "replaced_trash_id": ""}
  ],
  "applied": 4,
  "stopped": false
}
```
A failed operation has `ok: false`, its HTTP-equivalent `status` and `code`, and a generic `error` text. `etag` is the item's new ETag where the single route gives one. `item` (trash) is the trash item, `item.id` being the undo handle for `trash/restore`; `replaced_trash_id` names the item `cut`/`copy` replaced (`safe-replace`). `applied` counts the operations that succeeded.

**`stop_on_error: true`**: the operations after the first failure are **not run**; their results are `{"id": "...", "ok": false, "skipped": true, "code": ""}` (no `status`) and `stopped` is `true`. Without it every operation runs.

**Replaying** (4.11 applies):
- The **whole request** honours `Idempotency-Key`: a repeat of the same body returns the stored answer with `Idempotent-Replayed: true` and runs nothing; the same key with another body is `422 idempotency_key_reuse`. A batch always runs to the end, also when the client has disconnected, so the answer stored for the key is the complete one.
- Each operation may carry its own **`key`**. It is the same store and the same rule as a single request with that `Idempotency-Key` and that JSON: a stored answer comes back as the operation's result with `"replayed": true` and nothing runs again (also a stored refusal); the same key with another operation is `422 idempotency_key_reuse` in the result; an invalid key is `400 invalid_idempotency_key`. So a batch that was cut off half way can be **sent again whole**, and only the operations that were missing run. A key given on an operation also works as the `Idempotency-Key` of the equivalent single request, and the other way round.
- Answers are kept for 24 hours and across restarts (`idempotency-persistent`).

Authentication, the cross-site write check and the other rules are those of the other `POST /api/fs` routes. `GET` answers `405`.

### 4.14. Folder Sequence for Preconditions (`dir-seq`)

`dir_etag` (4.1) only covers a folder's own entries, so a queued delete or rename of a **folder** cannot tell with it whether someone added or changed files inside, deep or not. `dir_seq` can.

`GET /api/fs/properties?path=/Projects` answers, besides the usual fields, **`"dir_seq": 1043`** (also for a file): the highest change-feed `seq` (4.10) of any event **at or below** that path, so an `add`, `change`, `remove` or `rename` of the folder itself or of anything inside it, at any depth, raises it, and changes elsewhere do not. Read together with the epoch in the `X-CloudVault-Epoch` header of the same answer (the number is read before the folder, like the journal position, so it can only be too low, never too high).

Send both back with the operation:
```http
POST /api/fs/trash HTTP/1.1
If-Dir-Seq: 1043
If-Dir-Epoch: 9f2c0e5d7a3b4c1e8d6f5a4b3c2d1e0f
Content-Type: application/json

{"path": "/Projects"}
```
`POST /api/fs/trash` (also `permanent: true`), `POST /api/fs/cut` (single `src`), `POST /api/fs/rename` and `POST`/`DELETE /api/fs/permanent` accept the headers; batch operations (4.13) take `if_dir_seq` and `if_dir_epoch`. If the item's current `dir_seq` is **greater** than `If-Dir-Seq`, the server answers **`412 dir_changed` and does nothing**; otherwise the operation runs. The check and the operation happen in one step under the server's namespace lock. A malformed number is `400 invalid_request`; without the header nothing is checked.

What makes a number "too old" (answered `dir_changed`, always on the safe side):
- **A server restart**: the table lives in memory. After a start every folder reports at least the journal seq of that start, so a number you read before the restart fails (read it again; the number you read after the restart works). The journal epoch survives a clean restart (4.10).
- **A full table**: it keeps 100,000 folders; when it is full the ones with the lowest numbers are dropped and every folder then reports at least the highest number dropped.
- **Another epoch**: when the journal starts over (file missing or damaged, an unclean shutdown) its numbers restart at 1, so an old number could look current. **Always send `If-Dir-Epoch`** (the epoch you read the number in): a different epoch fails with `dir_changed`. Without it only the number is compared.

Limits: it detects what the server's journal sees. Changes made directly on the disk behind the server's back reach the journal with the rescan (up to `rescan_minutes`, 4.10), and an upload or save that finishes in the same few milliseconds as the check is numbered just after it. It is a safety net for queued destructive operations, not a lock. On `412` the client lists the folder (or reads the change feed), shows the user what changed, and repeats the operation with a fresh number if they still want it.

---

### 4.15. Permanent Item IDs (`item-ids`, `item-ids-durable`)

Announced by `item-ids` (and `item-ids-durable`, below). A path changes whenever the item or any folder above it is renamed or moved; an ID does not. Use `id` instead of the path wherever you need to know that two answers are about **the same item**: cache keys, open files, upload journals, an offline queue.

- An ID is an **opaque string** (today 13 lowercase letters and digits). Do not parse it, order it or assume a length. Files and folders share one ID space; the storage root has one too (`id` of `GET /api/fs/properties?path=/`).
- An ID **never changes and is never handed out again**, not to a new item that takes the name of a deleted one. After a delete the ID is only remembered by the server (for 30 days) so that it cannot come back.
- `/api/ping` has `vault_id`: the ID of the storage folder. If it differs from the one you stored, throw away everything keyed by item ID and list again.
- IDs are accepted in requests: see 4.16 (`ops-by-id`). Positions older than the change journal's ring can be caught up from the index (`feed-catchup`, 4.10).

#### Where IDs appear
| Answer | Fields |
|---|---|
| `GET /api/fs/list`, `GET /api/fs/properties`, `POST /api/fs/stat` (`entry`), `GET /api/fs/search` | `id`, `parent_id` on every item |
| `GET /api/fs/tree` | `id`, `parent_id` on every entry |
| `POST /api/fs/new`, `/mkdir` | `id`, `parent_id` and `item` (the created item, as a listing shows it) next to `path` |
| `POST /api/fs/rename`, `/cut`, `/copy` (single `src`) | `id`, `parent_id` of the item now at the destination: the same ID as before for `rename` and `cut`, a **new** one for `copy` |
| `POST /api/fs/cut`, `/copy` with `paths` | `ids`: `{source path: id}` of the moved or new items (only for those that succeeded) |
| `POST /api/fs/upload`, resumed uploads | `ids`: `{stored name: id}` next to `etags` (also when `uploaded` is empty), and `id` of the last file stored |
| `POST /api/fs/trash` | `item.item_id`: the ID the item keeps in the trash. `GET /api/fs/trash` lists `item_id` for each trash item |
| `POST /api/fs/trash/restore` | `restored_id`: the same ID the item had before it was trashed, also when it came back under another name |
| `permanent` deletes | `id` that was retired |
| `POST /api/fs/batch` results | `item_id` and `parent_id` of the item made, moved or trashed. (`id` stays your own operation id.) A `mkdir` result also has `item` |
| change-feed events | `id`, `parent_id`, and `from_parent_id` for `rename` (4.10) |

#### What keeps the ID
| Operation | ID |
|---|---|
| rename, move (also across file systems) | kept |
| upload over a file, `POST /api/fs/content`, touch | the file's ID is carried to the new content |
| copy | **new** IDs for the copy and for everything inside it |
| `cut`/`copy` with replacement | the replaced item goes to the trash **with its own ID**; the item at the name has the moved item's ID (`cut`) or a new one (`copy`). The feed says so: a `remove` naming the replaced item's ID (and its folder), then the `rename` (`cut`) or `add` (`copy`) |
| trash, restore | kept |
| delete for good, purge, empty the trash | retired for ever |

The IDs in an answer are the ones the operation itself used, read under the server's lock when it placed or retired the item, not looked up again afterwards: an upload answers the ID it put on the stored file, a permanent delete the ID it retired.

#### Caching
The `ETag` of a listing covers every entry's `id` and `parent_id` as well as its name, kind, size and time, so a `304` is still exact: renaming an item in place changes the name (same `id`), a copy adds entries with new IDs. Listings answered while the server rebuilds its index after a crash (below) may be answered without or with IDs that are corrected afterwards; they are not remembered across the end of the rebuild.

#### Known limits
- **An editor on the server machine that saves by "write a new file and rename it over the old one"** gives the file a new ID: the new file has no mark. Through the API a save keeps the ID. The server hands the old ID to a file without one only when it can tell they are the same item.
- **Hard links** share one inode and so one mark: the first name keeps the ID, every further name gets an ID that exists only in the server's index.
- **File systems without user extended attributes** (`item-ids-durable` is absent): IDs live in the server's index only. They are followed through renames made outside the API by device and inode, and they are lost with the index (a new `vault_id` then tells you).
- **Tools that drop extended attributes** (`rsync` without `-X`, a copy to another file system, some backups) give every item a new ID unless the index survives and the server can match the items by place; clients then see removes and adds, as without item IDs.
- A **symbolic link or special file** has no ID.
- After a crash, or when the index is missing or from another storage folder, the server **walks the storage folder** in the background (a `lstat` and a `getxattr` per item) and settles duplicates: an ID found on two items (a `cp -a` made on the server) stays with the one it was first given to, the other gets a new ID. Paths work during the walk.
- Changes made outside the API reach the feed through the rescan, with IDs (4.10). A tool that moves an item *and* drops its mark (a copy to another file system, `rsync` without `-X`) is a `remove` and an `add` with a new ID; so is a rename-over, and, on a file system without attributes, a move across file systems.

### 4.16. Addressing Items by ID (`ops-by-id`)

Announced by `ops-by-id` (only while `item-ids` is). A client that queued "rename item X" while it was offline can send exactly that: the server finds X wherever it is now, also when a folder above it was renamed or moved meanwhile (pCloud's `renamefile fileid / tofolderid / toname`). Without the flag, send paths as before; do not send the fields below.

#### The rules
- **Wherever a route takes `path`, it also takes `id`.** Sending both is `400 path_and_id`. The same holds for a destination: `dest_parent_id` (+ `name`) instead of `dest`, and `parent_id` (+ `name`) instead of `path` + `name` when something is created. An ID that is not shaped like one (13 lowercase letters and digits) is `400 invalid_id`; with `item-ids` off every ID is `400 ids_unsupported`.
- **The ID is turned into a path inside the same critical section as the change**, under the namespace lock that serialises every namespace change. A rename of a folder above the item cannot slip in between, so the server never acts on a path that was already stale. (A read takes the lock for the lookup only.) A copy, which copies its data for a long time without the lock, resolves its IDs when it starts; a folder renamed during a big copy makes the commit fail instead of landing somewhere else.
- **The server never acts on a guess.** It follows the item's parents in its index, then checks the disk: the item at that path must carry the ID (extended attribute) or, without `item-ids-durable`, be on the inode the index recorded. If not, the answer is `409 id_stale` and nothing was changed.
- `If-Match`, `If-Dir-Seq` + `If-Dir-Epoch` and `Idempotency-Key` work exactly as with paths. The idempotency fingerprint covers the body and the query, so a repeat of the same request by ID returns the stored answer; the same key with another `id` is `422 idempotency_key_reuse`.

#### Errors
| Status | `code` | Meaning & what to do |
|---|---|---|
| `404` | `not_found` | No item has this ID, or it was deleted for good (its ID is retired). Drop it from your queue. |
| `404` | `in_trash` | The item (or a folder above it) is in the trash. Restore it (`POST /api/fs/trash/restore` with the trash `id`) or drop the change. |
| `409` | `id_stale` + `Retry-After: 5` | The index and the disk disagree about where the item is (a change made on the server machine that the periodic rescan has not seen yet, or a row that was lost). Nothing was changed. Retry later, or use the path. |
| `503` | `index_rebuilding` + `Retry-After` | The server is rebuilding its index after a crash. Paths work meanwhile; retry the request by ID later. |
| `400` | `ids_unsupported` | Item IDs are off on this server. |
| `400` | `invalid_id` | The string is not shaped like an ID. |
| `400` | `path_and_id` | The request named an item both by path and by ID. |
| `400` | `not_a_directory` | A `dest_parent_id`/`parent_id` is a file. (`not_a_file`: an ID that must be a file, for `content` or an upload over a file, is a folder.) |
| `400` | `invalid_name` | `name` is not a single file name (empty, `.`, `..`, or it contains `/`, `\` or NUL). |

Never retry `id_stale` in a tight loop; wait at least `Retry-After`. Everything else about an error is as for a path (`403`, `409 destination_exists`, `412 etag_mismatch`, `412 dir_changed`, ...). Errors never contain a path of the server.

#### Routes
| Route | By ID |
|---|---|
| `GET /api/fs/list`, `/api/fs/properties`, `/api/fs/tree`, `/api/fs/search` (start folder) | `?id=`. `properties` answers the item with its current `path` (and `id`, `parent_id`, `dir_seq`). `list`, `tree`, `search` take a folder; the root's ID is the ID of `path=/`. |
| `POST /api/fs/stat` | `{"ids": [...]}` instead of `paths` (max 200; not both). Each result has `id` and the current `path`; `exists:false` for an unknown or retired ID, plus `error` (`in_trash`, `id_stale`, `index_rebuilding`) when the item cannot be looked at. |
| `GET /api/fs/raw?id=`, `GET /files/?id=`, `GET /api/fs/download?id=` (or `ids=a,b` / repeated `ids=` for an archive) | The file is opened inside the lookup's critical section, so a rename cannot slip in. Range, `ETag` and digest headers as for a path. |
| `GET /api/fs/checksum?id=`, `GET /api/fs/content?id=` | `checksum` answers the current `path`. |
| `POST /api/fs/content {"id","content"}`, `POST /api/fs/touch {"id","mtime_ms"}` | The file keeps its ID. A save whose item is renamed or moved while the data is written answers `409 id_stale` (nothing is published at the old path); send it again. |
| `POST /api/fs/rename {"id","name"}` | `name` is the new name inside the folder the item is in **now**. Only `name`: to move the item to another folder use `cut`. Answers `new_path`, `id`, `parent_id`. |
| `POST /api/fs/cut`, `POST /api/fs/copy` | Source: `id` (one) or `ids` (many) instead of `src` / `paths`. Destination: `dest_parent_id` instead of `dest`: the item goes **into** that folder. With `name` (one item only) the item gets that name there (`dest_parent_id/name`, which behaves as the path `dest` does: an existing folder of that name receives it, an existing file is `409 destination_exists` unless `overwrite`). The single form answers `id`, `parent_id` and the item's current `path`. The multi forms answer `moved` (the IDs moved), `failed` (`{"id","code","error"}` per item; `code` can be `not_found`, `in_trash`, `id_stale`, ...), `ids` (`{source id: id of the item now}`; for `copy` the new IDs) and `replaced_trash_ids` keyed by source ID. `If-Match` and `If-Dir-Seq` work on the single form only, as before. |
| `POST /api/fs/trash {"id"}` (also `"permanent":true`), `POST` or `DELETE /api/fs/permanent` with `id` in the body or `?id=` | Here `id` is the **permanent item ID**. `POST /api/fs/trash/restore {"id"}` and `DELETE /api/fs/trash?id=` still take the **trash item's** `id` (the string `POST /api/fs/trash` answered in `item.id`). |
| `POST /api/fs/new`, `/api/fs/mkdir {"parent_id","name"}` | Makes `name` inside the folder `parent_id`, which must exist (no folders are created on the way). Answers `path` (where it is now), `id`, `parent_id`, `item`. |
| `POST /api/fs/upload`, `/api/fs/upload/resume` | Form fields (or query parameters) `parent_id` [+ `name`] instead of `path`/`dir`, or `id` to overwrite that file. See below. |

Not covered: thumbnails, video streaming and HLS, `trash` listing, `upload/status` and `abort` (those take an upload or trash ID of their own). Use `GET /api/fs/properties?id=` to get the path for them.

#### Uploads
`parent_id` names the folder the file goes into; `name` (optional, one file) is the file's name there, else the name of the uploaded part. `id` names an **existing file to overwrite**, wherever it is now (its name is kept, `name` is refused, one file only); it keeps its ID like any upload over a file. `conflict` and `If-Match` work as for a path. The folder or file is found, checked and filled in one critical section when the file is placed.

A **resumable upload** started this way keeps its target in the session: the sidecar holds `parent_id`/`id` and `name`, not a path, and resolves it **again when the last byte has arrived**. A folder renamed or moved between the chunks still gets the file; the answer's `filename` and the feed event say where it landed. If the target went away meanwhile, the final request fails with the same codes as above: `404 not_found` or `404 in_trash` (the session and the data are dropped), `409 id_stale` or `503 index_rebuilding` (the session and the data are **kept**; send an empty chunk at `Upload-Offset` = the size you uploaded after `Retry-After`).

#### Batch
`POST /api/fs/batch` ops take the same fields: `item_id` (the item), `parent_id` (the folder a `mkdir` makes its folder in), `dest_parent_id` and `name` (the new name for `rename`, or the name inside `dest_parent_id` for `cut`/`copy`). `id` stays your own operation id. Each op fails or succeeds on its own with the single route's `status` and `code` (`in_trash`, `id_stale`, `path_and_id`, ...), and `stop_on_error` skips the rest as before. An op's `key` replays by ID like a single request.

#### Recommended client behaviour
Queue changes with `id` (and `dest_parent_id`) for every item the server has told you about; use the path only for items that do not exist on the server yet, and replace your temporary local ID with the `id` of the answer (`mkdir`, `new`, `upload`) before sending changes that depend on it. On `404 not_found` drop the change, on `404 in_trash` ask the user, on `409 id_stale` / `503 index_rebuilding` retry after `Retry-After` (and, after several tries, fall back to the path you last knew).

---

## 5. WebDAV (removed)

WebDAV (`/dav/`) was removed on 2026-10-19, together with the `webdav_quota` feature flag. It was the one write path without integrity checks. Every method on `/dav` and `/dav/...` answers `404` with `{"code":"not_found"}`. Use the JSON API under `/api/fs`; its space figures are in section 4.8.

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
| `400` | `invalid_checksum` | A SHA-256 is not 64 hexadecimal characters. |
| `400` | `invalid_upload_length` | `Upload-Length` is not a non-negative integer. |
| `400` | `destination_required` | A resumable upload must name its destination `path`. |
| `400` | `invalid_multipart` | A multipart continuation chunk had no file part, more than one, or could not be parsed. The session was deleted: start over. |
| `400` | `single_file_session` | A resumable `Upload-ID` carries one file; send several files without an ID or use one ID per file. |
| `401` | `no_password` | Request lacks credentials. Prompt user to sign in. |
| `401` | `bad_password` | Master password or token signature is invalid. |
| `401` | `token_expired` | Session token has expired. Renew session via `POST /api/login`. |
| `403` | `permission_denied`| Server filesystem permissions prevented reading or writing. |
| `404` | `not_found` | File or folder does not exist at the specified path, or no item has the ID you sent (4.16). |
| `404` | `in_trash` | `ops-by-id`: the item named by ID is in the trash (4.16). |
| `409` | `id_stale` | `ops-by-id`: the server's index and the disk disagree about where the item is. Nothing was changed; retry after `Retry-After` or use the path (4.16). |
| `503` | `index_rebuilding` | `ops-by-id`: the server is rebuilding its item index. Retry after `Retry-After`; paths work (4.16). |
| `400` | `path_and_id` | The request named an item both by path and by ID (4.16). |
| `400` | `invalid_id`, `ids_unsupported`, `not_a_directory`, `not_a_file`, `invalid_name` | `ops-by-id` input errors, see 4.16. |
| `400` | `invalid_idempotency_key` | The `Idempotency-Key` header is empty, longer than 128 characters, or not visible ASCII. |
| `400` | `too_many_ops` | A batch (4.13) holds more than 500 operations. Nothing ran. |
| `413` | `request_too_large` | The body of a request that carries an `Idempotency-Key` is over 1 MiB. |
| `422` | `idempotency_key_reuse` | This `Idempotency-Key` was already used for a different request. Use a new key. Nothing was carried out. |
| `409` | `in_progress` | The first request with this `Idempotency-Key` is still running after 30 seconds. Repeat it later. |
| `409` | `destination_exists`| Move or rename target already exists. Prompt user to overwrite or rename. |
| `409` | `offset_mismatch` | `Upload-Offset` is not the number of bytes the server holds. Query the status and continue from its offset. |
| `409` | `declared_mismatch` | `Upload-Length` or the checksum contradicts the one declared when the session started. |
| `409` | `accept_mismatch` | `POST /api/fs/checksum?accept=1&sha256=…`: the file no longer hashes to the value to keep. Nothing was changed. |
| `409` | `file_changed` | The file changed while it was being hashed. Try again. |
| `409` | `upload_in_progress`| Another request is writing this `Upload-ID` and did not stop within 5 seconds of being cancelled (see `upload-takeover`). |
| `412` | `dir_changed` | The item has events newer than the `If-Dir-Seq` you sent (a file was added or changed inside a folder, the server restarted, the journal epoch differs). Nothing was done. Read `dir_seq` again (4.14). |
| `412` | `etag_mismatch` | Target file has changed since the client's `If-Match` tag was acquired. Refresh file metadata. |
| `422` | `size_mismatch` | The uploaded size differs from the declared `Upload-Length`. The session was deleted; upload again from the start. |
| `422` | `checksum_mismatch` | The uploaded data does not match the declared SHA-256. The session was deleted; upload again from the start. |
| `429` | `rate_limited` | Too many failed sign-in attempts. Back off for `Retry-After` seconds. |
| `507` | `storage_full` | The storage folder reached the owner's storage limit (`storage-limit`). Nothing more is accepted until files are deleted or the trash is emptied. A resumable session refused before it took data is kept; one that ran out mid-transfer is dropped. |
| `507` | `insufficient_storage`| The server disk is down to its reserve, or its free space cannot be read. Alert user to free disk space. Video streaming (`/api/fs/video/hls/*`) answers this too when there is no room to prepare (transcode) the video: playing the file as stored (`/api/fs/raw`) needs no room. |
