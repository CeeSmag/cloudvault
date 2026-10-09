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
- WebDAV at `/dav/` is the other way in (e.g. OS network drives): HTTP Basic,
  username ignored, password must be an app password from the dashboard
  ("Drive App Passwords"); the master password does not work there. Being
  removed: the client never used it.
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
  upload gets when space (not the limit) is the problem, on `/dav/` too.
- 2026-10-10: the drive reports real free space (`statfs` from `/api/fs/stats`);
  `client.Upload` streams, sends `conflict=overwrite` and `mtimes`, and maps
  413/507. `pkg/fuse` is still read-only: no Create/Write/Mkdir/Rename/Unlink.
- 2026-10-09: VaultDrive's default mount point is `~/VaultDrive` (not
  `~/VaultStorage`): distinct from the server's storage folder on purpose.
- 2026-10-09: default server storage folder renamed to `~/VaultStorage`.

## Open questions

- Resumable upload (id + offset) is the one write-path ask still open: a
  reconnect restarts from zero. The size half is done -- `max_upload_mb: 0` is
  really unlimited (bounded by free space minus the 10 GB reserve), so a 40 GB
  video can be pasted once the server sets it; the default is still 5000 MB,
  and clients should read `max_upload_bytes` from `/api/fs/stats` rather than
  assume. Everything else from that list (atomic uploads, 507, `If-Match`,
  ETags in write answers, permanent delete, standalone mtime) is done.
- `If-Match` is not wired into `/api/fs/rename`, `/api/fs/copy` or
  `/api/fs/content` yet; the drive does not use them. Say so if that changes.
