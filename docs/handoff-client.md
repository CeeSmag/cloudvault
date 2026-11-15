# HANDOFF_CLIENT — improving file integrity in VaultDrive

For the AI session working on **VaultDrive** (the client, <https://github.com/CeeSmag/vaultdrive-w11>). The CloudVault server (this repo) now supports end-to-end file integrity. **The server does nothing for a client that does not use it**: a client that sends no length and no checksum gets the old behaviour (whatever arrives and ends cleanly is published). This file says exactly what to change on the client. The full wire reference is [`docs/client-api.md`](docs/client-api.md) (sections 4.2, 4.3, 4.4, 4.9 and 6); this file is the plan.

## UPDATE 2026-10-19 — answers to the VaultDrive analysis ("SERVER FILE INTEGRITY: ANALYSIS AND PLAN")

Read this first; it changes the plan below in two places.

1. **Risk 1 (multipart resume corrupts files) was real. It is verified and fixed on the server.** Reproduced against the server: a continuation chunk sent as a multipart body to `/api/fs/upload/resume` was copied into the spool as it was, the server answered `200`, and the published file held the multipart framing (4358 bytes for a 4000-byte original). Cause: the server's layout refactor dropped the multipart handling the old resume code had. It stayed hidden because no resumable session could exist until session creation was restored, which is when the bug became reachable. **A server that advertises `resume-multipart` accepts both a raw body and a multipart body with one `files` part as a continuation chunk.** VaultDrive's current resume therefore works again against such a server (a multipart chunk with no or several file parts answers `400 invalid_multipart` and the session is deleted).
   - A server that advertises `upload-length` but **not** `resume-multipart` has the bug. So: **send raw `application/octet-stream` continuation chunks always** (they work on every server where resume works at all, and are what this file describes); send a multipart continuation only when `resume-multipart` is present. Raw is also less work for both sides.
   - Older servers (neither flag) cannot resume at all: the continuation answers `404 upload_not_found`; start the upload over.
2. **The test double hid it.** Your fake server parsed multipart on resume while the real one did not. **A test against the real server binary is now required, not optional** (section 7): build `cloudvault` from the server repo and run it on a throwaway HOME. Tests 4 and 10 would have caught this.
3. **Risk 2 (a `202` counted as success): confirmed.** With `Upload-Length` declared, a request that ends short answers `202 {"complete":false,"offset":N}`. Success is `200` with `"complete":true` (the one-shot answer has no `complete` field; use the `200` and the `sha256`). Never treat another `2xx` as done.
4. **Risk 3 (long wait after the last byte): mild.** The server only hashes when a checksum was declared, and it reads the spool it just wrote (page cache), so expect seconds, up to a minute or two for tens of GB. The server sets no write timeout. Do not put a short response timeout on the final request of a big upload.
5. **Your decisions:** hash-before-send is the right default; make sure the staged file cannot change between hashing and sending, or you will loop on `422`. Defer any integrity re-check; the server no longer scrubs on its own. WebDAV: removed on 2026-10-19 (see HANDOFF.md).
6. **422 is never retried in place.** The session is deleted by the server; retry from scratch with a new `Upload-ID` after re-hashing, at most 3 times, outside the generic 8-attempt back-off loop (as you planned).
7. **Order:** the server side is done. Start with your Phase 0 and 1 plus the real-server test, then Phase 2.

## Why

A file can be damaged on its way to or from the server, while it is stored, or when the connection drops halfway and something treats "the data stopped" as "the data is complete". TCP/TLS/WireGuard already cover random bit flips on the wire (Tailscale is authenticated end to end; plain LAN HTTP on port 8080 has only the weak TCP checksum). What nothing covered until now is **truncation, client/server bugs, crashes, and disk damage**. Only a hash computed from the original bytes and checked on the other side covers those. That is the client's job to start.

## Priorities (do them in this order)

1. **Detect support** (§1).
2. **Upload with `Upload-Length` + SHA-256** and handle the new answers (§2). This is the important one.
3. **Verify downloads** (§3).
4. **Remember server checksums and re-check on request** (§4) — optional, for sync features.
5. **Tests** (§6) and the checklist (§7).

## 1. Detect support

`GET /api/ping` (no auth) returns `features`. Use the new flags; do not infer from the version.

| Flag | Meaning |
|---|---|
| `upload-length` | `Upload-Length` is honoured; resumable uploads finish only when that many bytes arrived |
| `upload-checksum` | `X-Checksum-Sha256` / `sha256` is verified before publishing |
| `download-digest` | downloads carry `X-Checksum-Sha256` and `Repr-Digest` when the checksum is recorded |
| `checksum-endpoint` | `GET /api/fs/checksum` exists |
| `durable-writes` | the server flushes writes to disk before it answers |
| `resume-multipart` | a continuation chunk may be a multipart body with one `files` part (otherwise send raw only) |

If a flag is missing (older server), fall back to the previous behaviour and show the user nothing alarming; do not fail uploads. Cache the feature set per server and refresh it when you reconnect.

> Update (server answer to your probe): `/api/ping` announces every documented flag the server implements again, with the dashed names exactly as `docs/client-api.md` spells them, keeps the old underscored flags, and reports `auth_required`, `version` and `commit`. That includes `upload-session-idle-expiry` and `resume-if-match`, so your existing resume gate works against this server; gating on `upload-length` (+ `upload-checksum`) as you plan is still the right check for *safe* resume. `os-junk-filter` is announced only while the server's `ignore_os_junk` setting is on (it is on by default now, and the owner can switch it off in the dashboard); then the server drops uploaded desktop junk (`Thumbs.db`, `.DS_Store`, `._*` ...) and names it in the answer's `skipped` list, so you need not filter it. Treat `skipped` as "accepted, not stored": do not mark such a file as failed and do not retry it. (`skipped` is always present and also lists `conflict=skip` files.) Filtering junk on the client as well is harmless. Match flags by exact string. The version is a calendar version, `YYYY.M.D.N` (e.g. `2026.10.19.3`): show it and log it, but **never compare it to decide what the server supports**. The answers to your three questions are in the server's `HANDOFF.md`.

## 2. Uploads

### The rules

- Compute the file's **SHA-256** and its **size** from the bytes you are really going to send. Use an incremental hash and a stream; never load the file into memory.
- Send `Upload-Length: <bytes>` and `X-Checksum-Sha256: <64 hex chars>` on the **first** request of every upload.
  - If hashing before uploading is too slow for a big file, hash **while** you stream and send the checksum late; the server accepts it:
    - one-shot multipart: put a form field `sha256` **after** the file part;
    - resumable: put `X-Checksum-Sha256` on the **final** chunk request (the session may have declared only `Upload-Length`).
- The length must be declared at the start for any upload you may have to resume. **Without `Upload-Length` a request that ends cleanly is published as the whole file**, which is exactly the failure this work removes.
- Zero-byte files: `Upload-Length: 0` counts as "not declared". Upload them as a normal one-shot upload (the checksum of the empty input is still verified).
- A checksum is lowercase or uppercase hex, 64 characters. The server rejects anything else with `400 invalid_checksum`.

### One-shot upload (small files, or any file you do not need to resume)

`POST /api/fs/upload`, multipart, as before (`path`, `conflict`, `mtimes`, `files`), plus the two headers (or the `upload_length` / `sha256` form fields, one value per file in file order). For several files in one request use the form fields; the headers apply to a single file only.

- `200` → `sha256` in the answer is what the server verified. Compare it with yours anyway (cheap) and store it with the file's sync state.
- `422 checksum_mismatch` / `422 size_mismatch` → nothing was published and nothing was left behind. Re-read the local file. If it changed since you hashed it, hash again and restart. If it did not change, the data was damaged on the way: retry from scratch, with a limit (3 tries), then report the file as failed with a clear message. Never retry by "resuming".

### Resumable upload (large files, flaky links)

State per upload (persist it, so a client restart can continue): `upload_id`, local path, `size`, `sha256` (or "pending"), destination, and the last offset the server confirmed.

1. **Choose the `Upload-ID`**: random, unique per file attempt, `^[A-Za-z0-9_-]{1,64}$` (e.g. 32 hex chars). One session = one file. Do **not** put several files under one ID (`400 single_file_session`).
2. **Start**: multipart `POST /api/fs/upload` with headers `Upload-ID`, `Upload-Length`, `X-Checksum-Sha256` (or late, §2 rules), the destination `path` (**required**, `400 destination_required` otherwise), and the file part containing the whole file or only its first chunk.
3. **Continue**: raw body (`Content-Type: application/octet-stream`; multipart only if the server advertises `resume-multipart`, see the update at the top), headers `Upload-ID` and `Upload-Offset: <n>` where **n > 0** and equals exactly the bytes the server holds. `POST /api/fs/upload/resume` is an alias of `POST /api/fs/upload`. Always send a real `Content-Length` or a properly terminated chunked body; an aborted request is detected by the server and its bytes are kept.
4. **Read the answer**:
   - `202` + `{"complete":false,"offset":N}` → store `N`, send the next chunk from `N`.
   - `200` + `{"complete":true,"sha256":…}` → done.
   - `409 offset_mismatch` → ask the status (below) and continue from its offset.
   - `409 upload_in_progress` → another request is still writing this session; wait and ask the status.
   - `409 declared_mismatch` → you sent a different `Upload-Length`/checksum than at the start. That is a client bug.
   - `422 size_mismatch` / `422 checksum_mismatch` → **the session is gone**. Start a new session (new `Upload-ID`), same retry limit as above.
   - `404 upload_not_found` / `spool_missing` → the session is gone (expired after 24 h idle, or its data was lost in a server crash). Start over.
   - `412 etag_mismatch` → the destination changed while you uploaded (you sent `If-Match`). Ask the user or re-sync; do not overwrite silently.
5. **After any error, timeout, dropped connection, app restart or server restart**: `GET /api/fs/upload/status?upload_id=…` → `offset`. **The offset is the only truth**, and it can be *lower* than the last one you saw (after a server crash the server cuts its data back to the last checkpoint it knows is on disk). Seek the local file to `offset` and continue. Never assume your own byte counter.
6. If the status offset is **0**, do not send a raw chunk with `Upload-Offset: 0` (the server reads that as "start a new session" and expects a multipart body). Start again with the multipart start request.
7. To give up: `DELETE /api/fs/upload?upload_id=…`.

Chunk size: 4–16 MiB is fine. The server checkpoints a running request every 64 MiB, so a single huge request is also safe, but smaller chunks make progress bars and retries simpler.

```
hash = sha256(file)                       # or compute while streaming, send late
id   = random_id()
r = post_multipart(start, headers={Upload-ID:id, Upload-Length:N, X-Checksum-Sha256:hash}, part=file[0:C])
loop:
    if r.status == 200 and r.complete: break
    if r.status == 202: off = r.offset
    elif r.status in (409 offset_mismatch, network error, timeout, 5xx):
        off = get_status(id).offset       # 404 here -> restart with a new id
    elif r.status == 422: restart_with_new_id_or_fail()
    r = post_raw(id, off, file[off : off+C])
```

## 3. Downloads

- Normal and ranged downloads from `GET /files/<path>` or `GET /api/fs/raw?path=…` may carry `X-Checksum-Sha256` (hex) and `Repr-Digest: sha-256=:<base64>:`. Both describe the **whole file**, also on a `206` response.
- When a header is present: hash all bytes you wrote to the final local file and compare. For a resumed or ranged download compare the assembled file, never the range. On mismatch delete the partial result, re-download once, then report the file as damaged (and tell the user it may be damaged on the server: run §4's refresh).
- When the header is absent the checksum is simply not recorded yet. If the user needs verification (or your sync engine wants it), call `GET /api/fs/checksum?path=…` first; it computes and records it (large files take time; it stops when you disconnect).
- Never let a missing digest block a download.

## 4. Remembering checksums and re-checking (optional, for sync)

- Store `sha256` + `etag` + size per synced file after each verified upload or download. `etag` is size and modification time, so it detects edits but **not** silent damage.
- Integrity check on request (the server does not scrub on its own): `GET /api/fs/checksum?path=…&refresh=1`. It re-reads the stored file. If the result differs from the checksum you stored while the `etag` is unchanged, the file on the server is damaged (disk fault). Do **not** upload the local copy over it blindly; surface it to the user, and if the local copy still hashes to the stored value, offer to re-upload it. Since 2026-10-19 the server also notices this itself (`damage-detection`): the answer has `changed`, `damaged` and `previous_sha256`, the server keeps vouching for the good checksum, and "keep the server copy" is `POST /api/fs/checksum?path=…&refresh=1&accept=1[&sha256=…]`. See HANDOFF.md.
- `GET /api/fs/properties` includes `sha256` for small or already-recorded files at no cost.
- Rate: refreshes read whole files and the server hashes two at a time. Spread re-checks out; do not run them on every sync.

## 5. Behaviour you must not change

- Keep sending `If-Match` where you did; it still works for uploads and resumed uploads.
- Keep `mtimes` on uploads (the server applies the client's modification time and records the checksum for the file as it ends up).
- Do not retry a `4xx` other than `409 upload_in_progress`/`offset_mismatch` and the `422`s above without changing something.

## 6. Server limits to know

- **WebDAV (`/dav/`) was removed on 2026-10-19.** It had no checksums and its `PUT` wrote in place. Use the JSON API (this file) for every write.
- A session expires after 24 h without activity.
- The server flushes before it answers, so uploads of many tiny files are somewhat slower than before; batch small files into one multipart request (with per-file `sha256` fields).
- There is no per-file size limit. Free space is `upload_available_bytes` in `/api/fs/stats`; an upload that does not fit gets `507 insufficient_storage`.
- Max upload parallelism: `/api/fs/stats` provides `upload_workers` (server-configured concurrent stream count, auto-evaluated or manually set) and `upload_workers_mode` ("auto" or "manual"). VaultDrive can query this to size its parallel upload worker pool.

## 7. Tests to write on the VaultDrive side

Against a throwaway CloudVault (`HOME=$(mktemp -d) ./cloudvault --no-install --password test-password --addr 127.0.0.1:8792`; add `--disk-reserve 500MB`, the smallest reserve, on a small tmpfs HOME: the server keeps that much of the disk free and refuses uploads beyond it):

1. Upload with the right checksum → `200`, `sha256` equals yours; downloading it returns the same digest header.
2. Upload with a wrong checksum → `422 checksum_mismatch`, file not listed (for a resumable upload also `GET /api/fs/upload/status` → `404`).
3. Chunked upload in 3 pieces → `202`, `202`, `200`; downloaded file hashes equal.
4. Kill the connection in the middle of a chunk (send a body shorter than `Content-Length`, then close) → status offset is between the old offset and the end; resume from it completes with a matching hash.
5. Restart the server (SIGKILL) between two chunks → status still answers and the upload completes (the offset may be the last checkpoint).
6. Wrong offset → `409 offset_mismatch`.
7. Declare `Upload-Length` larger than what you send and stop → no file is published.
8. Corrupt a download in a test proxy (flip one byte) → your verification fails and re-downloads.
9. Server without the flags (stub `/api/ping`) → client still uploads the old way.
10. Continuation chunk sent as the client sends it in production (multipart if you still do, raw otherwise) → `200`, and the stored file is **byte-identical** to the local one (compare hashes of the download). Run this one against the real server binary.
11. Declare `Upload-Length`, send a first chunk that is shorter → `202` is not reported as success and the file is not marked clean.

## 8. Definition of done

- [ ] Feature detection from `/api/ping`, with a safe fallback.
- [ ] Every upload sends `Upload-Length` and a SHA-256 (early, or late as described).
- [ ] Resumable uploads persist their state, ask the status offset after every failure, and handle `202`, `409`, `422`, `404`.
- [ ] Downloads verify against `X-Checksum-Sha256` / `Repr-Digest` and re-download once on mismatch.
- [ ] Sync state stores `sha256` and the optional re-check uses `checksum?refresh=1`.
- [ ] Tests 1–11 above pass, and at least tests 3, 4, 5 and 10 run against a real server binary (not only a fake).
- [ ] `HANDOFF.md` in the VaultDrive repo (or its equivalent) notes which server version/flags it needs.

Questions about the server side go into this repo's `HANDOFF.md`.
