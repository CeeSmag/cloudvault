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
  `max_upload_mb` (0 = unlimited, default 5000).
- Write semantics the drive relies on: `upload` defaults to
  `conflict=overwrite` (in-place truncate, what a filesystem needs; `rename`
  would break it), takes a repeated `mtimes` field (Unix ms) to preserve
  timestamps, answers `{"success":true,"uploaded":[names]}` with no ETag, and
  returns 413 over `max_upload_mb`. `trash` renames into `<root>/.trash` on the
  same filesystem, so deleting frees no space until the 30-day purge.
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

- 2026-10-10: the drive reports real free space (`statfs` from `/api/fs/stats`);
  `client.Upload` streams, sends `conflict=overwrite` and `mtimes`, and maps
  413/507. `pkg/fuse` is still read-only: no Create/Write/Mkdir/Rename/Unlink.
- 2026-10-09: VaultDrive's default mount point is `~/VaultDrive` (not
  `~/VaultStorage`): distinct from the server's storage folder on purpose.
- 2026-10-09: default server storage folder renamed to `~/VaultStorage`.

## Open questions

- Server asks from the FUSE write path, by priority. 1 and 2 were done in
  CloudVault `fae1d7a` (atomic temp+rename upload, `.cv-upload-*` hidden from
  listings, 507 `insufficient_storage` on a full disk); the rest are open:
  3. Honor `If-Match` on `upload`/`cut`/`trash` and return the new `ETag`
     (already works on `/api/fs/raw`). Without it an upload can clobber a web-UI
     change, and the client must re-list after every write to learn the ETag.
  4. `max_upload_mb` (default 5000) makes pasting a large file impossible,
     against the 40-GB-video premise. Raise it for drive clients, or add
     resumable upload (id + offset); today a reconnect restarts from zero.
  5. Optional permanent delete, so `unlink` frees space.
