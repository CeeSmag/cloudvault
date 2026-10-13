# HANDOFF

Short notes shared between the AI sessions that work on CloudVault (this
server) and VaultDrive (the client). Keep this file under ~60 lines: replace old
entries instead of adding history (git keeps that). The same "Contract" section
lives in both repos; when it changes, update both. The Windows client repo is
<https://github.com/CeeSmag/vaultdrive-w11>.

## Contract (server <-> client)

- Discovery: the server's Tailscale hostname is always `cloudvault` or
  `cloudvault-<suffix>`; clients find servers by that prefix. LAN default port 8080.
- `GET /api/ping` (no auth): `{"app":"cloudvault","version":"…","commit":"…","auth_required":true,"features":[…]}`.
  Features currently announced: `token-expired-code`, `token-expiry`, `not-found-codes`, `resume-if-match`, `upload-session-idle-expiry`, `upload-session-persistent`, `cut-no-overwrite`, `dir-etag`, `list-paging`, `os-junk-filter` (when enabled).
- Directory listings (`GET /api/fs/list`): `item_count` is opt-in via `?item_count=1` to avoid child traversals. Alphabetical cursor paging via `?limit=N&cursor=name` sends `X-Next-Cursor` header for subsequent pages (`list-paging`). Listing responses include a strong `ETag` and answer matching `If-None-Match` with 304 `Not Modified`. Directory entries include `dir_etag` (`dir-etag`), allowing clients to skip unchanged directory trees without recursion.
- Server-side OS junk filtering (`os-junk-filter`): when enabled (`ignore_os_junk: true` or `-ignore-os-junk`), metadata junk (`Thumbs.db`, `ehthumbs.db`, `.DS_Store`, `._*`, `$RECYCLE.BIN`, `.~lock.*`) is hidden from listings, search, and WebDAV, and discarded on upload with skipped filenames reported in `"skipped": [...]`.
- VaultDrive (Linux) uses the JSON API: `POST /api/login` with the master
  password returns a session token, sent as `Authorization: Bearer <token>`;
  `GET /api/session` checks it. Files: `/api/fs/list`, `/api/fs/raw` (HTTP
  Range), `/api/fs/upload`, `/api/fs/new`, `/api/fs/cut`, `/api/fs/trash`,
  `/api/fs/properties`, `/api/fs/stats`. `/api/system/health` answers only
  local requests; `/api/fs/stats` works remotely and is how the drive reports
  free space: `disk_total_bytes`, `disk_free_bytes`, `disk_used_bytes` (real
  statfs of the storage root, so trashed files still count) and
  `max_upload_mb` (0 = unlimited, default 5000). Since 2026-10-10 it also
  sends `disk_reserve_bytes` (space uploads never use, default 10 GB),
  `upload_available_bytes` (`disk_free_bytes` minus the reserve) and
  `max_upload_bytes` (the largest single upload accepted right now:
  `max_upload_mb` capped by `upload_available_bytes`, and simply
  `upload_available_bytes` when the limit is unlimited). `disk_free_bytes`
  keeps its old meaning, so clients should size uploads with
  `max_upload_bytes` and report free space with `upload_available_bytes`.
  All three are 0 when the free space could not be read. `max_upload_mb` is
  read at startup, and saving it in the dashboard (`[11] Max Upload Size`)
  restarts `cloudvault.service`, so clients see a short outage there and
  should re-read `/api/fs/stats` after a failed request instead of caching
  `max_upload_bytes` for long. `/api/fs/stats` also sends `trash_count` and
  `trash_bytes` (what emptying the trash would free, from the trash
  manifests); `vault_bytes`/`file_count` exclude `.trash`, `.cache` and
  `.cv-upload-*` temp files.
- Write semantics the drive relies on: `upload` defaults to
  `conflict=overwrite` (in-place truncate, what a filesystem needs; `rename`
  would break it), takes a repeated `mtimes` field (Unix ms) to preserve
  timestamps, answers `{"success":true,"uploaded":[names],"etags":{name:tag}}`
  plus an `ETag` header and `"etag"` for a single file, and returns 413 over
  `max_upload_mb` and 507 `insufficient_storage` when the free space (minus
  the reserve) is what it does not fit in -- that split is stable: 413 means
  policy, 507 means space. File parts must be named `files` (anything else is
  400, not a 200 with `"uploaded": null`). `trash` renames into
  `<root>/.trash` on the same filesystem, so deleting frees no space until the
  30-day purge, unless the request carries `"permanent": true`, which deletes
  outright. Uploads stream to disk and are spooled in `<root>/.cache/uploads`,
  which is hidden from listings like `.trash`.
- Resumable uploads (`Upload-ID`): IDs must match `^[A-Za-z0-9_-]{1,64}$` (400
  `invalid_upload_id` otherwise). Active upload sessions persist in sidecars
  `<id>.meta.json` across server restarts and expire on 24 hours of inactivity
  (`upload-session-idle-expiry`), while orphan spool sweeps (30m) leave claimed
  spools alone. Concurrent writers to the same session return 409 `upload_in_progress`.
  Resumes validate `If-Match` twice: at start of resume (fail-fast) and before final
  move into place (`resume-if-match`). Mismatches return 412 `etag_mismatch` and drop
  the spool. Initial `mtimes` are preserved for raw-body resumes.
- `POST /api/fs/cut` (`cut-no-overwrite`): moves onto an existing destination return
  409 `destination_exists` unless `"overwrite": true` is set. Batch moves (`paths`)
  guard against accidental overwrite and return per-path results:
  `{"success": bool, "moved": [...], "failed": [{"path": "...", "error": "...", "code": "..."}]}`.
- `If-Match` works on `upload`, `cut`, `trash`, `raw`, `rename`, `copy`, and `content`.
  A tag that no longer matches answers 412 with `{"code":"etag_mismatch"}` and changes
  nothing; `*` means "must exist". Successful writes return the updated `ETag`.
- `POST /api/fs/touch` (alias `/api/fs/times`) sets a modification time on its
  own: `{"path","mtime_ms","atime_ms"?}` in Unix ms, `atime_ms` optional, and
  it answers `{"success":true,"modified_at",…,"etag"}` plus the `ETag` header.
  It is for the `cp -p` order (the time is set after the file is closed) and
  honors `If-Match`. Note the ETag covers size and mtime, so setting the time
  changes the tag: use the one this call answers.
- WebDAV is back at `/dav/` (restored 2026-10-12) for the Windows VaultDrive
  (rclone + WinFsp) and for any other WebDAV client. App passwords are **not**
  back and will not be: `/dav/` takes the master password, either as HTTP
  Basic with any user name -- what Windows "Map network drive", macOS Finder
  and rclone's user/pass send -- or in the JSON API's own headers
  (`Authorization: Bearer`, `X-CloudVault-Token`, `X-API-Key`). An
  unauthenticated request gets 401 with
  `WWW-Authenticate: Basic realm="CloudVault"`, which is what makes those
  dialogs ask. Failed `/dav/` sign-ins count against the same per-IP limit as
  `/api/login` (10 a minute, then 429 with `Retry-After`), with no exemption
  for requests from the server's own machine. Otherwise `/dav/` behaves as it
  did before: same path sandbox, `.trash` and `.cache` hidden, `DELETE` moves
  to the CloudVault trash, `PUT` honours `max_upload_mb` and the free-space
  reserve (413 for the limit, 507 for space) and `X-OC-Mtime` to keep
  modification times. `If-Match` and resumable upload are JSON-API only.
- Since 2026-10-13 `/dav/` answers the RFC 4331 space properties, so a mounted
  drive shows a real size instead of rclone's "unknown" fallback of 1 PB. A
  `PROPFIND` whose `<D:prop>` asks *only* for `quota-available-bytes` and/or
  `quota-used-bytes` (what rclone's `About()` sends) is answered with
  `quota-used-bytes` = `vault_bytes` and `quota-available-bytes` =
  `upload_available_bytes`, the same numbers `/api/fs/stats` reports, so a
  drive's capacity reads as used + still-uploadable. Any other `PROPFIND`,
  including one that mixes these with other properties, is served by the
  WebDAV library as before and reports them missing. The vault measurement is
  cached for a minute, so the figure can be that stale.
- 401 bodies carry a reason code: `no_password`, `bad_password`, or `token_expired`.
  An expired HMAC session token answers 401 `token_expired` and is not counted against
  the failed sign-in rate limiter (10 per minute per IP, then 429 with Retry-After). Bursts
  of identical invalid session tokens are counted at most once per minute to prevent lockouts
  if the server session key changes. `POST /api/login` and `GET /api/session` return
  `expires_at` (Unix ms).
- Missing items return 404 with code `not_found`, and permission errors return 403
  with code `permission_denied` across `/api/fs/list`, `/api/fs/trash`, `/api/fs/raw`,
  and `/api/fs/cut`, replacing ambiguous 500s and plain-text 404s.
- Default folders (new installs only; existing configs keep their paths):
  server storage `~/VaultStorage` (was `~/cloudvault`), VaultDrive mount point
  `~/VaultDrive` (was `~/CloudVault`). The names differ on purpose: the
  server's folder holds real files, the client's is an empty stub a FUSE mount
  takes over, and the client only refuses a path that is *already* a mount, so
  distinct defaults are what stop the drive hiding the server's storage.

## Recent changes (newest first)

- 2026-10-13: Phase 3 server performance, directory caching & hygiene improvements:
  - Opt-in `item_count` (`?item_count=1`) avoids expensive recursive child reads on directory listings.
  - Paged directory listings (`list-paging`): `?limit=N` and `?cursor=str` with alphabetical sorting and `X-Next-Cursor` response header. Response body remains `[]FileInfo` for full backwards compatibility.
  - Strong directory listing caching (`dir-etag`): listing `ETag` header with `If-None-Match` -> 304 `Not Modified` response; directory entries carry `dir_etag` (`"dir-%x-%d"`) reflecting child changes.
  - Server-side OS junk filtering (`os-junk-filter`): when enabled (`ignore_os_junk: true` or `-ignore-os-junk`), hides `Thumbs.db`, `ehthumbs.db`, `.DS_Store`, `._*`, `$RECYCLE.BIN`, `.~lock.*` from listings, searches, and WebDAV; discards them on upload and returns `"skipped": [...]`.
- 2026-10-13: Phase 2 server contract & write integrity improvements:
  - Resumable upload resilience: `Upload-ID` sanitized to `[A-Za-z0-9_-]{1,64}` (400 `invalid_upload_id`), destination path required at session start (`destination_required`), single-writer concurrency lock (409 `upload_in_progress`).
  - Upload session persistence & idle expiry: sessions persist in sidecars `<id>.meta.json` across server restarts; 24h idle TTL (`upload-session-idle-expiry`, `upload-session-persistent`). Initial `mtimes` preserved on resume.
  - Double `If-Match` validation on resume (`resume-if-match`): pre-checked at resume start (fail-fast) and checked before final commit; drops spool on 412 `etag_mismatch`.
  - Overwrite protection on `/api/fs/cut` (`cut-no-overwrite`): single move returns 409 `destination_exists` unless `"overwrite": true`; batch moves report per-path results `{"success", "moved", "failed"}`.
  - `If-Match` wired to `/api/fs/rename`, `/api/fs/copy`, and `/api/fs/content`.
- 2026-10-13: Phase 1 server contract improvements:
  - `/api/ping` reports commit SHA and feature flags (`features`: `["token-expired-code", "token-expiry", "not-found-codes"]`), with `Version` bumped to `1.2.1`.
  - Expired session tokens return 401 with code `token_expired` without counting toward the 10-attempt failed login limiter; bursts of identical invalid tokens deduplicated per minute.
  - `POST /api/login` and `GET /api/session` return `expires_at` (Unix ms).
  - Missing paths return 404 `not_found` and permission errors return 403 `permission_denied` in `list`, `trash`, `raw`, and `cut`. Tests: `go test -race ./...`.
- 2026-10-13: `/dav/` answers the RFC 4331 space properties (see the contract
  above). Before this a mounted drive showed 1 PB, because rclone falls back to
  that when a server will not say how full it is. No client change needed.
- 2026-10-12: `/dav/` restored, authenticated with the master password (see the
  contract above); app passwords stay gone. The Windows VaultDrive needs no
  credential of its own any more: it sends the master password as HTTP Basic.
  Clients should find servers with `GET /api/ping` rather than by probing
  `/dav/`, because a wrong password counts against the sign-in limit and
  `/api/ping` needs none. Tests: `go test -run TestWebDAV ./...`.
- 2026-10-12: Web-app only, no contract change. The web UI was gone over for
  phone and PC browsers: double-click/double-tap no longer opens an item twice,
  a tap right after closing a dialog no longer opens a file, the folder menu's
  "Open Folder" works, the picture viewer pinches and pans, and the upload
  window no longer covers the selection bar. Tests: `cd frontend && npm test`
  and `npm run test:e2e` (Playwright at PC, Android and iPhone viewports
  against the built binary).
- 2026-10-11: The server's terminal dashboard was rewritten on Bubble Tea v2 (cursor
  navigation, same look; `--legacy-tui` keeps the old one). Nothing in the
  server <-> client contract changed: same routes, same auth, same `/api/system/*`
  local-only rule. No VaultDrive change needed.

- 2026-10-11: Resumable upload and abort support added: `Upload-ID` and `Upload-Offset` in
  `POST /api/fs/upload`, `DELETE /api/fs/upload?upload_id=…` (or `POST /api/fs/upload/abort`)
  to immediately abort and purge spool files, status probe at `GET /api/fs/upload/status?upload_id=…`
  and `HEAD /api/fs/upload`, partial spool preservation on network drop with
  10-minute grace period, 30-minute stale spool reaper in `<root>/.cache/uploads`,
  and 15s TCP keep-alive on listeners.
- 2026-10-10: the four write-path gaps above: `If-Match` on
  `upload`/`cut`/`trash` with ETags in the answers, 400 for a misnamed file
  part, `trash_bytes` in stats and `"permanent": true` on `trash`, and the new
  `/api/fs/touch`. Also: leftover `.cv-upload-*` temps no longer count in
  `vault_bytes`/`file_count` -- the likely reason a trash test left
  `vault_bytes` one file too high.
- 2026-10-10: `max_upload_mb: 0` means unlimited for real; uploads are bounded
  by the free space minus `disk_reserve_mb` (default 10 GB). `/api/fs/stats`
  gained `disk_reserve_bytes`, `upload_available_bytes` and
  `max_upload_bytes`; 507 `insufficient_storage` is now also what a too-big
  upload gets when space (not the limit) is the problem.
- 2026-10-10: the drive reports real free space (`statfs` from `/api/fs/stats`);
  `client.Upload` streams, sends `conflict=overwrite` and `mtimes`, and maps
  413/507. `pkg/fuse` is still read-only: no Create/Write/Mkdir/Rename/Unlink.

## Open questions

- `If-Match` is not wired into `/api/fs/rename`, `/api/fs/copy` or
  `/api/fs/content` yet; the drive does not use them. Say so if that changes.
