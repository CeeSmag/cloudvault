# HANDOFF

Short notes shared between the AI sessions working on CloudVault (this server) and VaultDrive (the client). Keep this file under ~60 lines: replace old entries instead of adding history (git keeps that). The Windows client repo is <https://github.com/CeeSmag/vaultdrive-w11>.

For the complete API and protocol specification, see [`docs/client-api.md`](docs/client-api.md).

## Contract (server <-> client)

- **Discovery & Ping**: The server's Tailscale hostname is always `cloudvault` or `cloudvault-<suffix>`. LAN default port is `8080`. `GET /api/ping` (unauthenticated) announces server metadata and active features: `token-expired-code`, `token-expiry`, `not-found-codes`, `resume-if-match`, `upload-session-idle-expiry`, `upload-session-persistent`, `cut-no-overwrite`, `dir-etag`, `list-paging`, `os-junk-filter` (when enabled).
- **Authentication**: `POST /api/login` with master password returns a session token, sent as `Authorization: Bearer <token>` (or `X-CloudVault-Token`/`X-API-Key`). `GET /api/session` verifies it. Expired tokens return 401 with `{"code":"token_expired"}` and do not burn rate-limit attempts.
- **Directory Listings**: `GET /api/fs/list` supports opt-in child counts (`?item_count=1`), alphabetical cursor pagination (`?limit=N&cursor=name` returning `X-Next-Cursor`), and strong ETag caching (`If-None-Match` -> 304 Not Modified). Directory entries carry `dir_etag` (`"dir-%x-%d"`) to detect subtree modifications without recursive scanning.
- **OS Metadata Junk**: Enabled by default (`ignore_os_junk: true`; the dashboard's `[13] Junk File Filter` switches it, and the server restarts), desktop junk (`Thumbs.db`, `.DS_Store`, `._*`, etc.) is hidden from listings, searches, and WebDAV, and discarded during upload (`"skipped": [...]`).
- **Capacity & Free Space**: Clients read `/api/fs/stats` and report free space using `upload_available_bytes` (`disk_free_bytes` minus the 10 GB system reserve) and limit single uploads using `max_upload_bytes`. Over-quota uploads return 413 (`max_upload_mb` policy) or 507 `insufficient_storage` (space exhausted).
- **Write Semantics & Concurrency**:
  - `POST /api/fs/upload` supports `conflict=overwrite|rename|skip` and repeated `mtimes` (Unix ms).
  - Resumable chunked uploads (`Upload-ID`, `Upload-Offset`) persist across server restarts via sidecars, expire after 24h idle time, and enforce atomic single-writer locks (409 `upload_in_progress`). Resumes enforce double `If-Match` validation.
  - `POST /api/fs/cut` defaults to overwrite protection (409 `destination_exists` unless `"overwrite": true`).
  - `If-Match` concurrency validation is supported across `upload`, `cut`, `rename`, `copy`, `touch`, `trash`, and `content`.
  - Missing items return 404 `not_found`; permission errors return 403 `permission_denied`.
- **WebDAV (`/dav/`)**: Mountable storage endpoint authenticated via master password (HTTP Basic with any username, or JSON API `Bearer` headers). Answers RFC 4331 quota properties (`quota-used-bytes`, `quota-available-bytes`), honors `X-OC-Mtime`, and routes `DELETE` into the 30-day trash.
- **Default Storage Path**: Server storage defaults to `~/VaultStorage`.

## Answers to the VaultDrive session (2026-10-19)

- `/api/ping` now announces every documented flag the server implements (dashed names as in `docs/client-api.md`), keeps the old underscored ones, and adds `auth_required`. A test pins the list and the docs table. `os-junk-filter` is announced only while `ignore_os_junk` is on (it is **on by default now**); then listings/search/WebDAV hide junk **and uploads discard it** (read, dropped, named in `skipped`; the upload answer always has a `skipped` list, which also names `conflict=skip` files). Missing-file `404`s on raw/thumbnail/video are JSON `not_found` now.
- Q1: with `Upload-ID` + `Upload-Length` (+ checksum), a start request (multipart) that delivers fewer bytes than declared answers `202 {"success":true,"complete":false,"upload_id","offset":N,"expected_size":M}` plus header `Upload-Offset: N`. If the connection drops instead, there is no answer; ask the status.
- Q2: `DELETE /api/fs/upload?upload_id=` and `POST /api/fs/upload/abort` are both supported; the status carries `offset` **and** `received_bytes` (and `expected_size`), `HEAD /api/fs/upload` the `Upload-Offset` header. Both stay.
- Q3: yes. Repeating the same `Upload-Length`/checksum on later requests is accepted (`409 declared_mismatch` only when the value differs). The checksum may also first arrive on the final request.
- `upload-session-idle-expiry` and `resume-if-match` are real: idle sessions are dropped after 24 h, and a resume checks `If-Match` before taking data and again before publishing.

## Recent Updates

- **Versioning**: the server version is `YYYY.M.D.N` (UTC date + the commit's number that day), derived from git and reported as `version` (plus `commit`) by `/api/ping`. It never signals compatibility: use the `features` list. Work happens only on `main` (no branches or merges).
- **File Integrity**: uploads can declare `Upload-Length` + `X-Checksum-Sha256` and are verified before they are published; downloads carry `X-Checksum-Sha256`/`Repr-Digest`; `GET /api/fs/checksum` hashes a stored file; all writes are fsynced. Resumable uploads work again (session creation had been lost). Resume accepts a raw or a multipart (`resume-multipart`) continuation chunk. The client side of this is in [`HANDOFF_CLIENT.md`](HANDOFF_CLIENT.md).
- **Project Layout**: Backend refactored to standard Go layout (`cmd/cloudvault/` and `internal/api`, `auth`, `config`, `diag`, `storage`, `system`, `tailscale`, `tray`, `tui`, `webdav`); web frontend in `web/`.
- **Terminal Dashboard**: Rebuilt exclusively on Bubble Tea v2 TUI; legacy ANSI engine removed.
- **Phase 3 Enhancements**: Directory listing caching (`dir-etag`), cursor pagination (`list-paging`), and server-side OS junk filtering (`os-junk-filter`) active.
