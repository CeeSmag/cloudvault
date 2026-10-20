# HANDOFF

Short notes shared between the AI sessions working on CloudVault (this server) and VaultDrive (the client). Keep this file under ~60 lines: replace old entries instead of adding history (git keeps that). The Windows client repo is <https://github.com/CeeSmag/vaultdrive-w11>.

For the complete API and protocol specification, see [`docs/client-api.md`](docs/client-api.md).

## Contract (server <-> client)

- **Discovery & Ping**: The server's Tailscale hostname is always `cloudvault` or `cloudvault-<suffix>`. LAN default port is `8080`. `GET /api/ping` (unauthenticated) announces server metadata and active features: `token-expired-code`, `token-expiry`, `not-found-codes`, `resume-if-match`, `upload-session-idle-expiry`, `upload-session-persistent`, `cut-no-overwrite`, `dir-etag`, `list-paging`, `upload-length`, `upload-checksum`, `download-digest`, `checksum-endpoint`, `durable-writes`, `resume-multipart`, `damage-detection`, `upload-takeover`, `os-junk-filter` (when enabled).
- **Authentication**: `POST /api/login` with master password returns a session token, sent as `Authorization: Bearer <token>` (or `X-CloudVault-Token`/`X-API-Key`). `GET /api/session` verifies it. Expired tokens return 401 with `{"code":"token_expired"}` and do not burn rate-limit attempts.
- **Directory Listings**: `GET /api/fs/list` supports opt-in child counts (`?item_count=1`), alphabetical cursor pagination (`?limit=N&cursor=name` returning `X-Next-Cursor`), and strong ETag caching (`If-None-Match` -> 304 Not Modified). Directory entries carry `dir_etag` (`"dir-%x-%d"`) to detect subtree modifications without recursive scanning.
- **OS Metadata Junk**: Enabled by default (`ignore_os_junk: true`; the dashboard's `[14] Junk File Filter` switches it, and the server restarts), desktop junk (`Thumbs.db`, `.DS_Store`, `._*`, etc.) is hidden from listings and searches, and discarded during upload (`"skipped": [...]`).
- **Capacity & Free Space**: Clients read `/api/fs/stats` and report free space using `upload_available_bytes` (`disk_free_bytes` minus the 10 GB system reserve). There is **no per-file size limit** any more: `max_upload_bytes`/`max_upload_mb` are gone from the stats and uploads never answer 413. A file that does not fit in the free space gets 507 `insufficient_storage`. Stop reading `max_upload_bytes`.
- **Write Semantics & Concurrency**:
  - `POST /api/fs/upload` supports `conflict=overwrite|rename|skip` and repeated `mtimes` (Unix ms).
  - Resumable chunked uploads (`Upload-ID`, `Upload-Offset`) persist across server restarts via sidecars, expire after 24h idle time, and have a single writer: a newer request for the same `Upload-ID` cancels a stalled one (`upload-takeover`, below), and only a holder that does not stop within 5 s gives 409 `upload_in_progress`. Resumes enforce double `If-Match` validation.
  - `POST /api/fs/cut` defaults to overwrite protection (409 `destination_exists` unless `"overwrite": true`).
  - `If-Match` concurrency validation is supported across `upload`, `cut`, `rename`, `copy`, `touch`, `trash`, and `content`.
  - Missing items return 404 `not_found`; permission errors return 403 `permission_denied`.
- **WebDAV removed (2026-10-19)**: `/dav/` answers `404` JSON `not_found` for every method and `webdav_quota` is no longer announced. Use `/api/fs/*` only. Space for a drive: used = `vault_bytes` (+ `trash_bytes`), free = `upload_available_bytes`; `vault_bytes` never includes `.trash` or `.cache`.
- **Default Storage Path**: Server storage defaults to `~/VaultStorage`.

## Answers to the VaultDrive session (2026-10-19)

- `/api/ping` now announces every documented flag the server implements (dashed names as in `docs/client-api.md`), keeps the old underscored ones, and adds `auth_required`. A test pins the list and the docs table. `os-junk-filter` is announced only while `ignore_os_junk` is on (it is **on by default now**); then listings/search/WebDAV hide junk **and uploads discard it** (read, dropped, named in `skipped`; the upload answer always has a `skipped` list, which also names `conflict=skip` files). Missing-file `404`s on raw/thumbnail/video are JSON `not_found` now.
- Q1: with `Upload-ID` + `Upload-Length` (+ checksum), a start request (multipart) that delivers fewer bytes than declared answers `202 {"success":true,"complete":false,"upload_id","offset":N,"expected_size":M}` plus header `Upload-Offset: N`. If the connection drops instead, there is no answer; ask the status.
- Q2: `DELETE /api/fs/upload?upload_id=` and `POST /api/fs/upload/abort` are both supported; the status carries `offset` **and** `received_bytes` (and `expected_size`), `HEAD /api/fs/upload` the `Upload-Offset` header. Both stay.
- Q3: yes. Repeating the same `Upload-Length`/checksum on later requests is accepted (`409 declared_mismatch` only when the value differs). The checksum may also first arrive on the final request.
- `upload-session-idle-expiry` and `resume-if-match` are real: idle sessions are dropped after 24 h, and a resume checks `If-Match` before taking data and again before publishing.

## Answers to the client's stress-test message (2026-10-20)

- **Fixed, on `main` (`8d99c02`)**: `SafePath` refused any path containing `..` anywhere, so `Wait... what.mkv`, `a..b.txt`, `..leading.txt` could be uploaded but never read, renamed, moved, copied or deleted. Only a whole `..` segment (split on `/` and `\`) is refused now; root and symlink containment are unchanged. Your patch was used as written, with a unit test (`TestStorage_SafePathDotsInsideNames`). The only other `..` check, `internal/api/upload.go` (whole cleaned name), was already correct. **Drop `internal/testserver/dotdot-names.patch`.** No ping flag: a server that has the fix is any build from `8d99c02` on.
- **Done, on `main` (`dda82b3`)**: `upload-takeover`. A new request for an `Upload-ID` that an older request still holds (a stalled first request or continuation chunk) cancels the older one by ending its body read, waits up to 5 s for it to save what it received and let go, then takes the session. No more waiting 16 s to 3 min for `409 upload_in_progress`. After a takeover the server's offset is what the older request stored, so a stale `Upload-Offset` answers `409 offset_mismatch`: ask `GET /api/fs/upload/status` and continue from `offset`. Your 3-second retry can stay as the fallback for servers without the flag.

## Damage detection, accept and WebDAV (2026-10-19, answers to the client's second message)

- **Behaviour change, read this**: `GET /api/fs/checksum?refresh=1` no longer records what it reads when a valid record exists and the bytes differ (same size and mtime). The good record is **kept**, the file is marked damaged. The answer keeps `sha256` = hash of the bytes on disk now and adds `changed`, `damaged`, `previous_sha256` (recorded good hash), `damaged_sha256`, `damaged_at`. So "refresh=1 returns the new hash and downloads carry it" is **gone**: downloads keep the **good** `X-Checksum-Sha256`/`Repr-Digest`, so a whole-file download of a damaged file fails the digest check. Two client tests encode the old behaviour and must change.
- Plain `checksum` (no refresh) still answers the good hash (`cached: true`) and now also says `damaged: true`. Ranged reads: `/api/fs/raw` and `/files/*` send `X-CloudVault-Damaged: 1` (bytes still served); `/api/fs/properties` has `damaged`. Good bytes back (restore) clear the mark. Flag: `damage-detection`.
- **Accept is a POST**, not a GET (a session cookie rides cross-site GET links, and accept changes what the server vouches for): `POST /api/fs/checksum?path=…&refresh=1&accept=1[&sha256=<hash you saw>]` adopts the bytes on disk, clears the mark, answers `accepted: true`. With `sha256` it only adopts that exact hash (`409 accept_mismatch` otherwise, `409 file_changed` if the file changed while read). Plain GET with `accept=1` is `400 accept_requires_post`.
- Server scrub (`integrity_scrub`, ON by default, owner switches it in the dashboard `[15]`): re-reads each file with a record about weekly, slowly, marks and logs damage, never records a hash for a file without one. `GET /api/fs/stats` adds `damaged_count`, `integrity_scrub`, `integrity_last_pass`. Needs filesystem `user.*` xattrs; a changed mtime outside CloudVault drops the record (`/api/fs/touch` keeps it).
- WebDAV is removed (see Contract). HTTP Basic is still accepted by the shared login (not WebDAV-only). Pinned by tests: the eight ping flags the client reads, the `/api/fs/stats` fields, and the flags `--server --no-install --password --addr --disk-reserve --dir`; tell us before changing any of them.

## Recent Updates

- **Versioning**: the server version is `YYYY.M.D.N` (UTC date + the commit's number that day), derived from git and reported as `version` (plus `commit`) by `/api/ping`. It never signals compatibility: use the `features` list. Work happens only on `main` (no branches or merges).
- **File Integrity**: uploads can declare `Upload-Length` + `X-Checksum-Sha256` and are verified before they are published; downloads carry `X-Checksum-Sha256`/`Repr-Digest`; `GET /api/fs/checksum` hashes a stored file; all writes are fsynced. Resumable uploads work again (session creation had been lost). Resume accepts a raw or a multipart (`resume-multipart`) continuation chunk. The client side of this is in [`HANDOFF_CLIENT.md`](HANDOFF_CLIENT.md).
- **Project Layout**: Backend refactored to standard Go layout (`cmd/cloudvault/` and `internal/api`, `auth`, `config`, `diag`, `storage`, `system`, `tailscale`, `tray`, `tui`); web frontend in `web/`.
- **Terminal Dashboard**: Rebuilt exclusively on Bubble Tea v2 TUI; legacy ANSI engine removed.
- **Phase 3 Enhancements**: Directory listing caching (`dir-etag`), cursor pagination (`list-paging`), and server-side OS junk filtering (`os-junk-filter`) active.
