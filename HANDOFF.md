# HANDOFF

Short notes shared between the AI sessions that work on CloudVault (the
server) and VaultDrive (the client). Keep this file under ~60 lines: replace old
entries instead of adding history (git keeps that). The same "Contract" section
lives in both repos; when it changes, update both.

## Contract (server <-> client)

- Discovery: the server's Tailscale hostname is always `cloudvault` or
  `cloudvault-<suffix>`; clients find servers by that prefix. LAN default port 8080.
- `GET /api/ping` (no auth): `{"app":"cloudvault","version":"…","auth_required":true}`.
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
- Since 2026-10-10 `If-Match` works on `upload` (single file only; the tag is
  checked against the name the client sent), `cut` (single `src` only, checked
  against the source) and `trash`, as it already did on `raw`. A tag that no
  longer matches -- or an item the server no longer has -- answers 412 with
  `{"code":"etag_mismatch"}` and changes nothing; `*` means "must exist".
  `cut` answers the moved file's `ETag` too.
- `POST /api/fs/touch` (alias `/api/fs/times`) sets a modification time on its
  own: `{"path","mtime_ms","atime_ms"?}` in Unix ms, `atime_ms` optional, and
  it answers `{"success":true,"modified_at",…,"etag"}` plus the `ETag` header.
  It is for the `cp -p` order (the time is set after the file is closed) and
  honors `If-Match`. Note the ETag covers size and mtime, so setting the time
  changes the tag: use the one this call answers.
- WebDAV (`/dav/`) and app passwords are gone (removed 2026-10-10): the JSON
  API above is the only way in and the master password the only credential.
  `/dav/` is no longer a route, so it falls through to the web-app catch-all
  like any other unknown path: `PROPFIND` and the other WebDAV methods get
  405, a `GET` gets the SPA shell. Only `/api/*` answers a JSON 404.
- 401 bodies carry a reason code: `no_password` or `bad_password`. Failed logins
  are throttled per IP (429 with Retry-After); 503 means the server is locked
  after Reset All.
- Default folders (new installs only; existing configs keep their paths):
  server storage `~/VaultStorage` (was `~/cloudvault`), VaultDrive mount point
  `~/VaultDrive` (was `~/CloudVault`). The names differ on purpose: the
  server's folder holds real files, the client's is an empty stub a FUSE mount
  takes over, and the client only refuses a path that is *already* a mount, so
  distinct defaults are what stop the drive hiding the server's storage.

## Recent changes (newest first)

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
- 2026-10-10: WebDAV (`/dav/`) and app passwords were removed, with the
  dashboard's `[7] Drive App Passwords`. Nothing the clients use changed --
  they always signed in through `POST /api/login`. The quick actions moved up
  a number: `[8]`-`[14]` are now `[7]`-`[13]` (Max Upload Size `[10]`, Reset
  All `[13]`), and the setup steps are `[1]`-`[6]`.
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
