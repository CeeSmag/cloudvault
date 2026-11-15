# Plan: a permanent ID for every file and folder

Written 2026-10-27. Nothing here is built. Rule for this plan: **the files on disk stay the truth; the ID
travels with the file; the database is only an index that can always be rebuilt from the disk.**

## Why

Today every item is known only by its path. A path changes whenever the item or any folder above it is
renamed or moved, so everything that refers to an item by path breaks or needs rewriting:

- The client's offline queue says "rename `A/B/x` to `A/B/y`". If `A` was renamed on the server meanwhile,
  the queued change fails or lands in the wrong place. With an ID it is "rename item 42 to `y`", which works
  wherever item 42 now is.
- A folder rename is one `rename` event, and the client has to rewrite every path below it (cache, open files,
  upload journals, queued changes). With IDs only one row changes: the children point at the folder's ID,
  not at its path.
- The client's read cache is keyed by path + ETag, so a renamed file is downloaded again.
- A rename made on the server machine itself (outside the API) is found by the rescan as a `remove` plus an
  `add`: the client drops the item and its cache and sees a new one. With the ID on the file, the rescan can
  report it as a rename.
- A feed `reset` makes the client list everything again, because it cannot tell which of its items still
  exist. With IDs and a record of what changed, the server can answer "what changed since N" from the index.

## What pCloud does (checked in github.com/pCloud/pclsync, commit 31c17fa)

- **Every folder and file has a numeric ID.** The client database mirrors them: `folder(id, parentfolderid,
  name, …)` and `file(id, parentfolderid, name, size, hash, …)` (`pdatabase.h`). The root folder is ID 0
  (`pfs.c`: `… FROM folder f … WHERE f.id=0`).
- **A rename or move keeps the ID.** It arrives as one `modifyfolder` / `modifyfile` event carrying the same ID
  with the new `parentfolderid` and `name`, applied as one row update (`pdiff.c`, `process_modifyfolder`:
  `UPDATE folder SET parentfolderid=?, …, name=? WHERE id=?`). Nothing below the folder is touched.
- **A change of content keeps the file's ID; only its `hash` changes** (`process_modifyfile` updates `size`,
  `hash`). Item identity and content identity are separate.
- **The read cache is keyed by content, not by name**: `pagecache(hash, pageid)` with a unique index on the
  pair (`pdatabase.h`). A renamed or moved file keeps its cached pages.
- **Commands address items by ID**: `renamefile` / `renamefolder` (`fileid` or `folderid`, `tofolderid`,
  `toname`), `deletefile fileid`, `deletefolder folderid`, `createfolderifnotexists folderid name`
  (`pfsupload.c`).
- **Items the client made that the server does not have yet get a temporary negative ID**; changes inside them
  wait on the change that creates them (`fstaskdepend`), and the real ID replaces the temporary one when the
  server answers (`psync_fstask_folder_created`). That is the client side; this plan gives the server what it
  needs for it.
- **The change stream has one position (`diffid`)** that the client saves and resumes from.

pCloud's server keeps its tree in a database, because its storage is not a folder anyone sees. CloudVault's
storage is a real folder that can also be changed on the machine itself (the rescan exists for that), so this
plan keeps the folder as the truth and adds IDs to it without moving the tree into a database.

## The design in eight rules

1. **Every item has an ID that never changes and is never reused.** It is an opaque string: 13 lowercase
   base32 characters from 64 random bits (JSON numbers above 2^53 break the web UI, and random IDs need no
   counter that a crash could roll back). Files and folders share one ID space. The storage root has an ID
   too. Clients must treat IDs as opaque.
2. **The ID is stored on the item itself**, in the extended attribute `user.cloudvault.id` (next to
   `user.cloudvault.sha256`, which already works this way). An xattr belongs to the inode, so `rename(2)`
   keeps it, including a `mv` on the server machine that the API never sees.
3. **The ID is on disk before the item is visible under its final name.** An upload spool, a
   `WriteFileAtomic` temp file and a copy's temp file get their ID before the rename that publishes them; a
   new folder gets it right after `mkdir`, before the parent folder is fsynced and the answer is sent. A
   crash in between leaves at worst an item with no ID, which gets one at the next start. The client never
   saw it, so nothing breaks.
4. **What keeps the ID and what gets a new one:**

   | Operation | ID |
   |---|---|
   | rename, cut/move (also across file systems: `copyThenRemove` must carry the xattr) | kept |
   | upload over an existing file, `content` save, `touch` | the old file's ID is **carried** to the new inode |
   | copy | **new** IDs for the copy and everything inside it (the copy must not carry xattrs) |
   | move/copy with `overwrite` | the replaced item goes to the trash **with its own ID**; the item now at the name has the ID of what was moved (move) or a new one (copy) |
   | trash | kept (the item is in the trash) |
   | restore | kept, also when restored under another name |
   | delete permanently, purge, empty trash | the ID is retired, never handed out again |

5. **The database is an index, never the truth.** `<root>/.cache/index/items.db`, SQLite through
   `modernc.org/sqlite` (pure Go, so `CGO_ENABLED=0` builds keep working, including the Linux binary the
   client's tests build). It lives in the storage folder, so the IDs move with the vault, and `.cache` is
   already hidden from listings and the journal. WAL mode with `synchronous=NORMAL` is enough: anything it
   loses in a crash is found again on disk. On btrfs, create the `index` folder with `chattr +C` (no
   copy-on-write) to keep the database from fragmenting.
6. **The index is checked against the disk at start.** It records the vault ID and whether the last
   shutdown was clean. With a missing, damaged or foreign database (vault ID differs), or after an unclean
   shutdown, the server walks the storage folder (one `lstat` and one `getxattr` per item), gives an ID to
   every item that has none, and rebuilds or corrects the rows. Paths keep working during the walk; a
   lookup by ID that the index cannot answer yet gets `503 index_rebuilding` with `Retry-After`.
7. **Duplicates are settled the same way every time.** An ID found on two live inodes (`cp -a` on the
   server, a restored backup) stays with the inode the index already knows; the other one gets a new ID and
   a log line. Hard links share one inode and therefore one xattr: the second name gets an ID kept only in
   the index (rare inside a vault; said in the docs).
8. **A file system without user xattrs still works.** If `setxattr` fails with `ENOTSUP`, the server logs it
   once, keeps IDs in the index only, and uses `(dev, inode)` to follow renames it did not make. IDs then
   last as long as the database does, and `/api/ping` says so (rule in "API").

## The index

```sql
CREATE TABLE meta  (key TEXT PRIMARY KEY, value TEXT);  -- schema, vault_id, clean_shutdown, journal epoch/seq applied
CREATE TABLE items (
  id          TEXT PRIMARY KEY,
  parent_id   TEXT,                 -- NULL for the root
  name        TEXT NOT NULL,        -- exactly as on disk (the server is case-sensitive)
  is_dir      INTEGER NOT NULL,
  size        INTEGER, mtime_ns INTEGER,
  dev         INTEGER, ino INTEGER, -- hints: follow outside renames, rule 8
  state       INTEGER NOT NULL,     -- 0 live, 1 in trash, 2 gone
  trash_id    TEXT,                 -- state 1: the trash item holding it
  changed_seq INTEGER,              -- journal seq of its last change
  gone_at     INTEGER               -- state 2: kept 30 days, then removed
);
CREATE UNIQUE INDEX items_name  ON items(parent_id, name) WHERE state = 0;
CREATE INDEX        items_inode ON items(dev, ino);
CREATE INDEX        items_seq   ON items(changed_seq);
```

- The path of an ID is found by following `parent_id` up to the root. **No path is stored**, so a folder
  rename updates one row, as in pCloud.
- The rows are written under the namespace lock (`nsMu`), right after the disk change succeeds and before the
  journal event is recorded, so an event never names an ID the index does not have.
- A listing takes its IDs from the index (`WHERE parent_id = ? AND state = 0`, one query per folder), not
  from a `getxattr` per entry; a name the index does not know is read from its xattr and added.

## API (all additive; older clients see nothing new)

- `/api/ping` gains `vault_id` and the features `item-ids` (IDs in answers and events), `item-ids-durable`
  (xattrs work, rule 8), `ops-by-id`, and later `feed-catchup`.
- Every item in an answer gains `id` and `parent_id`: `list`, `properties`, `tree`, `stat`, `search`, the
  `mkdir` / `new` answers, `upload` (`"ids": {name: id}` next to `"etags"`), `rename` / `cut` / `copy`
  (the moved or new item), the trash item (`item_id`), and `restore` (`restored_id`).
- **Feed events gain `id` and `parent_id`**; a `rename` also gains `from_parent_id`. A rename of a folder
  stays one event.
- **Addressing by ID (`ops-by-id`)**: wherever a route takes `path`, it also takes `id`; wherever it takes a
  destination, it also takes `dest_parent_id` + `name` (or `parent_id` + `name` for `mkdir`, `new`, `upload`).
  The ID is turned into a path under the namespace lock, so it cannot race with a rename. An unknown ID is
  `404 {"code":"not_found"}`; an ID in the trash is `404 {"code":"in_trash"}`. `batch` ops take the same
  fields. `If-Match`, `If-Dir-Seq` and `Idempotency-Key` work as before.
- `GET /api/fs/properties?id=` answers the item with its current `path`.

## Build order (each step committed and tested alone)

1. **The index package** (`internal/storage/itemindex`): open, schema, vault ID, ID generation, xattr
   helpers, the start-up walk, damaged or foreign database rebuilt, duplicates (rule 7), the no-xattr
   fallback. Tests: rebuild from a folder made outside the server; the database deleted, truncated or taken
   from another vault; `cp -a` duplicates; a crash between `mkdir` and `setxattr`.
2. **Every write path assigns, keeps or carries the ID** (rule 4): `Mkdir`, `mkdirAll`, `CreateFile`,
   `WriteFile` / `WriteFileAtomic`, `MoveUploadIntoPlace` (both the rename and the cross-file-system copy),
   resumed uploads, `Rename`, `Cut` / `moveOne` / `CutMultiple`, `moveReplacing` / `moveNew` /
   `copyThenRemove`, `Copy` / `copyTree` / `CopyMultiple` / `commitCopy`, `MoveToTrash` / `putInTrash`,
   `RestoreTrash`, `restoreReplaced`, `RemovePermanently` / `ReapDeleting`, `DeletePermanentlyFromTrash`,
   `EmptyTrash`, `PurgeExpiredTrash`. Tests: an ID survives rename, move into another folder, folder rename
   (the children's IDs too), overwrite upload, `content` save, `touch`, trash + restore; a copy has new IDs
   all the way down; a retired ID is never answered again.
3. **IDs in answers and events** (feature `item-ids`, `vault_id`): `FileInfo`, `TrashItem`, `ChangeEvent`,
   the answers listed above. Update `docs/client-api.md`, `CHANGELOG.md`, and the Contract section of
   `HANDOFF.md` **in both repos**.
4. **The rescan uses IDs**: an item gone from one place whose ID (or inode, rule 8) shows up in another is a
   `rename` event with the same ID; a file put in from outside gets an ID (`setxattr` changes the ctime, not
   the mtime, so its ETag does not change). Tests: `mv` of a file and of a folder on the server machine gives
   one `rename` each; `cp -a` gives an `add` with a new ID.
5. **Addressing by ID** (feature `ops-by-id`), single routes and `batch`. Tests: a rename by ID after the
   parent was renamed; a move by ID into a folder given by ID; races with a concurrent rename; IDs in the
   trash.
6. **Optional, later: catching up from the index** (feature `feed-catchup`). When `since` is older than the
   50,000 events kept but the epoch is the same, answer from `items` (`changed_seq > since`, live and gone
   rows) instead of `reset`. The client then fixes only what changed, by ID, instead of listing everything.

Estimated size: about 900 lines of code (half of it the index package) and twice that in tests.

## Risks, plainly

| # | Risk | What limits it |
|---|---|---|
| 1 | **Two places hold the ID** (xattr and index). | The xattr wins; the index is rebuilt from the disk whenever it is in doubt (rule 6). |
| 2 | **Tools that drop xattrs** (`rsync` without `-X`, copying the vault to another disk, some backups) give every item a new ID. | Clients see removes and adds, as today. If the index went too, the vault ID changes and clients start over cleanly. Documented in the README. |
| 3 | **A slower write path**: one `setxattr` and one index row per change. | Both are sub-millisecond next to the fsyncs every change already does. Listings read IDs from the index, one query per folder. |
| 4 | **The start-up walk after a crash** on a large vault. | Paths work during it (only lookups by ID wait). It is one `lstat` and one `getxattr` per item: seconds for 100,000 items on an SSD. Today's vault has 172. |
| 5 | **A new dependency** (`modernc.org/sqlite`, a few MB in the binary). | Pure Go: no C compiler, cross-builds unchanged. |
| 6 | **Hard links and file systems without xattrs** (rules 7, 8). | IDs kept in the index only; said in `/api/ping` and the docs. |

## Left out on purpose

- **Moving the tree into the database** (pCloud's server model): the folder on disk stays the truth, so the
  vault keeps working and stays readable with the database deleted.
- **Moving the journal or the idempotency store into SQLite**: both work and are tested; there is nothing to
  gain now.
- **Content hashes as cache keys**: the client can key its cache by `id` + ETag, which already survives
  renames. A content hash (pCloud's `hash`) would also share cached pages between copies; add it only if
  that is ever needed.
- **File revisions** (pCloud's `filerevision`): an overwrite replaces the content, as today.

## What the client does with it (its own plan, later)

Key the folder cache, open files, upload journals, the offline queue and the read cache by ID; queue offline
changes by ID; give items made offline a temporary local ID that the server's ID replaces once it answers
(pCloud's negative IDs); and resume the feed with `feed-catchup` instead of listing everything again.

## Status

Updated after each build step (2026-10-27).

### Step 1: the index package (done)

`internal/storage/itemindex` (not wired into the server yet): open, schema, vault ID, ID generation, xattr
helpers, the start-up walk (`Reconcile`), a cheap trash-only walk (`ReconcileTrash`), the damaged / foreign /
unclean / no-xattr handling. `modernc.org/sqlite` v1.61.0; the tests also pass with `CGO_ENABLED=0`.

What the code made different from the text above (all additive, none bends a rule):

- **The vault ID is also an xattr on the storage root** (`user.cloudvault.vault`). That is what makes a database
  "foreign" (its `vault_id` differs from the one on the folder) and what lets a deleted database come back with
  the same vault ID. If both the xattr and the database are lost the vault ID is new, as risk 2 says.
- **A trashed tree is one row in state 1; the rows below it stay state 0** and are "in the trash" through their
  parent chain (`Chain`). Trashing and restoring a folder therefore changes one row, like a rename. Retiring a
  tree (delete from the trash) retires the rows below it in one recursive statement.
- **State 3, "lost"**: a row whose name was taken by another item through a change made outside the API. It is
  not answered, comes back if its ID is found on disk again, and is removed after 30 days like a retired row.
  (Without it, `mv a c; mv b a` made on the server machine would retire an ID that still exists.)
- **Symbolic links and special files get no ID** (an xattr cannot be put on a link). Hard links: the second and
  later names get an ID that lives in the index only (rule 7).
- **The walk takes a lock hook per batch of 256 entries** (the storage passes `nsMu`), so a rename through the
  API cannot interleave with the tagging. A `seen` column carries the walk generation, so rows the walk did not
  meet are retired at the end and rows written by API calls during the walk are not.
- **Duplicates:** the walk remembers the inode the index had recorded for an ID *before* it rewrites the row,
  because the first inode met overwrites the row. The earlier one is given a new ID (and its children are
  re-parented) when the later one is the known owner.
- **Cheap trash check at every start** (`ReconcileTrash`): the dashboard can empty the trash while the server is
  off, which a clean shutdown flag would not show.
- Read-only files (mode 0444) cannot take a user xattr as the owner; the helper makes them writable for the
  moment of the `setxattr`.

### Step 2: every write path assigns, keeps or carries the ID (done)

`internal/storage/itemids.go` holds the hooks; each write path calls them in the same two steps: the ID is read
(or given) **before** the change (`idBefore`, `idxTagFresh`), the row is written **after** the disk change
succeeded and under `nsMu` (`idxPlaceAs`, `idxTrashed`, `idxRetire*`). `Storage.OpenIndex` / `CloseIndex` /
`WaitIndex` / `ItemIDAt` turn it on; **the server (`runServer`) does not open the index yet, that comes with
step 3**, so nothing in production writes an ID until then. Without `OpenIndex` every hook is a no-op (the
dashboard's second `Storage` stays that way).

Covered: `Mkdir` / `mkdirAll` / `EnsureDir`, `CreateFile`, `WriteFile`, `MoveUploadIntoPlace` (rename and
cross-file-system copy; resumed uploads end there too), `Rename`, `Cut` / `moveOne` / `CutMultiple`,
`moveReplacing` / `moveNew` / `copyThenRemove`, `Copy` / `copyTree` / `CopyMultiple` / `commitCopy`,
`MoveToTrash` / `putInTrash`, `RestoreTrash`, `restoreReplaced`, `RemovePermanently` / `ReapDeleting`,
`DeletePermanentlyFromTrash`, `EmptyTrash`, `PurgeExpiredTrash`. `SetTimes` (touch) changes the same inode, so
the ID stays. A new test (`TestItemIDs_EveryMutationPathHandlesIDsOrIsListed`) fails for any future function
that changes the storage folder without handling IDs, like the journal test does for events. Grep found no other
creator/renamer/deleter of items (the API only writes spool, thumbnail, HLS and idempotency files below `.cache`).

What the real code made different or added:

- **`CreateFile` no longer creates the final name directly.** It writes a hidden temp file, tags it, and
  publishes it with `renameNoReplace` (still exclusive), so the file is never visible without content or ID.
- **The ID is flushed with the data.** The tag is set before the temp/spool/copy is fsynced (`writeTemp` takes a
  `tag` callback; copies tag each file as `copyTree` creates it; the upload spool is tagged before `SyncFile`).
  New folders are fsynced after tagging (with IDs on). Otherwise an xattr set after the fsync could be lost in
  a power cut after the client had been told the ID.
- **Carrying across a race:** `WriteFile` and uploads read the old file's ID before the unlocked data write and
  check it again under `nsMu` right before the rename (re-tag and re-sync only if it changed).
- **A copy tags its tree as it is made** and reads the IDs back (`idxReadTree`) to write the rows once the
  copy is published; `copyTree` has a mode: `idsFresh` (copy) or `idsCarry` (move across file systems).
- **`TrashItem.ItemID` (`item_id`) and `RestoreResult.ItemID`** are already there (manifest field, omitted when
  empty); they reach the API answers in step 3.
- **Publish renames go through `s.rename`** (the test-hookable wrapper), which lets a test prove the ID is on
  the temp file at the moment of the rename.
- **No directory-level fsync of IDs given lazily** (not part of step 2): IDs given to items that already exist
  (a legacy item that is renamed) are written but not individually fsynced; step 3 adds a debounced `syncfs`.
- **Known limits, documented for the README in step 3:** an editor on the server machine that saves by
  rename-over gives the file a new ID (no xattr on the new inode); hard links share one attribute (rule 7).

Tests (`itemids_test.go`): ID on the temp file at publish; rename, cut, folder rename (children too), move
across file systems (EXDEV injected); content save, upload over a file, touch; copy (new IDs all the way down,
originals untouched); move/copy with overwrite (replaced item to the trash with its own ID, restore brings it
back); trash and restore (also under another name); permanent delete, delete from trash, empty trash and purge
retire the IDs (never handed out again, `Put` refuses them); 6 goroutines of mixed operations; the same
without xattrs; reopen without a walk; trash emptied while the server was off; folders made on the way. Every
scenario ends with `requireIndexMatchesDisk` (same names in every folder, same ID on disk and in the index,
trash rows match the trash, no lost rows).

Results: `gofmt`, `go vet`, `staticcheck` clean; `go test -race -short ./...` passes; `CGO_ENABLED=0` builds.

### Review fixes (steps 1 and 2)

An outside review found bugs in steps 1 and 2, each shown by a failing test first:

- **Same-folder duplicate (`cp -a a.txt a-copy.txt`):** the walk's batch kept a copy of the earlier item with the
  old ID, so it displaced the row of the new ID and the sweep retired it. The batch now builds its rows after the
  whole batch is identified. The test helpers `pathOf` / `idAt` fail on a row that is not live.
- **A walk that did not see the trash no longer retires it:** `WalkOptions.Trash` returns `([]TrashEntry, error)`;
  without it, or on an error (the storage's lister used to return nil for a failed `ListTrash`), the sweep leaves
  the trash roots and the rows below them alone and `ReconcileTrash` does nothing.
- **Lost xattrs:** a vault ID in the database with none on a folder that accepts attributes sets the walk reason
  `xattrs-lost`. In the walk an item without an ID first takes the ID of the live, unseen row at the same
  parent and name of the same kind (a trash root: the trash row of the same trash item) and writes it back; a new
  ID is minted only if there is none. The storage root gets its old ID back the same way. A new file made
  outside the API at the name of a deleted one takes the deleted one's ID at the next walk.
- **Upload / content save over a file trashed or deleted meanwhile:** the re-check under `nsMu`
  (`recheckUploadID`, also used by `publishSaved`) carries an ID only from the file at the name now; if nothing is
  there and the carried ID has a row, the new file gets a fresh ID (re-tagged and re-synced).
- Smaller: `ENOSPC` on `setxattr` is a real error (only `ENOTSUP` / `EPERM` mean "no attributes"); `go mod tidy`
  (`modernc.org/sqlite` is a direct dependency); `TagID` lost its one-pass loop; `reparent` and `SetChangedSeq`
  wrap the `Commit` error with `%w`; the `Open` comment says an unclean database is kept and walked.
- **Restore by name only when every mark was lost:** in any other walk `restoreID` also requires the row's
  dev/ino to equal the item's inode (a new file at the name of a file moved away outside the API must not take its
  ID), and it records the row's old inode in `known` before the row is rewritten.

### Step 3: IDs in answers and events (done)

`vault_id` and the features `item-ids` / `item-ids-durable` in `/api/ping`; `id` + `parent_id` on every item the API
answers; `id`, `parent_id`, `from_parent_id` on feed events; `docs/client-api.md` 4.15, `CHANGELOG.md`, `README.md`
and `HANDOFF.md` (the Contract text for the VaultDrive repo is in `~/.cache/oversee/contract-step3.md`).
`runServer` opens the index after the journal and closes it after the HTTP server stopped and before the journal
closes; the dashboard's `Storage` still leaves IDs off.

What the code made different from the plan text:

- **Batch results use `item_id` / `parent_id`, not `id`**: `id` of a batch result is already the client's own
  operation id. `mkdir` results also carry `item`.
- **The operation reports where the item ended up** (`storage.WithOpResult`): a `cut`/`copy` onto a folder lands
  inside it, which the handler cannot know afterwards. Multi forms answer `ids: {source path: id}`. Permanent
  deletes answer the `id` they retired (read with `ItemIDAt` before the delete, never giving one).
- **Listings**: one `Children` query per folder; a row is trusted only if kind and inode (dev, ino) still match the
  entry, else the entry is looked at on its own (so an editor's rename-over is a new ID, not a stale one). An
  unknown item gets its ID and row under `nsMu` on first sight. `tree` and `search` use the same code. Symbolic
  links have no ID.
- **The listing ETag includes `id:parent_id` per entry** (only for entries that have an ID, so the formula with IDs
  off is unchanged). The cached ETag needs nothing else: every ID change comes with an event or a folder-time
  change. The list cache is dropped when a rebuild walk ends, because listings made during it may differ.
- **Events read the index, never write it** (`eventRef`): an event for an item the index does not know carries no
  IDs instead of creating a row. A `remove` takes the ID read before the removal (`refOf`); the replaced item of
  an overwrite uses its trash item's `ItemID`. Rescan events use `recordRaw` and carry no IDs (step 4).
  `recordRemoved` became `recordRemovedRef`; the journal-paths test lists the new recorders.
- **Debounced `syncfs`** (`itemids_sync.go`): the first ID given to an existing item starts a 2 s timer, one
  `syncfs` on the storage folder's file system covers all of them; the end of a rebuild walk and `CloseIndex` flush
  at once. The call is a package variable so tests count it.
- **Not built, as asked**: `ops-by-id`, `feed-catchup`, IDs for rescan events, the `503 index_rebuilding` answer
  (nothing looks up by ID yet; paths work during the walk and listings give IDs lazily).
- **Review fixes to step 3**: a copy onto a file records a `remove` (the replaced item's ID and folder) before the
  `add`, in `Copy`, `CopyMultiple` and so the batch op. Upload answers use `PlaceUpload` (returns the ref the
  operation placed, read under `nsMu`; `MoveUploadIntoPlace` wraps it) and permanent-delete answers use the ref
  `RemovePermanently` retired (through `OpResult`), instead of a second look at the path.

### Step 4: the rescan uses IDs (done)

`internal/storage/rescan_ids.go` (new) and `rescan.go`. With the index ready, `RescanOnce` works in a round: every
watched folder is read and compared as before, adds and changes are recorded at once (each item under `nsMu`, row
written first, then the event), and the **removes are held back until the last folder was read** and recorded at the
end of the round. A remove is skipped then if an add of the round already paired with it (the rename event updated its
snapshot entry), if the API dealt with it, or if the item is back. Without a ready index (off, or a walk running) the
old code path runs unchanged, events without IDs.

What it reports (all shown by tests in `rescan_ids_test.go`): one `rename` (same `id`, `parent_id`,
`from_parent_id`) for a move inside a folder, between two watched folders in either read order, under another
name, from a folder nobody watches, of a folder (children's IDs untouched, the folder's snapshots follow through the
existing `applySnapshots` rename handling), and without xattrs by inode; a `remove` with the ID for a missing item,
its row `Lost`; an `add` with the same ID when a lost item shows up in a watched folder; an `add` with a new ID and
a row for a new file or folder (ETag unchanged by the tag); a `cp -a` copy as `add` with a NEW ID; a rename-over as
`remove` (old ID) then `add` (new ID); `mv b a` over `a` as `remove` of `a`'s ID then `rename` of `b`.

What the code made different from, or added to, the plan text:

- **Who keeps an ID when a mark is found at a new place** (`placeByID`): unknown ID, adopted; retired or trash ID or
  another kind, a new ID; lost row, comes back (an `add`); live row at this place, same item; live row elsewhere:
  if its old place is gone (checked on disk through the row's parent chain) it is a move, if the old place still
  holds the item it is a duplicate and the one **already known by the index keeps the ID** (same inode = a hard
  link: the new name gets an index-only ID without touching the shared mark; other inode = `cp -a`: the new item is
  tagged anew). A row whose old place cannot be worked out (a folder above it is lost) comes back as an `add`.
  Without marks (`placeByInode`) the inode finds the row, lost rows included (`Index.LostByInode`). An inode
  number alone never decides in a file system that has marks: an item without a mark is new.
- **Missing items are lost, not retired** (`Index.Lose`, state 3): the plan's "retire on remove" is only for the API,
  the trash purge and the full walk. `PurgeGone` now also deletes the live rows left below a lost folder it removes
  after 30 days (nothing can reach them; the next walk finds the items again).
- **The remove of a replaced name** is recorded from the row at that name (`Child`); the new occupant's `Put`
  displaces it to `Lost`, so the event names an ID the index still holds.
- **Order in the feed**: removes come at the end of a round (a remove used to be recorded in name order within its
  folder). Needed so that a move between two folders is one event whichever folder is read first.
- **Listings follow rule 7 too** (`settleCopy` in `itemids_answers.go`): a step-3 gap found on the way. A listing
  of a folder made with `cp -a` took the originals' IDs because `refAt` trusted the mark; an item whose mark is
  the ID of another inode that is still at its place now gets a new ID there as well.
- **Answers announce what they change** (review fix): a read (`refAt`, so listing, properties, stat, tree, search)
  that meets a lost row, a live row whose old place is gone, or an item on a name held by another row used to revive,
  move or displace the row silently, and the rescan's baseline (the listing) hid it from the feed. `arrivalOf` /
  `announceArrival` now record `add` (lost, back), `rename` (moved) and, first, `remove` (name taken) under `nsMu`
  after the row is written, through `emitAnswer`, which leaves the folder's listing in progress valid as the baseline.
  A retired or trash ID found on a stranger gets a new ID (`settleCopy`).
- **Not done / left out**: hard links made
  outside get an index-only ID in the rescan, but a later listing of that name still reads the shared mark and moves the
  row to it without an event (step-3 behaviour, unchanged: the one case the rule above does not cover); no catching up from the index (step 6); no `ops-by-id` (step 5).

### Step 5: addressing by ID (done)

Feature `ops-by-id`, announced with `item-ids`. `internal/storage/itemrefs.go` (new), `internal/api/itemrefs.go` (new), the
handlers in `fs.go`, `trash.go`, `tree.go`, `raw.go`, `batch.go`, `upload.go`, `docs/client-api.md` 4.16, the Contract text for the
VaultDrive repo in `~/.cache/oversee/contract-step5.md`.

How it is built: a handler turns `id` into an **ID reference** (`storage.ItemRefPath(id)`, `ItemRefDest(parent, name)`,
`ItemRefSibling(id, name)`), a string that starts with a NUL byte, in the place where the operation takes a path. The operations
(`Mkdir`, `CreateFile`, `Rename`, `Cut`, `moveOne`, `Copy`, `MoveToTrash`, `RemovePermanently`, `SetTimes`, `WriteFile`, the upload
placement) call `resolveLocked` **after** they took `nsMu`, so the lookup and the change are one critical section. `SafePath` refuses
a NUL, so an operation that forgot to resolve fails closed. `resolveLocked` follows the index (`Chain`), then checks the disk: the
item carries the ID (xattr) or, without xattrs, is on the row's inode; else `ErrIDStale`.

What differs from, or is added to, the plan text:

- **Codes** are the ones asked for plus `invalid_id`, `path_and_id`, `not_a_directory` (a `dest_parent_id`/`parent_id` that is a file),
  `not_a_file` (a `content`/upload `id` that is a folder) and `invalid_name`. A lost row (state 3) is `id_stale`; a retired row is
  `not_found`; a chain through the trash is `in_trash`. `WriteFSError` now maps `ErrInvalidPath` to `400 invalid_path` (it was
  a 500) and a content save of a folder to `400 not_a_file`.
- **`rename` takes `id` + `name` only** (`dest_parent_id` with a rename is `400`); `cut`/`copy` take `dest_parent_id` with an optional
  `name`. Without `name` the item goes into the folder, with it the destination behaves like the path `dest/name`.
- **`trash` takes the permanent item ID; `trash/restore` and `DELETE /api/fs/trash` still take the trash item's id.** Same field name,
  two meanings, kept so no old request changes.
- **Multi forms** answer per item: `failed` entries have `id` instead of `path`, `moved` lists the IDs, `ids` and `replaced_trash_ids`
  are keyed by the source ID. Single `cut`/`copy`/`rename`/`new` answers also carry the item's current `path` (`OpResult.Path`).
- **Reads** (`list`, `properties`, `stat`, `tree`, `search`, `checksum`, `content`, `download`) resolve under `nsMu` for the lookup only
  (`ResolveItemPath`); `raw` opens the file inside the lock (`WithItem`).
- **Copy** resolves source and destination in its first critical section (`prepareCopy` runs a `copyPlan`), and keeps those paths for
  its long unlocked data phase: a folder renamed meanwhile makes the commit fail, it never lands somewhere else. **Content save**
  resolves at the start and checks again under the lock before publishing (`409 id_stale` if the item moved while the data was
  written). `SetTimes` takes `nsMu` for a reference.
- **Uploads**: `Storage.PlaceUploadByTarget` resolves the folder or file, applies `If-Match` and the conflict mode and renames in one
  critical section (`placeUpload` got a `pick` hook for it). The session sidecar holds `parent_id`, `file_id`, `target_name` (and
  an empty `dest_dir`); `handleResumeUpload` resolves again at the last chunk. A target that is gone (`not_found`, `in_trash`) drops
  the session; `id_stale` / `index_rebuilding` keep it and its data (an empty chunk at the full offset finishes it later).
- **The idempotency fingerprint needed no change**: it already hashes the query and the whole body, so the new fields are covered
  (tested: a replay by ID returns the stored answer, the same key with another ID or name is `422`).
- **Test hook** `TestHooks.IndexWalkLock` holds the rebuild walk so a test can keep the index not ready.
- **Left out**: thumbnails, video, HLS and the upload status / abort routes (they have IDs of their own); `feed-catchup` (step 6).
  A hard link's second name (index-only ID, shared mark) is `id_stale` on durable file systems, as the known limits already say.

### Step 6: catching up from the index (done)

Feature `feed-catchup`, announced with `item-ids`. `internal/storage/itemids_catchup.go` (new), `Journal.Read` (`ReadResult.Stale`),
`itemindex` (`ChangedSince`, `PurgeGoneSeq`, `ClearChangedSeq`, `Meta`/`SetMeta`), `internal/api/changes.go`, `docs/client-api.md` 4.10, the
Contract text for the VaultDrive repo in `~/.cache/oversee/contract-step6.md`.

Verified before building: `changed_seq` was never written (`SetChangedSeq` had no caller) and events are numbered only in
`Journal.Append`, called from `emitEvent`. `Put` keeps an existing `changed_seq` when the new row carries none, so the many `Put`s that
follow an event do not wipe it.

How it is built: `emitEvent` calls `noteCatchup` right after `Append`: an event with an ID stamps its row (one `UPDATE`, no
transaction), one without raises the floor to its seq. State is in the index's meta table: `catchup_epoch`, `catchup_floor`,
`catchup_close_seq`, mirrored in `Storage.catch`. `OpenIndex` settles it (`catchupOpen`): another epoch than `catchup_epoch` clears
every `changed_seq` and sets the floor to the journal seq; the same epoch with a journal seq different from `catchup_close_seq`
(stored by `CloseIndex`, read before the index is detached; cleared again at open) raises the floor to the journal seq; the end of a
rebuild walk raises it to the journal seq then; `PurgeGoneSeq` raises it to the highest `changed_seq` it deleted. `handleChanges`
asks `Storage.Catchup` only when `catchup=1` AND the journal says the answer is a reset only because `since` is older than the ring
(`ReadResult.Stale`: explicit equal epoch, not ahead).

What differs from, or is added to, the spec:

- **`epoch` must be given** for a catch-up (the ring accepts a missing one; a catch-up built on an assumed epoch is not safe).
- **Events without an ID raise the floor only while the index is Ready**: during a walk the walk's end raises it past everything.
- **A failed stamp** (`UPDATE` error) logs, degrades the index (next start walks) and raises the floor to that event's seq.
- **`OpenJournal` after `OpenIndex`** re-settles the state (`catchupJournalReplaced`), for callers that open them in the other order.
- **Floor is checked twice** (before and after the rows are read), so a floor raised during the query turns the answer into a `reset`.
- **Paging**: `ChangedSince` reads `limit+1` rows and cuts back to the start of the group at the cut; a group larger than `limit`
  is returned whole. (One event stamps one row, so groups of more than one row do not arise today.)
- **Add events read the item from the disk** (`Lstat`) for size, mtime and ETag, because the row lags behind (an upload sets the mtime
  after the row was written); the row's values are used when the file is not there.
- **Root and rows without a whole chain**: the root is never listed; a live row whose chain does not reach the root is a `remove`
  with an empty path. Index-only IDs and symbolic links: no events.
- **Outside changes while the server is down** are not in the index's numbers (as they are not in the ring); the rescan reports what it
  finds in watched folders after the restart. Stated in the docs as the same limit the ring has.
- **Left out**: no `catchup` for `HEAD`/`wait` long-polls (a stale position never waits), no events for items below a trashed folder
  whose own row is old (as specified).
- **Review fix: numbered and stamped are one step for a catch-up.** `emitEvent` holds `catchupState.stampMu` from `Journal.Append` until the
  row has its `changed_seq`, and `Catchup` reads the journal seq itself under that mutex before it queries the rows (the `journalSeq`
  argument is gone), so an answer never has a `seq` at or past an event whose row is not stamped yet. Lock order: `nsMu`, `stampMu`,
  `catch.mu`, the index's write lock. Test hook `TestHooks.AfterEventNumbered` pauses an event between the two.
