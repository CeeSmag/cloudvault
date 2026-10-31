# Changelog

All notable changes to this project are documented here. The format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/).

## [Unreleased]

### Added
- **Tailscale Status Connected Clients Display (`widget_ts_status.go`, `tailscale.go`, `system.go`)**:
  - Enhanced the `Peers` row in the `Tailscale status` widget on Page 1 (Monitor) to display the live count and hostnames of active WireGuard clients directly communicating with CloudVault (e.g. `1 connected (vaultdrive-w11) · 3 on tailnet`).
  - Embedded Tailscale (`tsnet`) and host daemon monitor active direct peer sessions (`p.Active`) and online control-plane presence (`p.Online`), exporting `active_peers_count`, `active_peers_list`, `peers_count`, and `peers_list` via `GET /api/system/tailscale`.
  - Maintained the strict 3-row layout (`Endpoint`, `Peers`, `SSL Cert`) to preserve panel bounds and test contracts.
- **Option [15] Web App Toggle on Page 2 in Settings (`opt_webapp.go`, `spa.go`, `system.go`)**:
  - Added self-contained menu option `[15] Web App` on Page 2 in Settings to completely disable or enable the browser web interface (Vue 3 Single Page Application).
  - Toggling Web App hot-reloads the running server immediately via `POST /api/system/settings` with zero downtime, while persisting to `couldvault-config.json`.
  - When disabled, requests to `/` and static assets return HTTP 404 Not Found JSON (`{"error":"Not found","code":"not_found"}`).
  - Native clients such as VaultDrive (`vaultdrive-w11`), cURL, and REST API integrations continue operating normally without interruption; all `/api/*` and `/files/*` routes remain fully active.
  - Quick Action `[7] Open Web App` displays `[disabled]` when the web app is OFF, shortcut `o` warns with a helpful flash notification, and the footer hint `o Web` is hidden.
  - Added `--webapp=true|false` CLI flag to override the setting on server launch.

### Changed
- **Dashboard Default Refresh Rate Set to 1s (`de_dashboard.go`, `de_msgs.go`, `cv_data.go`)**:
  - Changed default dashboard refresh and tick rate from 250ms (4 Hz) to 1.0s (1 Hz), aligning with the default "LIVE 1s" indicator and reducing idle CPU cycles while keeping dynamic `+`/`-` adjustment intact.
- **Decoupled Zero-Edit TUI Architecture & Component Taxonomy (`internal/tui`)**:
  - Restructured `internal/tui/addons` to enforce The Golden Rule of Zero-Edit Extension: any page, section, widget, or option can be added by introducing a single file with zero modifications to existing files.
  - Numbered dashboard tabs into dedicated files (`page1_monitor.go`, `page2_setup.go`, `page3_theme.go`) registering via `init()` with `.WithOrder(N0)`, eliminating the central monolithic `CloudVaultPages` slice.
  - Decoupled tab badges dynamically via `tabLabel` querying `m.tabBadges[p.badgeKey]`, eliminating cross-file imports between pages.
  - Enforced 5-prefix component taxonomy: `page<N>_` for tab screens, `widget_` for telemetry/display panels (`widget_cv_system.go`, `widget_ts_status.go`, `widget_net_monitor.go`, `widget_disk_io.go`), `sec_` for interactive menu panels (`sec_setup.go`, `sec_actions.go`, `sec_settings.go`, `sec_theme.go`), `opt_` for menu options & sub-views (`opt_diagnostics.go`, `opt_network.go`, `opt_tailscale.go`, etc.), and `comp_` for UI primitives.
  - Added automated architectural guard tests `TestAddonPrefixTaxonomy` and `TestPagesAreIsolatedAndDecoupled` in `de_guard_test.go`.
- **Page 1 Monitor Layout Redesign: Tailscale Status & Dedicated Network Monitor (`sec_ts_status.go`, `sec_net_monitor.go`, `page_monitor.go`)**:
  - Added new `Tailscale status` section (`ts_status`) positioned to the right of `CloudVault System` on Page 1, containing live `Endpoint`, `Peers`, and `SSL Cert` telemetry.
  - Renamed `Tailscale Mesh & Proxy` to `Network Monitor` (`net_monitor`), focusing solely on real-time network traffic throughput, streaming bandwidth, and full-height Braille waveforms.
  - Updated Page 1 layout to `Layout2Top1Bottom` / `LayoutGrid2x2`, pairing `CloudVault System` and `Tailscale status` side-by-side on top, with `Network Monitor` and `Disk I/O Activity` side-by-side below.
- **Linux Console (TTY) Fallback & CP437 Shading (`de_monitors.go`, `de_widgets.go`)**:
  - Fixed missing or unrendered Unicode Braille glyphs (such as `⠸` from `U+2838` in spinner frame 3 and downward wave cells) when running in a Linux virtual console (`/dev/tty1`-`/dev/tty6`, `TERM=linux`) lacking Unicode Braille PSF fonts.
  - Added btop-aligned virtual console detection (`btIsTTY` / `tui.IsTTY`), checking real `/dev/tty` devices and `CLOUDVAULT_TTY` override.
  - Implemented btop-compatible 5x5 CP437 shading tables (`' '`, `'░'`, `'▒'`, `'█'`) in `btBrailleCell` and `btBrailleDownCell` during TTY mode, mapping wave heights onto standard VGA console characters.
  - Added ASCII fallback spinner `{"|", "/", "-", "\\"}` and selection pointer (`>`) in TTY mode, ensuring clean rendering without broken braille runes.
  - Switched waveform divider tags and sparkline indicators from `≤` to `<` in TTY mode for standard console font compatibility.
- **Dynamic Color Theme Control across Waveform Components (`comp_dual_waveform.go`, `comp_single_waveform.go`, `de_theme.go`)**:
  - Refactored `DualWaveform` and `SingleWaveform` to dynamically resolve colors (`topStyle()`, `bottomStyle()`, `axisStyle()`, `bracketStyle()`, `solidStyle()`) against the active palette on each render frame rather than capturing static style structs at creation.
  - Palette changes via Theme settings immediately re-skin all waveforms and dividers across the dashboard without recreating visualizer instances.
  - Registered 16-color native ANSI palette (`btPaletteTTY`) for high-contrast presentation on 16-color VGA/Linux console TTYs.
- **btop-Aligned Network Traffic Waveform Component (`comp_single_waveform.go`)**:
  - Completely rewrote `comp_single_waveform.go` into a high-frequency streaming ring buffer visualizer matching `btop`'s network monitor architecture (`btop_collect.cpp` & `btop_draw.cpp`).
  - Anchored scale ceiling calculations to active visible samples (`computeScaleLocked` over `2 * width` visible window), preventing premature downscale drops while high-throughput wave crests are still scrolling across the screen. Downscaling now begins strictly after the wave finishes scrolling off the visible screen.
  - Removed legacy wall-clock bucket resamplers (`UpdateFromTimeSeries`, `LoadSamples`, `RenderSparklineRow`) in favor of direct rate streaming (`Push(rate)`) sized to `2 * width` points.
  - Aligned scaling optimizer defaults to `btop`: 1.30x upscale headroom, 10% downscale threshold ratio (`DownRatio = 0.10`), 5-cycle debounce counter (`DownLimit = 5`), and 3.0x downscale decay margin.
  - Retained `SingleStreamVisualizer` interface with multi-row Braille rendering and bracketed single-row sparkline widget (`RenderSparklineWidget`).
- **Unified Telemetry & Graph Engine (`de_monitors.go`)**:
  - Centralized all system telemetry, waveform math, meters, and adaptive scaling into `internal/tui/de_monitors.go` as the master engine for Page 1 (`Monitor`).
  - Implemented `btop` dual-counter auto-scaler model (`max_count[0]` & `max_count[1]`) with rolling 5-sample average (`avg5`), deadband hysteresis (10% to 100%), and fast upscale vs debounced decay.
  - Replaced coarse 1-2-5 decade snapping (`btNiceCeil`) in `WaveScaler` with tight proportional scaling (`btRoundScale`) matching `btop`: a 16 MB/s transfer now scales to 21 MB/s (1.30x headroom) instead of blowing up to 50 MB/s. Added `UpdateSync` to synchronize dual-stream auto-scaling to the dominant direction matching `btop`'s `net_sync` mode.
  - Unified metric floors and ceilings (`NetMinScaleFloor = 100 KB/s`, `DiskMinScaleFloor = 1 MB/s`, `DefaultMaxScale`) so all monitors reference a single source of truth.
  - Promoted `WaveScaler` (headroom, deadband hysteresis, debounced decay) and bidirectional Braille primitives (`BrailleUpCell`, `BrailleDownCell`, `SampleHistory`, `TotalWaveDots`, `ClampDots`) to the core TUI engine, eliminating duplicate math in `comp_single_waveform.go` and `comp_dual_waveform.go`.
  - Cleansed `de_widgets.go` to focus strictly on interactive UI chrome (`ChoiceRows`, `SliderBar`, `Spinner`), removing overlapping telemetry code.
- **Tailscale Mesh Traffic Wave Synchronization**:
  - Synchronized `sec_ts_mesh.go` Traffic waveform directly with the dashboard universal refresh rate (`RegisterTickHook`), pushing real-time bandwidth (`RxRate + TxRate`) on every tick matching the `sec_disk_io.go` streaming architecture.
  - Replaced the 120-second historical resampler with streaming ring buffer rendering via `tsWaveform.Render` and `tsWaveform.RenderSparklineWidget`.
- **Dashboard Refresh Rate Smoothness & Dynamic Fast Loop**:
  - Eliminated UI stuttering and ticker cascade when adjusting refresh rate: removed redundant ticker rescheduling and heavy disk rescanning from `changeRefreshRate`.
  - Added dynamic fast sampling to `dashData.fastLoop`: network throughput (`/proc/net/dev`) and CPU metrics now sample dynamically at the active refresh rate (100ms, 250ms, 500ms, 1s, etc.) so Traffic waveforms update continuously without latency.
  - Synced `NetSamples()` on each tick and lowered the hysteresis debounce interval in `WaveScaler` to 40ms to support fluid high-frequency rendering.
- **Graceful shutdown wakes the long-polls**: `GET /api/fs/changes?wait=` holds a request for up to 30 s and nothing woke it, so every restart waited the full 5 s and then cut the connections. On SIGTERM the server now first makes the journal answer every waiting request at once (no events, same `epoch` and `seq`; a request that starts to wait afterwards answers at once too), then calls `Shutdown`, then writes the clean-close marker as before, so the epoch survives and clients simply ask again instead of listing everything. Tests stop a real HTTP server with five parked long-polls and fail if it takes more than 3 s or the answers differ, and check the epoch after a clean stop and start.
- **Trash and restore tell the truth** (`trash-restore-info` in `/api/ping`): `POST /api/fs/trash/restore` answers `{"success", "restored_path", "renamed"}` (`renamed: true` when the original name was taken and the item came back as `name_restored_<time>.ext`, never overwriting the occupant; the name is now unique even for two restores in one second), an unknown id is `404 not_found` (was a generic 500), and errors go through the same mapping as the other routes. Trash ids that contain `/`, `\` or `..` are rejected as `404` (`DeletePermanentlyFromTrash` and `RestoreTrash` joined the id to the trash path unchecked). `POST /api/fs/trash` writes the item's manifest first (temp file, rename, fsync) and removes it if the move fails; a failed manifest write now fails the whole operation with `500` and leaves the item where it was (it used to log a warning and leave an unlisted item in `.trash`). A manifest whose item is gone is not listed and cannot be restored. `item.id` of the trash answer is documented as part of the contract (undo).
- **Durable namespace changes**: after mkdir, new file, rename, move, copy, move to trash, restore and permanent delete the folders whose entries changed are fsynced before the answer is sent (both parents of a move, the trash folder when an item went in or out, every new folder of `mkdir a/b/c` except the last, and the folders of a copied tree before it is published), and a new file's data is fsynced (`new`). Only the touched folders are flushed. A move across file systems flushes the copy before it removes the source, and replacing a file by `cut`/`copy` flushes the trash link before the old name is replaced. Before, only uploads and the journal did this, so a power cut could undo an operation the client had been told succeeded. A flush error answers `500 internal_error` (no host details); the change is **not** rolled back (it was made and is visible, undoing it needs the disk that just refused to sync) and the journal records it, so a client that gets a 500 must look at the state (change feed or listing) before it retries.
- **One lock for namespace changes**: mkdir, new file, rename, move, copy (its commit), move to trash, restore, permanent delete and the final rename of an uploaded file now run one at a time (a single mutex around their check-and-act; reads never take it). Before, two clients, or a replayed offline queue and a live user, could interleave: two `mkdir` of one path both succeeded, a `cut` could overwrite a file another `cut` had just created, a rename and a trash of the same item could both "win". Now exactly one of several concurrent creates or moves onto one name succeeds and the others get `409 destination_exists`. The lock is held for the check and the act only: a copy is written to a hidden temp name (`.cv-write-copy-*`) without it and published with one rename (so a copy also appears whole or not at all, with one `add` event for its root), a permanent delete renames the item into `.cache/deleting` under the lock and deletes the files after releasing it (what a crash leaves there is deleted at the next start), and an upload streams without it and only its final rename takes it. Unavoidable long holds, documented: a move or trash across file systems copies under the lock (the trash can be configured on another disk), and replacing a folder via `cut`+`overwrite` measures the old folder's size for the trash manifest. `new` creates the file exclusively and fsyncs it; `copy` of a folder creates missing parent folders with journal events (before: silently).
- **Copy onto an existing folder is `409 destination_exists`** (was: merged, overwriting same-named files inside without a trace). A copy onto an existing file replaces it and trashes the old file (`safe-replace`). `POST /api/fs/copy` with `paths` now answers `failed` for items that could not be copied (they were skipped silently), and `CutMultiple`'s `move_failed` no longer carries the raw OS error text.

### Added
- **Single-Stream Waveform Component & btop Range Optimization**:
  - Refactored Tailscale Mesh traffic telemetry in `sec_ts_mesh.go` into a modular, self-contained `SingleWaveform` visualizer component (`comp_single_waveform.go`).
  - Implemented `SingleStreamVisualizer` interface supporting both multi-row Braille waveforms and compact inline bracketed sparkline rows (`[⡀⣀⠤⠒⠂] ≤1K/s · 120s`) with automatic cell width calculation and time-series resampling.
  - Implemented `WaveScaler` (`wave_scaler.go`) providing `btop`-inspired adaptive range optimization:
    - **Headroom Multiplier (1.25x)**: leaves 20–25% visual headroom so peak wave crests never collide with top borders or divider baselines.
    - **Deadband Hysteresis**: suppresses vertical jitter and breathing during steady workloads between 20% and 100% of the active scale.
    - **Debounced Downscale Decay**: prevents sudden single-frame scale drops ("scale pop") when high-throughput bursts subside, requiring 5 consecutive cycles of low throughput before stepping down conservatively.
  - Applied adaptive range optimization to both `SingleWaveform` (Tailscale Mesh traffic) and `DualWaveform` (Disk Read/Write activity).
- **Dashboard Theme Page & Section Gap Slider**:
  - Added Dashboard Page 4 (**`4 Theme`**) reachable via `Tab` / `Shift+Tab` or by typing `19`.
  - Added **`[19] Section Gap`** (`section_gap` in configuration) controlling the horizontal padding (`btSectionGap` / `btSectionPadding`) between side-by-side panels on **Monitor** and **Quick Actions & Settings**.
  - Selecting `[19] Section Gap` opens an interactive slider pop-up (`0` min to `10` max spaces, default `2`) with live visual border preview (`←`/`→` to slide, `r` for default `2`, `Enter` to save, `Esc` to cancel); saving persists to `~/.config/couldvault-config.json` and updates the dashboard layout immediately.
- **Catching up from the item index** (`feed-catchup` in `/api/ping`, with `item-ids`; step 6 of `ITEM_IDS_PLAN.md`): a client whose `since` is older than the 50,000 events the journal keeps (same epoch) can send `GET /api/fs/changes?since=&epoch=&catchup=1` and get `{"epoch","seq","catchup":true,"events","more"}` instead of `reset`: one event per item that changed after `since`, made from the item's row (an `add` with its current path, id, parent_id, size, time and etag for a live item; a `remove` with its id, parent and last known path for one that is gone, lost, trashed or below such a folder), ordered by its last change, paged without splitting rows of one seq. For this every event now stamps its item's `changed_seq` (one `UPDATE` after the event is numbered, nothing set it before). The index vouches only for what it saw: the floor (`catchup_floor` in the index's meta table) goes up after an event without an ID, a rebuild walk, a run of the server without the index (the journal seq is stored at close and compared at open), and a purge of old retired rows; a new journal epoch clears every `changed_seq`. Below the floor, in another epoch, ahead of the server, during a rebuild or without `catchup=1` the answer is the old `reset`. See `docs/client-api.md` 4.10.
- **Addressing by item ID** (`ops-by-id` in `/api/ping`, with `item-ids`; step 5 of `ITEM_IDS_PLAN.md`): wherever a route takes a `path` it now also takes the item's `id` (`list`, `properties` (answers the current `path`), `stat` (`ids`), `tree`, `search`, `raw`, `/files/?id=`, `download`, `checksum`, `content`, `touch`, `rename` (`id` + `name`), `cut`, `copy`, `trash`, `permanent`); destinations take `dest_parent_id` (+ `name`), creations `parent_id` + `name` (`new`, `mkdir`, `upload`), multi forms `ids`, batch ops `item_id`, `parent_id`, `dest_parent_id`, `name`. The ID is turned into a path under the namespace lock in the same critical section as the change (the storage operations take an ID reference where they took a path), so a queued change lands wherever the item is now, also after a folder above it was renamed. The index is checked against the disk: an item at that path that does not carry the ID (or, without extended attributes, is not on the recorded inode) is `409 id_stale` with `Retry-After: 5` and nothing changes. Other answers: `404 not_found` (unknown or retired), `404 in_trash`, `503 index_rebuilding`, `400 ids_unsupported`, `invalid_id`, `path_and_id`, `not_a_directory`, `not_a_file`, `invalid_name`. `If-Match`, `If-Dir-Seq` and `Idempotency-Key` work as with paths. A resumable upload started with `parent_id`/`id` keeps that target in its session sidecar and resolves it again at the last chunk. `trash/restore` and `DELETE /api/fs/trash` keep taking the trash item's `id`. Not covered: thumbnails, video, HLS. An existing `ErrInvalidPath` (and a content save of a folder) now answers `400` instead of `500`. See `docs/client-api.md` 4.16.
- **Item IDs in answers and events** (`item-ids`, `item-ids-durable` and `vault_id` in `/api/ping`; steps 1 to 3 of `ITEM_IDS_PLAN.md`): every file and folder has a permanent, opaque ID that is never changed or reused, stored in the extended attribute `user.cloudvault.id` of the item itself and indexed in `<storage>/.cache/index/items.db` (SQLite, rebuilt from the disk when damaged, foreign or after a crash). The serving process opens the index at start (`OpenIndex`) and closes it after the HTTP server stopped and before the journal closes; the dashboard's own `Storage` keeps IDs off. Answers gain `id` and `parent_id` (omitted while IDs are off): `list`, `properties`, `stat`, `search`, `tree`; `new`/`mkdir` (also `item`), `rename`, `cut`, `copy` (single: `id`/`parent_id`; with `paths`: `ids` by source path), uploads (`ids` next to `etags`, `id`), `trash` (`item.item_id`), `trash/restore` (`restored_id`), permanent deletes (`id`) and batch results (`item_id`, `parent_id`; `id` stays the client's own operation id). Listings read the IDs of a folder with one query; an item the index does not know gets its ID and row on first sight. The listing ETag covers the IDs. Change-feed events gain `id`, `parent_id` and, for `rename`, `from_parent_id`; a `remove` carries the ID the item had, and the index row is written before the event is recorded. A copy onto an existing file records a `remove` naming the replaced item's ID before the `add`. Upload and permanent-delete answers report the ID the operation itself placed or retired. IDs given to existing items are flushed together by one debounced `syncfs`. `ops-by-id` and `feed-catchup` are not announced. Documented in `docs/client-api.md` 4.15.
- **Folder sequence for preconditions** (`dir-seq` in `/api/ping`): `GET /api/fs/properties` has `dir_seq`, the highest journal seq of any event at or below the item (the event's path, the `from` of a rename and every ancestor are updated where events are emitted; kept in memory, at most 100,000 folders). `POST /api/fs/trash`, `/cut`, `/rename`, `/permanent` accept `If-Dir-Seq: <n>` (+ optional `If-Dir-Epoch`): when the item's `dir_seq` is greater (a file added or changed anywhere inside), the server answers `412 {"code":"dir_changed"}` and does nothing; the check runs under the namespace lock, in the same step as the operation. Numbers are conservative: after a restart every folder reports at least the journal seq of the start, a full table lifts the floor to the highest number it dropped, and a different `If-Dir-Epoch` fails, so an unknown state reads as "changed". Batch operations take `if_dir_seq` / `if_dir_epoch`. Documented in `docs/client-api.md` 4.14.
- **Event origin** (`event-origin` in `/api/ping`): change-feed events have an optional `origin`, the `Idempotency-Key` of the request that caused the change (for a batch operation its own `key`, else the batch's key). It is carried to the journal by a context (`storage.WithOrigin`) that the namespace operations (`Mkdir`, `CreateFile`, `Rename`, `Copy`, `CopyMultiple`, `Cut`, `CutMultiple`, `MoveToTrash`, `RestoreTrash`, `RemovePermanently`) now take as their first parameter, so behaviour is unchanged; events from the rescan, uploads, saves and requests without a key have no `origin` (the field is left out). It is stored in `changes.log` as an optional field of the same version-1 format: files written before load as before, and an older server reading a newer file ignores the field.
- **Batch endpoint** (`batch-ops` in `/api/ping`): `POST /api/fs/batch {"ops":[{"id","op":"mkdir|rename|cut|copy|trash","path","src","dest","name","overwrite","permanent","if_match","key"}],"stop_on_error"}` runs up to 500 operations (body at most 1 MiB) in order and answers `{"results":[{id, ok, status, code, error, etag, item, replaced_trash_id, replayed, skipped}],"applied","stopped"}`. Each operation is carried out by the handler of its single-request counterpart, called in-process with the same JSON and `If-Match`, so validations, errors, durability and journal events are identical to the single calls (a test compares the journals), and each takes the namespace lock on its own. `stop_on_error` leaves the operations after the first failure unrun (`skipped: true`). The whole request honours `Idempotency-Key`; an operation's own `key` goes through the same persistent store as a single request with that key (so a batch that was cut off can be sent again whole and only the missing operations run, and the key also works on the single route). A batch runs to the end even if the client disconnects. Documented in `docs/client-api.md` 4.13.
- **Safe replace** (`safe-replace` in `/api/ping`): `POST /api/fs/cut` with `overwrite: true` used to `RemoveAll` the destination before renaming, so the replaced item was gone for good (not even in the trash) and a failing rename lost both. Now the old destination goes to the trash first, with a manifest (a file over a file is hard-linked into the trash and replaced atomically by `rename(2)`, so the destination exists at every moment; folders, mixed kinds or a trash on another file system are moved into the trash and put back if the second step fails). The answer has `replaced_trash_id` (empty when nothing was replaced; batch form: `replaced_trash_ids`, path to id, when non-empty); the journal records the replaced path as `remove` and then the `rename`. Moving a folder into itself is refused before anything moves. `POST /api/fs/copy` over an existing **file** does the same (copy written next to it, fsynced, renamed over it, old file to the trash). `rename` uses `renameat2(RENAME_NOREPLACE)`: it can no longer overwrite a destination that appears between the check and the rename. A cross-device move only falls back to copy-and-remove for `EXDEV` (other rename errors are the answer) and removes a half-made copy.
- **Persistent idempotency** (`idempotency-persistent` in `/api/ping`, keeps `idempotency-key`): the answers kept for `Idempotency-Key` now live **24 hours** (was 10 minutes), up to **20,000** answers and **64 MB** of stored bodies (was 2,000 keys), and survive a restart. They are appended to `<storage>/.cache/idempotency/answers.log` (mode 0600, hidden like the change journal, fsynced in batches of at most 100 ms and on a clean stop, compacted to the live answers at 16 MiB, expired answers dropped on load, a torn last line cut off). Requests still running are not saved. A missing or damaged file starts empty (warning logged) and the flag is not announced while the file could not be opened. The semantics are unchanged: same key + same request = stored answer with `Idempotent-Replayed: true`, same key + another request = `422 idempotency_key_reuse`, a repeat of a running request waits (`409 in_progress` after 30 s), a `5xx` is not stored. Lets a client replay a queued create, rename or delete hours later, or after a server restart, without it running twice. Documented in `docs/client-api.md` 4.11.
- **Recursive listing and batch stat** (`tree-listing`, `batch-stat` in `/api/ping`): `GET /api/fs/tree?path=&limit=&cursor=` lists everything below a folder depth first in name order (`name`, `path`, `is_dir`, `size`, `mtime_ms`, `etag`), at most 5000 per page, `X-Next-Cursor` for the next page and `X-CloudVault-Epoch`/`X-CloudVault-Seq` like listings. The cursor is the last entry's path and keeps working if that entry was deleted; links to folders are listed but not entered. `POST /api/fs/stat {"paths":[…]}` (at most 200) answers `{"results":[{path, exists, entry}]}` with the same entry object a listing gives, and the same headers.
- **`dir_etag` documented as what it is** (no code change): it is `"dir-<folder mtime in ns, hex>-<folder inode size>"` taken from the folder's own `stat`, not a tag of its content, and the docs wrongly said clients could use it to detect subtree changes. It changes when an entry is added, removed or renamed directly in the folder, but not when a file inside is rewritten in place (uploads default to `conflict=overwrite`) or when something changes deeper. Clients must not use it to skip a tree; the change feed and the listing `ETag` (which covers every direct entry) are the tools for that. Making it cover the content would need a `ReadDir` and a stat of every child for each subfolder of every listing, so it was left as it is. A test pins the behaviour.
- **The rescan uses item IDs** (step 4 of `ITEM_IDS_PLAN.md`; no new flag): changes made on the server machine outside the API now carry `id`, `parent_id` and `from_parent_id`. A `mv` of a file or folder is ONE `rename` event with the item's ID, also between two watched folders (the removes of a round are held back until every folder was read); a moved folder is one event and the snapshots below it follow. An item the rescan finds missing is a `remove` with its ID and its index row becomes *lost* (not retired; removed after 30 days, with the rows left below a lost folder): if its ID shows up again the row is live again and that is an `add` with the same ID. A new file or folder gets an ID and a row (the mark changes the ctime, not the mtime, so the ETag stays); a `cp -a` copy gets a new ID and the original keeps its own; a file replaced by rename-over is a `remove` of the old ID then an `add` of a new one; without extended attributes the inode follows a move (rule 8). Rows are written under the namespace lock before the event is recorded; while the index is rebuilt the rescan reports without IDs as before. Listing a folder that holds a `cp -a` copy no longer gives the copy the original's ID. A listing, `properties`, `stat`, `tree` or `search` that finds a lost item back (an `add` with its ID), an item moved outside the API that the rescan has not seen yet (a `rename`) or an item that took another's name (a `remove` of the other, then the `add`) records that event before it answers, so the feed never misses it. Details in `docs/client-api.md` 4.10 and 4.15.
- **Rescan for changes made outside the API** (`rescan_minutes`, default 5, `0` = off): the server remembers what each folder looked like when a client last listed it (name, kind, size, time per entry) and every few minutes reads the folders listed within the last hour again; differences are recorded as `add`, `change` and `remove` events (a changed subfolder shows as a `change` of that folder), which also drops the matching cached listings. Journaled API changes update the remembered state, so nothing the API recorded is reported twice, and a rescan that raced with an API change leaves that entry for the next round. It reads in batches of 200 entries with short pauses, waits (up to 2 s at a time) while short API requests run, never watches `.trash`, `.cache`, temp files or junk, and keeps at most 2,000 folders / 400,000 entries (the longest-unlisted go first). No file watcher (`fsnotify`) is used.
- **Cheap `304` for unchanged listings**: the server remembers the ETag of each listing (per folder, `limit`, `cursor` and `item_count`) with the journal seq it was computed at and answers `If-None-Match` with `304` without reading the folder or its entries, until a journal event could have changed it: an event drops the listing of the changed item's folder, of that folder's parent (a subfolder's time is part of the ETag) and, for a folder, of everything below it; so do failed operations that may have left temp files behind. The ETag is the one `ListDir` computes. A hit costs one `stat` of the folder itself, so a file added, removed or renamed in it directly on the machine is still noticed at once; a folder changed less than 50 ms ago is not remembered (file system clocks are coarse); entries expire after 3 minutes and at most 2,048 are kept. A property test applies hundreds of random operations and fails if any remembered ETag differs from a fresh one.
- **Idempotency keys** (`idempotency-key` in `/api/ping`): `POST /api/fs/new`, `/mkdir`, `/rename`, `/copy`, `/cut`, the trash routes (`POST`, `DELETE`, restore) and `/api/fs/permanent` accept an `Idempotency-Key` header (1 to 128 visible ASCII characters). The server remembers method, path and query, `If-Match` and body hash, with the status, body and headers it answered, for 10 minutes (at most 2,000 keys, in memory; later made persistent and 24 hours long, see above). A repeat of the same request returns that answer with `Idempotent-Replayed: true` and does nothing again (also for refusals; a `5xx` is not remembered, so a repeat runs the request). The same key with a different request answers `422` `idempotency_key_reuse`; a repeat of a request that is still running waits for it (`409` `in_progress` after 30 seconds); an invalid key is `400` `invalid_idempotency_key`. Uploads are not covered (they have their own resume logic). Documented in `docs/client-api.md` 4.11.
- **Journal position on reads**: `GET /api/fs/list` and `GET /api/fs/properties` send `X-CloudVault-Epoch` and `X-CloudVault-Seq`, also on `304`. The seq is read before the directory or file, so the answer is at least as new as the seq it reports and a client can safely apply the events after that seq on top of what it caches. A test lists a folder while files are being added and fails if a listing lacks a change numbered up to its own seq.
- **Change feed** (`changes-feed` in `/api/ping`): `GET /api/fs/changes?since=&epoch=&wait=&limit=` answers `{epoch, seq, events, reset, more}`: the changes after the sequence number the client has applied (see the journal below). Without `since` it only bootstraps (the current `epoch` and `seq`). With nothing newer and `wait` (0 to 30 seconds) it holds the request until an event arrives or the time is up, and lets go the moment the client disconnects; at most 64 requests may wait (`429 rate_limited` beyond that). `reset: true` (no events) tells the client to list again: a different `epoch`, a `since` older than the 50,000 events kept, or a `since` in the future. `limit` defaults to 1000 and is cut to 5000. Same authentication as the other `/api/fs` routes, `GET` and `HEAD` only. The HTTP server has no write timeout, so a long-poll is not cut. Documented in `docs/client-api.md` 4.10; `scripts/smoke-test.sh` has a round trip.
- **Change journal** (behind the `changes-feed`): every change to the storage folder made through the API (new file or folder, upload, save, touch, rename, move, copy, delete, move to trash, restore) is numbered and recorded after it succeeded and before the answer is sent: `add`, `change`, `remove` or `rename` (a renamed or moved folder is one event for its root), with the path as the API spells it, `is_dir`, `size`, `mtime_ms` and, for files, the same `etag` the listing shows. Nothing under `.trash` or `.cache`, no upload or save temp file and no OS junk (while the filter is on) is recorded. The last 50,000 events are kept in memory and appended to `<storage>/.cache/journal/changes.log` (fsynced every 100 ms, compacted to the ring at 16 MiB, mode 0600, locked against a second process). The journal has a random epoch created with the file; a missing, damaged or not cleanly closed file (the process died) starts a new journal with a new epoch, so clients list again instead of trusting numbers that may have been lost. A test parses the sources and fails when a function that changes files neither records an event nor is listed as exempt.
- **Hardware Evaluator & Auto-tuning Upload Workers**:
  - Added Dashboard Page 3 setting **`[18] Upload Workers`** (`upload_workers` and `upload_workers_mode` in configuration) featuring 3 choices:
    - **`[1] Evaluate System`**: inspects CPU hardware threads, SHA-NI acceleration, storage drive rotational type (NVMe SSD vs SATA SSD vs mechanical HDD), and active network interface (Ethernet link speed vs Wi-Fi half-duplex) to diagnose bottlenecks and recommend optimal concurrency.
    - **`[2] Automatic (Recommended)`**: evaluates optimal worker concurrency dynamically on every server startup and applies it automatically.
    - **`[3] Manual Input`**: custom concurrency bounded between `1` and the evaluator's detected safe hardware ceiling (e.g. HDD capped at 3 to prevent head thrashing).
  - Resilient error handling and fallbacks: invalid inputs, non-numeric strings, and numbers exceeding the evaluator ceiling show clear inline guidance; empty inputs and `Esc` cleanly cancel.
  - Server startup evaluation: in Auto mode, CloudVault runs hardware evaluation upon launching and logs the detected hardware profile.
  - API exposure: `GET /api/fs/stats` and `GET /api/system/settings` expose `upload_workers` and `upload_workers_mode`.
- **Three-page TUI dashboard architecture**: the interactive terminal dashboard is separated into three dedicated pages to eliminate crowding:
  - **Page 1: Monitor**: dedicated system and network observability displaying the *CloudVault System* status and *Tailscale Mesh & Proxy* telemetry with an expanded multi-row WireGuard throughput braille waveform.
  - **Page 2: First-Time Setup**: sequential setup checklist (`[1]`–`[6]`) with step badges, allowing full visibility without scrolling.
  - **Page 3: Quick Actions & Settings**: two balanced side-by-side (or stacked) panels for *Quick Actions* (`[7]`, `[8]`, `[9]`, `[12]`, `[15]`, `[16]`) and *Settings* (`[10]`, `[11]`, `[13]`, `[14]`, `[18]`, `[17]`, `[99]`).
  - **Dedicated Page Tab switching**: `Tab` and `Shift+Tab` now exclusively switch between the three pages (`Monitor` → `First-Time Setup` → `Quick Actions & Settings` → `Monitor`).
  - `←` and `→` arrow keys switch between the *Quick Actions* and *Settings* panels on Page 3.
  - Cross-page number shortcuts automatically navigate to and focus the target item across all pages.
- **Restart without sudo.** `[8] Restart Server`, and the restart after saving a setting or a new password, no longer ask for the sudo password: the dashboard sends the service (which runs as your user) `SIGUSR1`, the server shuts down cleanly and exits with code 75, and systemd (`Restart=on-failure`) starts it again. A request in the server's first 15 seconds waits until then, so systemd's limit of 5 starts a minute is never reached. A server not started by systemd ignores the request and keeps running. The dashboard falls back to `sudo systemctl restart` only when the service is stopped, the signal is refused, or the old process does not stop (an older version). New installs get `SuccessExitStatus=75` and `RestartForceExitStatus=75`, so such a restart is not logged as a failure; existing units restart the same way without being rewritten. Stop, Start and start-at-boot still need sudo.
- Dashboard: a saved setting that the running server does not use yet (it is read at startup) is marked: its row shows `[not applied]` and `[8]` shows `[r · restart to apply]`. The server tells the dashboard what it runs with through the local-only `GET /api/system/settings`.
- **Storage limits** (`storage-limit` in `/api/ping`), on request of the owner. Dashboard `[10] Storage Limits` opens a pop-up that explains the setting and offers `[1] Max Storage` (the default: the storage folder may use the free disk space minus the reserve), `[2] Storage Limit` (a cap on what the folder holds, files and trash together) and `[3] Reserve Limit` (the disk space always kept free). Both sizes accept `20GB`, `500MB`, `1.5T` or plain megabytes and are at least 500 MB; they are checked against the disk at that moment (a limit up to what is stored plus the free space minus the reserve, a reserve up to the free space). A value out of range opens a warning offering the nearest allowed one, `Esc` goes back to correct it, and a limit below what is already stored or a reserve that leaves the limit out of reach asks first. Saving restarts the server. When there is no room, uploads, copies, editor saves and new files answer `507` with `{"code":"storage_full"}` (the limit, naming it) or `insufficient_storage` (the disk); a declared length is refused before any data is read, an undeclared one as soon as it no longer fits, and nothing is left behind. Concurrent writes reserve their room first, so two uploads cannot both be promised the last gigabyte. What the folder holds is a running total (a walk at start and every 10 minutes, plus every write and known removal); until the first walk finishes only the disk is enforced. A disk whose free space cannot be read refuses writes instead of allowing them. `GET /api/fs/stats` gains `storage_mode`, `storage_limit_bytes` and `storage_used_bytes`, and `upload_available_bytes` is now the room left under both bounds. The web app's storage gauge fills up to the limit, turns red and says when the storage is full, and a file that does not fit fails before it is sent. New setting `storage_limit_mb` and flag `--storage-limit`; both size settings may also be written as text (`"20GB"`), and an invalid or out-of-range value is corrected with a warning instead of keeping the server from starting.
- **Upload takeover** (`upload-takeover` in `/api/ping`): a new request for an `Upload-ID` that an older request is still writing cancels the older one (its read of the body is ended at once) and takes the session, instead of answering `409 upload_in_progress` until the dead connection of a client that gave up times out (16 s to about 3 min). The older request saves what it had received; if it does not stop within 5 seconds the answer is still `409 upload_in_progress`.
- **Integrity scrub** (`integrity_scrub`, ON by default): a slow background pass that re-reads stored files about once a week, one file at a time, resting at least as long as each read took (so it uses at most half of the disk's time), oldest verification first, and compares them with their recorded SHA-256. A mismatch marks the file damaged, logs an `INTEGRITY` error and keeps the good checksum. It never records a hash for a file that has none and never changes or deletes a file's content. The time of the last confirmation is a separate extended attribute, `user.cloudvault.verified`. `GET /api/fs/stats` gains `damaged_count`, `integrity_scrub` and `integrity_last_pass`; the local-only `GET /api/system/integrity` feeds the dashboard.
- Dashboard `[15] Integrity Check`: a pop-up with ON and OFF that explains the check, shows the last look and lists up to five damaged files (the menu row turns red with `[N DAMAGED]`). Choosing a different value restarts a running server.
- **Damage detection** for stored files (`damage-detection` in `/api/ping`). A `GET /api/fs/checksum?refresh=1` that reads different bytes than the recorded SHA-256 while size and modification time are unchanged (silent disk damage) no longer overwrites the record: the good checksum is kept, the file is marked damaged (a second extended attribute, `user.cloudvault.damaged`), an `INTEGRITY` error is logged once, and the answer carries `changed`, `damaged`, `previous_sha256`, `damaged_sha256` and `damaged_at`. Plain calls keep answering with the good hash and say `damaged`. Downloads keep the good `X-Checksum-Sha256`/`Repr-Digest` (so a client's digest check fails), `/api/fs/raw` and `/files/*` add `X-CloudVault-Damaged: 1`, and `/api/fs/properties` has `damaged`. `POST /api/fs/checksum?refresh=1&accept=1[&sha256=<hash>]` adopts the bytes on disk on purpose (`409 accept_mismatch` when the optional hash differs); it must be a POST because it changes what the server vouches for. Good bytes coming back (a restore) clear the mark.
- Dashboard **Storage** rows in the *CloudVault System* panel: `System` (what the whole disk holds and has left), `Vault` (what CloudVault's files take and how much more they may use: free disk space minus the upload reserve) and `Trash` (size and item count), replacing the single used/total line. The vault and trash sizes need a walk of the storage folder, so they come from their own collector (every 30 seconds, and after the trash is emptied) and read `measuring…` until the first walk is done.
- Dashboard `[12] Trash` under **Quick Actions & Settings**, tagged with the trash size (`[1.2 GB]`, `[empty]`). It opens a pop-up that explains the trash and offers `[1] Delete Trash` (asks for the word `delete`, then removes everything in the trash for good; a running server does it through `DELETE /api/fs/trash?all=true`, otherwise the files are removed directly) and `[2] Restore Trash`, which is listed but does nothing yet.
- Dashboard `[14] Junk File Filter` under **Quick Actions & Settings**: a pop-up with ON and OFF that explains in a few lines what the filter does (hide desktop junk such as `Thumbs.db` and `.DS_Store` from lists, search and WebDAV and drop it on upload, or store and show it like any other file) and saves `ignore_os_junk`. Choosing a different value restarts a running server; choosing the current one changes nothing.

### Fixed
- Upload answers carry the `etags` map again (every stored file's final name → its new ETag, read after `mtimes` was applied; `{}` when nothing was stored), in multipart uploads, finished resumable uploads and answers where every file was skipped. The 2026-10-13 layout refactor had dropped it, although it was documented; only the single `etag` of the last file was left.
- A restart that failed after saving a storage, junk filter, integrity or video transcoding setting said only the restart error, and a refused sudo prompt said "nothing was changed" although the value was saved. The footer now says the value is saved but not in effect until the server restarts.
- The server undid settings saved in the dashboard: saving Tailscale settings (from the dashboard or the web app) wrote back the whole configuration as the server had it at startup, so a storage limit, reserve, password or any other value saved since, but not yet applied by a restart, was lost. The server now changes only the Tailscale settings in the file.
- Video transcoding and thumbnails respect the free-space reserve. Before preparing the next 80 seconds of a video the server makes sure 256 MB above the reserve are free, first by removing video sessions nobody watched for 30 seconds, then the session's own segments well behind the viewer; without that room nothing is started and the stream answers `507 insufficient_storage`. A running transcode is stopped when the disk reaches the reserve (without blaming the GPU, which used to switch the session to the CPU), and idle sessions are removed after 30 seconds instead of 5 minutes while the disk is low. A picture's thumbnail is still shown on a full disk but not cached; other previews wait until there is room. The web player then plays the file as stored when the format allows it, and otherwise says the server's disk is too full instead of "Playback failed".
- File names with two dots inside them (`Wait... what.mkv`, `a..b.txt`, `..leading.txt`) can be read, renamed, moved, copied and deleted again. `SafePath` refused any path containing `..` anywhere, so such a file could be uploaded but never touched afterwards. Only a whole `..` path segment (split on `/` and `\`) is refused now; the root and symlink containment checks are unchanged.

### Removed
- **Background integrity scrub** (`integrity_scrub`, added 2026-10-19). Integrity is now checked only when files are stored (declared length and SHA-256 verified before publish, hash recorded) and when a client asks (`GET /api/fs/checksum?refresh=1`, which still marks damaged files). Gone with it: the dashboard `[15] Integrity Check` pop-up (Quick Actions are now `[7]`, `[8]`, `[9]`, `[12]`, `[16]`), `GET /api/system/integrity`, and `damaged_count`, `integrity_scrub`, `integrity_last_pass` in `GET /api/fs/stats`. An `integrity_scrub` key left in the config file is ignored. The `user.cloudvault.verified` attribute is no longer written.
- **The per-file upload size limit**, on request of the owner: a file of any size is accepted while it fits in the free disk space minus the reserve. Gone are the dashboard's `[10] Max Upload Size`, the `max_upload_mb` setting (an old key in the configuration file is ignored), the `max_upload_bytes`/`max_upload_mb` fields of `GET /api/fs/stats`, the `413` answer and the web app's per-file "Too large" check. `--max-upload` is still accepted so older scripts keep starting, but it does nothing and logs a warning. An upload that does not fit in the free space still gets `507 insufficient_storage`, before its data is read when it declares its length; the web app now says "Not enough space" up front for such a file.
- **WebDAV (`/dav/`)**, on request of the owner and the VaultDrive client, which only uses the JSON API: the `internal/webdav` package, the `/dav/` mounts, the `webdav_quota` feature flag in `/api/ping`, the RFC 4331 quota code, `X-OC-Mtime` handling and its documentation. It was the one write path without length or checksum checks (an interrupted `PUT` could leave a truncated file) and had a login throttle of its own. Every method on `/dav` and `/dav/...` now answers `404` with `{"code":"not_found"}`. The shared login code still accepts HTTP Basic; removing that is a separate decision.

### Changed
- Builds are no longer marked `-dirty` because of the generated `graphify-out/` folder, which a hook rewrites after every commit. `scripts/version.sh` ignores it when it checks for uncommitted changes, and `scripts/build.sh` takes both the version and the `-dirty` mark of the commit from it. Any other uncommitted or untracked file still makes a build `-dirty`.
- The free-space reserve is **1 GB** by default (was 10 GB) and never less than **500 MB**: `disk_reserve_mb: 0` and `--disk-reserve 0` no longer switch it off but give 500 MB, with a warning. A configuration that already says `10240` keeps 10 GB. `--disk-reserve` also takes sizes such as `1GB`.
- Dashboard: the **Quick Actions & Settings** page organizes actions into two lists, **Quick Actions** (`[7]` `[8]` `[9]` `[12]` `[15]` `[16]`) and **Settings** (`[10]` `[11]` `[13]` `[14]` `[18]` `[17]` `[99]`). On terminals 100 columns wide or more they sit side by side under First-Time Setup, so the menus need about six rows less; narrower terminals stack all three lists. Numbers and shortcuts are unchanged; `Tab`/`Shift+Tab` now cycle through three lists.
- `GET /api/fs/checksum?refresh=1` no longer records whatever it reads when a valid record exists and the bytes differ; before, one refresh made the server vouch for the damaged bytes and every download then carried their digest. The `sha256` field still is the hash of the bytes read.
- Setting a file's modification time (`/api/fs/touch`) keeps its checksum record and damage mark instead of letting them expire, so a touch cannot hide damage.
- `ignore_os_junk` is ON by default (a configuration without the key gets ON; one that says `false`, as written by earlier versions, stays OFF until it is switched in the dashboard). `--ignore-os-junk` and `--ignore-os-junk=false` now override the saved setting for one run in both directions; before, the flag could only turn it on.
- Dashboard Quick Actions are renumbered to make room for `[12] Trash` and `[15] Integrity Check`: Video Transcoding is `[13]`, Junk File Filter `[14]`, Diagnostics & Logs `[16]`, Reset All Settings `[17]`. The status panels are two rows taller, so a terminal needs about two more rows before the menus switch to one item per row.
- Application versions are now calendar versions, `YYYY.M.D.N` (UTC date of the commit, then the commit's 1-based number among that day's commits on `main`; e.g. `2026.10.19.3`). The number is derived from git by `scripts/version.sh` and stamped into the binary by `scripts/build.sh`, so it is never edited by hand; a plain `go build` reports `0.0.0-dev` and a build with uncommitted changes ends in `-dirty`. The hard-coded `1.2.1` is gone.
- Workflow rules (`RULES.md` sections 7 and 8): `main` is the only branch, nothing is merged into it, history is never rewritten after a push, and a version never signals compatibility (clients use the `/api/ping` feature flags).

### Documentation
- `HANDOFF.md` and `HANDOFF_CLIENT.md` tell the VaultDrive session about the changed `refresh=1` behaviour, the POST accept call, the new fields, the scrub and the removal of WebDAV.

### Tests
- Pinning tests for what VaultDrive depends on: the eight `/api/ping` flags it reads, the `/api/fs/stats` fields its drive size is built from (`vault_bytes` without `.trash` and `.cache`, `trash_bytes`, `upload_available_bytes`), and the startup flags its integration tests use (`--server --no-install --password --addr --disk-reserve --dir`).

### Fixed
- `web/e2e/serve.sh` (the throwaway server of the browser tests) never actually switched to its temporary home: it created the directory but kept the caller's `HOME`, so a local `npm run test:e2e` ran the server with the real configuration and joined the real Tailscale tailnet with the real node identity next to the live service. It now exports `HOME`, the XDG folders and `TMPDIR` into the temporary directory (a fresh home has Tailscale off), and it removes that directory on exit (Playwright stops the server with SIGTERM, `gracefulShutdown`) — `exec` had made the exit trap dead code.
- The browser test "shows the properties of a file, with its checksum" asserted the old behaviour (no checksum row); it now expects the SHA-256 row and checks it against a hash of the stored bytes. It, and a `staticcheck` warning about an unused variable in the dashboard tests (`SA4006`), were what made CI fail since 2026-10-19.
- Uploads no longer discard desktop junk when `ignore_os_junk` is on (the layout refactor had lost it): `Thumbs.db`, `.DS_Store`, `._*` and the like are read and dropped, and their names are returned in `skipped`. A resumable session for such a file is not kept. Files left alone by `conflict=skip` are named in `skipped` too, as documented, and the upload answer always carries a `skipped` list.
- `GET /api/ping` announced only seven old underscored flags plus the integrity ones; the documented dashed flags had been lost in the layout refactor. It now announces every documented flag whose behaviour the server implements and tests (`token-expired-code`, `token-expiry`, `not-found-codes`, `resume-if-match`, `upload-session-idle-expiry`, `upload-session-persistent`, `cut-no-overwrite`, `dir-etag`, `list-paging`) and `auth_required`, keeps the old names, and a test pins the list against `docs/client-api.md`. `os-junk-filter` is announced only while `ignore_os_junk` is on (see below).
- Missing files answered a plain-text `404` on `/api/fs/raw`, `/files/*`, thumbnails and the video endpoints; they now answer the JSON `{"code":"not_found"}` like the rest of the API (`not-found-codes`).
- A resumable upload continued with a multipart body (what VaultDrive sends, to `/api/fs/upload/resume`) was copied into the spool as it was, so the multipart framing ended up inside the published file and the server answered `200`. The layout refactor had dropped the multipart handling the old resume code had; it only stayed hidden because no resumable session could exist until session creation was restored. The resume handler accepts a raw body or a multipart body with one `files` part again (new feature flag `resume-multipart`); a multipart body with no or several file parts answers `400 invalid_multipart`.
- `GET /api/ping` reports `version` and `commit` again (they had been lost in the layout refactor), taken from the build instead of a constant.
- Resumable uploads could not be continued: the code that created a session was lost in the layout refactor, so a multipart upload with an `Upload-ID` was treated as a plain upload and any request continuing it (`Upload-ID` + `Upload-Offset`) answered `404 upload_not_found`. A multipart request carrying an `Upload-ID` now creates the session again, keeps its spool when the connection drops, and can be continued with `Upload-Offset`.
- Resuming trusted the spool file's size alone. After a crash that size can include data that never reached the disk, so a resumed upload could be published with a damaged middle. The server now flushes the spool before it reports an offset, and after a crash cuts the spool back to its last checkpoint (or drops the session if data was lost).
- Uploads, saves and WebDAV `PUT` were acknowledged before the data was on disk, so a power cut could leave a "successful" upload empty or truncated. Data is now flushed before the file is renamed into place and the directory is flushed after it (`storage.WriteFileAtomic`, `MoveUploadIntoPlace`, WebDAV `Close`, `Copy`).
- Saving a text file through `/api/fs/content` used one fixed `<name>.tmp`, so two saves at once could interleave; it now writes a unique temp file and renames it.
- Files from the multipart upload were left with mode `0600`; they are published as `0644`.

### Added
- End-to-end upload integrity: `Upload-Length` and `X-Checksum-Sha256` (or the `upload_length` / `sha256` form fields) are verified before a file becomes visible. A resumable upload with a declared length only completes when that many bytes arrived (shorter requests answer `202` with the new offset); a wrong size or checksum answers `422 size_mismatch` / `checksum_mismatch` and deletes the session.
- `GET /api/fs/checksum?path=` returns a file's SHA-256 and records it in the `user.cloudvault.sha256` extended attribute together with the size and modification time it belongs to; `refresh=1` re-reads the file. `GET /api/fs/properties` includes `sha256` when it is recorded or the file is at most 32 MiB.
- Downloads carry `X-Checksum-Sha256` and `Repr-Digest` (RFC 9530) when the checksum is recorded, also for ranged responses.
- `/api/ping` features `upload-length`, `upload-checksum`, `download-digest`, `checksum-endpoint` and `durable-writes`.
- Upload status reports `offset` and `expected_size`; the sidecar of a long upload is checkpointed every 64 MiB.
- `HANDOFF_CLIENT.md`: instructions for the VaultDrive client on using all of the above.

### Removed
- Manual background `_web.mp4` video conversion (`/api/fs/video/optimize`, `OptimizeHUD.vue`, `optimize.ts`, and the "Optimize for Web" context menu option) removed in favor of instant on-the-fly HLS streaming that plays any video without duplicating files in user folders.
- Removed obsolete historical audit report (`docs/audit-report.md`).
- Legacy terminal dashboard completely removed in favor of the Bubble Tea dashboard:
  - Removed the legacy ANSI/Canvas engine, views, modals, and test files (`tui_app.go`, `tui_canvas.go`, `tui_dashview.go`, `tui_debugview.go`, `tui_graph.go`, `tui_modals.go`, `tui_panel.go`, `tui_term.go`, `tui_text.go`, `tui_views.go`, and legacy tests).
  - Removed the `--legacy-tui` CLI flag and `legacy_tui` configuration field.
  - Cleaned up direct external dependencies `github.com/clipperhouse/uax29/v2` and `github.com/mattn/go-runewidth`.
  - Reorganized active dashboard backend files to idiomatic names (`backend.go`, `data.go`, `series.go`, `tailscale.go`, `system_metrics.go`).

### Added
- On-the-fly HLS (`.m3u8` + MPEG-TS `.ts` segments) video streaming for universal mobile and desktop browser playback (`internal/api/hls.go`, `VideoPlayer.vue`):
  - Generates a full virtual VOD playlist upfront (`/api/fs/video/hls/index.m3u8`) from `ffprobe` duration so mobile browsers (iOS Safari native HLS and Android/desktop via bundled `hls.js`) immediately display the complete video timeline and can seek to any timestamp on the fly (`/api/fs/video/hls/segment`).
  - Multi-GPU hardware encoder detection (`internal/storage/media.go`) classifying discrete GPUs (`dGPU`) vs integrated GPUs (`iGPU`) across NVIDIA, AMD, and Intel DRM render nodes, prioritizing `dGPU → iGPU → CPU` in Automatic mode (`"auto"`).
  - Interactive `[12] Video Transcoding` setting in the Bubble Tea dashboard under **Quick Actions & Settings** (`bt_modals.go`, `bt_dashpage.go`), displaying the active encoder with `dGPU`/`iGPU` indicator in green (e.g. `[Auto - AMD iGPU]`, `[Auto - Nvidia dGPU]`) and filtering the **Manual Encoder** list to show only the GPUs actually available on the host plus `CPU`.
  - Video Transcoding health check and structured `"VIDEO"` error/warning logging in `[13] Diagnostics & Logs` (`internal/diag/diag.go`, `internal/api/hls.go`, `internal/tui/diag.go`).
  - On-the-fly embedded text subtitle extraction to WebVTT (`/api/fs/video/subtitles`) for `.mkv` and other containers.
  - Explicit Direct Play compatibility feedback in `VideoPlayer.vue`: warns in the playback mode dropdown when raw playback is unsupported for the container/codec and displays a **Direct Play Not Supported** card with one-click recovery back to **Instant Stream (HLS)** at the current timestamp.
- Direct live debug logging in dashboard mode: passing `--debug` (or aliases `--livedebug`, `--live-debug`, `--live-logs`, `--logs`) now launches the interactive terminal directly into the live activity and event log stream (`[12] Diagnostics & Logs` → `[2] Live Logs`), automatically synchronizing debug mode with the background service and enabling natural step-back navigation.
- Established `RULES.md` in repository root defining mandatory Go standard layout, domain-driven package organization prohibiting generic packages like `utils`, `%w` error wrapping, and race detector rules.
- Client Application Developer Guide (`docs/client-api.md`): comprehensive protocol and REST/WebDAV specification for client application developers (such as VaultDrive, mobile apps, and third-party integrations), covering server discovery, HMAC/Bearer authentication, directory listing pagination and caching, POSIX metadata, atomic file operations, resumable uploads, and error codes.
- Reorganized codebase into idiomatic Go standard project layout:
  - Application entrypoint in `cmd/cloudvault/main.go` embedding UI bundle in `cmd/cloudvault/ui/dist`.
  - Domain packages extracted into `internal/`: `config`, `auth`, `storage` (with `storage/junk`), `webdav`, `tailscale`, `system`, `tray`, `diag`, `api`, and `tui`.
  - Frontend Vue 3 single-page application source moved to standard `web/` directory.
  - Root `go.mod` and `go.sum` managing dependencies across the entire repository.
  - Build scripts and CI workflows updated to compile from repository root.
- Dashboard traffic visualization improvements (Bubble Tea TUI):
  - Fixed inline sparkline sample truncation bug where the most recent 85+ seconds of live traffic were cut off; sparklines now resample directly across the available cell width to show real-time live bursts.
  - Ensured braille graphs and sparklines are strictly right-aligned with the present moment at the far right and past history stretching to the left.
  - Added styled bracket boundaries (`[...]`) around inline sparklines to prevent disjointed floating glyphs during idle link periods.
  - Balanced dashboard status panel vertical height allocations and eliminated awkward single-line dead zones on medium terminal window heights.
  - Optimized ANSI escape generation for multi-row braille graphs by emitting plain spaces without redundant foreground color escape codes.
- Phase 3 performance, directory caching & hygiene enhancements:
  - Feature flags announced in `/api/ping`: `dir-etag`, `list-paging`, and conditionally `os-junk-filter` when enabled.
  - Opt-in `item_count` (`?item_count=1`) avoids subfolder `os.ReadDir` traversal during directory listings, improving directory read latency.
  - Cursor-based paged listings (`list-paging`): `?limit=N` and `?cursor=str` with stable alphabetical sort by `Name` and `X-Next-Cursor` response header. Response payload remains `[]FileInfo` for full backwards compatibility.
  - Directory listing caching (`dir-etag`): directory listing responses include a strong `ETag` computed from directory mtime, query string, and child metadata; returns 304 `Not Modified` on matching `If-None-Match`.
  - Directory entry tags: directory items in `FileInfo` responses carry `dir_etag` (`"dir-%x-%d"`), allowing clients to detect subfolder changes without recursive scanning.
  - Server-side OS metadata junk filtering (`os-junk-filter`): when enabled via config (`ignore_os_junk: true`) or CLI flag (`-ignore-os-junk`), ignores `Thumbs.db`, `ehthumbs.db`, `.DS_Store`, `._*`, `$RECYCLE.BIN`, `.~lock.*`, `.Spotlight-V100`, `.Trashes`, `.fseventsd` from directory listings, search, WebDAV, and stats; upload parts matching OS junk are discarded and reported in `"skipped": [...]`.
- Phase 2 write integrity & resumable upload enhancements:
  - Feature flags announced in `/api/ping`: `resume-if-match`, `upload-session-idle-expiry`, `upload-session-persistent`, `cut-no-overwrite`.
  - Resumable upload resilience: `Upload-ID` validation regex (`[A-Za-z0-9_-]{1,64}`), destination directory required at session start, and atomic single-writer concurrency lock (409 `upload_in_progress`).
  - Persistent upload sessions via sidecars (`<upload_id>.meta.json`) in spool cache, supporting server restart recovery, 24-hour inactivity idle expiry, and preservation of timestamps across resume requests.
  - Double `If-Match` validation on upload resume: checked at start of resume (fail-fast) and before final commit; mismatch returns 412 `etag_mismatch` and cleans spool.
  - Collision protection on `/api/fs/cut`: moves to existing destinations return 409 `destination_exists` unless `"overwrite": true` is provided. Batch moves return detailed per-path results (`moved` and `failed`).
  - `If-Match` validation support extended to `/api/fs/rename`, `/api/fs/copy`, and `/api/fs/content`.
- Discovery & build metadata in `/api/ping`: reports `commit` and granular `features` array (`token-expired-code`, `token-expiry`, `not-found-codes`), and stamped via `-ldflags` during build.
- Distinct `token_expired` (401) response code for expired HMAC session tokens; expired tokens no longer count toward the failed sign-in rate limiter. Identical invalid session token bursts are counted at most once per minute.
- `expires_at` (Unix ms) timestamp returned in `POST /api/login` and `GET /api/session` responses.
- Structured filesystem error mapping (`writeFSError`): returns 404 with code `not_found` and 403 with code `permission_denied` across `/api/fs/list`, `/api/fs/trash`, `/api/fs/raw`, and `/api/fs/cut`.
- WebDAV is back at `/dav/`, so CloudVault can be mounted as a drive again:
  by VaultDrive for Windows (rclone + WinFsp) and by any WebDAV client,
  including Windows "Map network drive" and macOS Finder. It takes the
  **master password** -- as HTTP Basic with any user name, or in the headers
  the JSON API already accepts (`Authorization: Bearer`, `X-CloudVault-Token`,
  `X-API-Key`). The drive app passwords removed with it are *not* back: there
  is one credential. Failed sign-ins count against the same per-IP limit as
  `/api/login`, with no exemption for the server's own machine, and a browser
  session cookie is deliberately not enough. Everything else is as it was:
  the path sandbox, `.trash` and `.cache` hidden, `DELETE` into the CloudVault
  trash, `PUT` bounded by `max_upload_mb` and the free-space reserve, and
  `X-OC-Mtime` to keep modification times.
- `/dav/` answers the space properties from RFC 4331
  (`quota-used-bytes`, `quota-available-bytes`), so a mounted drive shows its
  real size, used space and free space. Without them rclone reports a
  placeholder petabyte. Used is the storage folder's own size and free is what
  an upload may still use, the same numbers `/api/fs/stats` gives; the
  measurement is cached for a minute so opening a folder does not walk the
  whole vault.
- Browser tests for the web interface: Playwright drives the built binary at a
  PC, an Android and an iPhone viewport (`cd frontend && npm run test:e2e`),
  covering sign-in, browsing, search, sorting, both view modes, selection,
  copy/cut/paste, rename, trash and restore, uploads with conflict handling,
  every preview type, the text editor and the responsive layout. The test
  server runs with its own temporary HOME and storage. The component and store
  tests (`npm test`) were extended to drive the same components at a phone and
  a desktop width with real mouse and touch events.
- The picture viewer can be pinched to zoom and dragged to pan on a phone,
  double-tap toggles between fit and 2x, the zoom level is shown and can be
  reset, and Ctrl+wheel or +/-/0 zoom on a PC. A zoomed picture could not be
  moved before, so most of it stayed off-screen.
- The phone action sheet for a folder now offers the same entries as the PC
  menu: Upload Folder, New File, Select All and Refresh.
- Copying the Tailscale address or a checksum falls back to the older clipboard
  method, so it also works over plain HTTP on the LAN, where the browser
  clipboard API does not exist. A message says so if copying is impossible.
- Closing the text editor with unsaved changes now asks first.
- Trashing a whole selection asks for confirmation, like trashing one file,
  and reports how many were moved and which could not be.

### Fixed
- Double-clicking (or double-tapping) a file opened it **twice**: previews
  opened twice and files without a preview were downloaded twice.
- A single tap right after closing a dialog or a menu could open a file by
  itself, because browsers keep counting clicks across elements and the app
  trusted that counter.
- The phone action sheet closed again the instant the list glided on under it,
  or when the row had to be scrolled into view first.
- "Open Folder" in a folder's menu showed "No Preview Available" instead of
  opening the folder.
- The text editor kept listening for Ctrl+S after it was closed and saved a
  file nobody had open any more.
- Typing in the search box started a full server search per keystroke, and a
  slow answer for an earlier query could replace the newer results.
- The upload window covered the selection toolbar and the last rows of the
  file list on a phone; both now stay reachable.
- The closed navigation drawer on a phone stayed reachable with Tab and was
  read out by screen readers; Escape now closes it as well.
- The phone search bar did not always get the keyboard when opened, and sat
  under the status bar on notched screens.
- A context menu opened near the bottom of the window was cut off; it now
  measures itself and stays inside the screen.
- The drag-and-drop overlay flickered while dragging over the file list and
  appeared for dragged text and links, not just files.
- The breadcrumb strip showed a scrollbar on phones (the class that hides it
  was never defined).
- The upload conflict prompt is now a proper modal dialog: the keyboard stays
  inside it and it cannot be dismissed without answering.
- A video no longer overflows the player on a short phone screen.
- Resumable upload spool management: `POST /api/fs/upload` supports `Upload-ID`
  and `Upload-Offset` headers. Dropped uploads preserve partial spools in
  `<root>/.cache/uploads` with a 10-minute grace period. Probe endpoint
  `GET /api/fs/upload/status?upload_id=<id>` (and `HEAD /api/fs/upload`) returns
  current `received_bytes` and `Upload-Offset`. Reconnecting with `Upload-Offset`
  appends remaining bytes directly to the spool file.
- Explicit upload abort endpoint: `DELETE /api/fs/upload?upload_id=<id>` (and
  `POST /api/fs/upload/abort`) immediately discards the active session and deletes
  the temporary spool file from `<root>/.cache/uploads`.
- Background stale upload spool reaper: runs every 5 minutes and purges orphaned
  files in `<root>/.cache/uploads` older than 30 minutes.
- Download stream resilience: verified `Accept-Ranges: bytes` and `ETag` on
  `handleRawFile`, and enabled 15-second TCP Keep-Alive on local and Tailscale listeners.
- `If-Match` now works on the write endpoints too (`/api/fs/upload`,
  `/api/fs/cut`, `/api/fs/trash`), not only on `/api/fs/raw`: a tag that no
  longer matches answers `412` with the code `etag_mismatch` and changes
  nothing, so a drive paste cannot overwrite an edit made in the web UI
  meanwhile. Upload and move answer the new `ETag` as a header and as `etag`
  in the JSON (`etags` maps every uploaded name to its tag), so a client does
  not have to re-list after a write.
- New `POST /api/fs/touch` sets an item's modification time on its own
  (`path`, `mtime_ms`, optional `atime_ms`) and answers the new `ETag`.
  Uploads could already carry `mtimes`, but `cp -p` and file managers set the
  time after closing the file, so copies used to keep the upload time.
- `/api/fs/trash` accepts `"permanent": true`, which deletes the item instead
  of moving it to `.trash`, so the space is free right away instead of after
  the 30-day purge.
- `/api/fs/stats` reports `trash_bytes` next to `trash_count`: the total size
  the trash manifests recorded, i.e. what emptying the trash would free.
- `max_upload_mb: 0` now really means unlimited: the only bound is the free
  disk space, minus the space kept for the system. Dashboard `[10] Max Upload
  Size` accepts `0`, as does `--max-upload 0`. Before, `0` rejected every upload on `/api/fs/upload`
  although it was documented as unlimited.
- New `disk_reserve_mb` setting (default `10240`, i.e. 10 GB): uploads never
  use the last 10 GB of the storage disk, so a full disk cannot take the
  system down. The reserve applies with or without a configured upload limit, and it is re-checked while a file is
  written, not only from `Content-Length`.
- `/api/fs/stats` reports `disk_reserve_bytes`, `upload_available_bytes`
  (free space minus the reserve) and `max_upload_bytes` (the largest upload
  accepted right now). `disk_free_bytes` is unchanged: the plain statfs value.
- The web app checks a file against `max_upload_bytes` before uploading it, so
  a file that cannot be stored fails at once with a clear message instead of
  after a long transfer, and warns when a whole selection does not fit.

### Changed
- The terminal dashboard is rewritten on [Bubble Tea](https://github.com/charmbracelet/bubbletea)
  v2 (with lipgloss v2 and bubbles v2) and is what `cloudvault` opens with no
  flags. It keeps the same `btop`-style look, the same panels and the same
  numbered entries, and gains a visible cursor: `↑`/`↓` or `j`/`k` move the
  highlighted row, `Enter` opens it, `Tab` switches between the two lists, and
  typing a number moves the highlight to that entry (`1` then `0` for `[10]`,
  `9` twice for `[99]`) rather than guessing after 350 ms whether a second
  digit is coming. The mouse is never captured, so it stays
  the terminal's: text can be selected out of any page by dragging, as in any
  other program. The wheel and two-finger gestures still scroll the live logs,
  the active streams and the report viewers, because the dashboard turns on
  the terminal's alternate scroll (wheel notches arrive as arrow keys) while
  it is open and restores it on exit. Live Logs opens on the newest line and
  follows it, scrolling up for older entries (`End` returns to live, `Home`
  goes to the oldest), holds the lines being read still while new ones arrive,
  and wraps a line too long for the window instead of cutting it off. Menus show one entry per row when the window allows it, so a state badge is
  no longer truncated, and they scroll around the highlight instead of hiding
  entries on a small terminal. Everything else is unchanged: the same six
  pages, the same pop-ups, the same `Ctrl+Q` stop-and-exit, the same `[99]`
  uninstall, and the sudo prompt and `[l]` journal viewer are still the only
  two things that take the terminal.
- The previous dashboard is still in the binary and still maintained for now:
  `cloudvault --legacy-tui` opens it once, and `"legacy_tui": true` in
  `~/.config/couldvault-config.json` opens it every time.
- Dashboard `[10] Max Upload Size` now restarts the server itself after saving
  a new limit, so the limit applies right away instead of only after `[8]
  Restart Server`. The restart needs sudo and is skipped when the server is
  not running (it reads the limit at startup) and when the value did not
  change, so uploads in flight are not dropped for nothing.
- Uploads stream straight to disk instead of being buffered in memory and in
  the system temp folder first, so a large upload needs no more free space
  than its own size (and no RAM beyond a buffer). Parts are spooled inside
  `<storage>/.cache/uploads` and renamed into place when the request
  completes, so the destination no longer depends on the order a client sends
  the form fields in.
- An upload that is refused for lack of space answers 507 with
  `{"code":"insufficient_storage"}`; 413 now means only that
  the configured `max_upload_mb` was exceeded.
- New installs keep their files in `~/VaultStorage` instead of `~/cloudvault`.
  An existing `~/cloudvault` that really holds a storage (it has the `.trash`
  folder the server creates) is still used, so upgrading never makes files seem
  to vanish; a plain `~/cloudvault` clone is not mistaken for one. The folder
  is deliberately named differently from VaultDrive's `~/VaultDrive` mount
  point, so the drive cannot mount on top of the server's own storage when both
  run on one computer.

### Fixed
- An upload whose file part is not named `files` (for example `files[]`) now
  answers `400` instead of `200` with `"uploaded": null`, which read as
  success and hid client bugs. A request that stores nothing because of
  `conflict=skip` still answers `200` with an empty `uploaded` list.
- `/api/fs/stats` no longer counts leftover `.cv-upload-*` temp files in
  `vault_bytes` and `file_count`. Listings hide them, so they showed up as
  bytes and files that no client could see or delete.
- Uploads (`POST /api/fs/upload`) are atomic: each file is written to a
  temporary `.cv-upload-*` file in the destination directory and renamed into
  place, so an interrupted upload never appears in `/api/fs/list` and leaves
  nothing partial behind (the temp file is removed on failure, and an existing
  file being overwritten stays intact until the new one is complete). A write
  that fails because the disk is full now answers 507 with
  `{"code":"insufficient_storage"}` instead of a generic 500, so drive clients
  can map it to `ENOSPC`.
- Diagnostics: a server started with `--password` is no longer reported as
  having no master password. `/api/system/health` and the doctor report now
  check the password the server actually runs with, instead of only the one
  saved in the config file, so the health status is no longer `CRITICAL` and
  the doctor's self-probe can authenticate.
- Go 1.27.2 and `golang.org/x/net` v0.61.0 pick up the `net/http`,
  `crypto/tls`, `mime/multipart` and `os` security fixes reported by
  govulncheck (HTTP/2 memory exhaustion among them).
- Raw files (`/files/…`, `/api/fs/raw`) send an `ETag` (`"<size>-<mtime-ns>"`),
  so a resumed download with `If-Match` gets 412 when the file changed and
  `If-Range` gets the whole new file instead of mixing two versions.
  `/api/fs/list` and `/api/fs/properties` return the same value as `etag`.
- The HTTP server has `ReadHeaderTimeout` 10 s and `IdleTimeout` 120 s (no
  read/write timeouts, so long uploads and video streams are not cut).
- SIGTERM / Ctrl+C shut the server down gracefully: running requests get up
  to 5 s to finish, then the embedded Tailscale node stops.

### Removed
- WebDAV (`/dav/`) and app passwords are gone, with the dashboard's
  `[7] Drive App Passwords`. The endpoint only ever accepted an app password
  created in that menu, and no client used it: VaultDrive and the web app sign
  in through `POST /api/login` with the master password. `/dav/` is no longer
  a route, so `PROPFIND` and the other WebDAV methods answer 405, and the
  `app_passwords` key is dropped from the config file the next time it is
  saved.
- Because setup step `[7]` is gone, the Quick Actions moved up a number:
  `[7]` Open Web App, `[8]` Restart Server, `[9]` Stop Server, `[10]` Max
  Upload Size, `[11]` Keep Deleted Files, `[12]` Diagnostics & Logs,
  `[13]` Reset All Settings, `[99]` Uninstall. The setup steps are `[1]`-`[6]`
  and the letter keys (o, r, x, d, t, s, l, q) are unchanged.

### Added
- Dashboard: a **First-Time Setup** list above the quick actions, with the
  setup steps in order ([1] password, [2] storage folder, [3] start the
  server, [4] start at boot, [5] local network, [6] Tailscale, [7] drive app
  passwords). Each step shows a live indicator: green ✓ set, red ✗ needs to
  be set, red ⚠ set but wrong (old password still in use, folder not
  writable, server not responding, firewall blocks the port, HTTPS not
  active), grey ○ optional; the title counts the finished steps.

### Changed
- Dashboard menus reorganised with clearer names and no option listed twice:
  Quick Actions & Settings is now [8] Open Web App, [9] Restart Server,
  [10] Stop Server, [11] Max Upload Size, [12] Keep Deleted Files,
  [13] Diagnostics & Logs, [14] Reset All Settings, [99] Uninstall. The
  separate Tailscale on/off and HTTPS toggles and the duplicate Start/Stop
  entries were removed from the main menu (they live in [6] Remote Access);
  Reset All Settings moved from the Tailscale menu to [14]. The Tailscale
  menu is now [1] on/off, [2] log in, [3] auth key, [4] device name,
  [5] HTTPS, [6] forget this device. Letter keys (s, x, r, o, d, t, l, q)
  are unchanged.
- The dashboard runs on VaultDrive's TUI engine (canvas frames with pop-up
  overlays, a Backend interface): every former text prompt is now a pop-up
  over the live view; [4], [7] and [14] are sub-views with their own menus.
  Only the sudo password prompt and following the journal leave the screen.
- [7] Port Configuration shows the firewall (ufw) state of the port and can
  allow it from the home network or block it (sudo).
- Default listen address is `0.0.0.0:8080` (reachable from the local network);
  `[1] Start` and `[14] Drive Access` show the local-network addresses.
- `GET /api/ping`: public identity check (`app`, `version`, `auth_required` only).
- 401 errors carry `code` `no_password` / `bad_password`; 429 carries
  `rate_limited` and `Retry-After`.
- Ctrl+Q in the dashboard stops the CloudVault service and the tray and exits,
  after a warning and confirmation; startup at boot is unchanged and the next
  dashboard launch starts both again.
- Self-repair at every dashboard launch: the service and tray run a fixed
  installed copy (`~/.local/lib/cloudvault/cloudvault`); a moved or deleted
  project folder, a failed/start-limit state and broken command links are fixed.
- Tailscale [4] shows the login method (auth key, QR code / web link, or link
  opened from the dashboard).
- Tailscale login with a QR code or web link (dashboard → [4] → [1]); no auth
  key needed. Re-login warns before overwriting an existing login.
- Reset All Settings (dashboard → [4] → [7]): deletes the config and the
  Tailscale identity, keeps stored files; the server locks until set up again.
- Tailscale hostnames always start with `cloudvault` (VaultDrive detection);
  old configs are migrated at startup.
- Web UI uses the CloudVault colour palette (`frontend/src/assets/palette.css`).
- Notifications for every action, loading/error/empty states, session-expiry
  redirect, folder in the URL (refresh, Back and links work), keyboard access,
  accessible dialogs; 0 axe-core WCAG 2.1 AA violations.
- `GET /api/session` lightweight session check.
- Lint, type-check, unit tests and a bundle leak check for the frontend; CI.

### Fixed
- Launching a newer build from another home folder no longer rewrites or
  restarts a service that belongs to a different home.
- Security: wrong passwords sent in API headers (`Bearer`, `X-CloudVault-Token`,
  `X-API-Key`) were never throttled, allowing the master password to be
  brute-forced through the API. They now share /api/login's per-IP limit.
- No built-in master password: first-time setup requires a new one before
  the server serves files.
- Failed config saves in the dashboard are reported instead of ignored.
- The service broke when the project folder was renamed (ExecStart pointed
  into it); [1] Start reported success even when systemd failed.
- An auth-key login was shown as "Not logged in" by an older running service.
- Tests run in a temporary HOME and can no longer touch the real ~/.config.
- Text/Markdown/CSV previews and the editor showed empty files.
- Health/diagnostics described the config file instead of the running server.
- Archive downloads of files with commas in their names.

### Changed
- The master password has no minimum length any more (it only cannot be
  empty); first-time setup, [3] and the pop-up after Reset All accept any length.
- Repository reorganised into `backend/`, `frontend/`, `scripts/` and `docs/`;
  the compiled web UI is no longer committed (`scripts/build.sh` builds it).
- Terminal dashboard rendering rebuilt: flicker-free full-frame drawing,
  responsive layouts, fixed-window traffic graphs.

### Security
- Fixed CSRF file deletion via GET, stored XSS via uploaded HTML/SVG and via
  Markdown, remote access to diagnostics/Tailscale control, host-path leaks in
  errors, symlink escape for new files. See `SECURITY.md`.

### Removed
- Personal archives, an AI prompt scratch file and an obsolete git setup script.
