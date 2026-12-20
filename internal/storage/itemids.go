package storage

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"sync"
	"time"

	"cloudvault/internal/storage/itemindex"
)

// Every file and folder has a permanent ID (see ITEM_IDS_PLAN.md and package
// itemindex). The ID lives in the extended attribute user.cloudvault.id of the
// item itself; the SQLite index only answers lookups and can be rebuilt from
// the disk. What happens to the ID when an item changes:
//
//	rename, move (also across file systems)   the ID is kept
//	upload over a file, content save          the old file's ID is carried to the new inode
//	touch                                     same inode, nothing to do
//	copy                                      new IDs for the copy and everything inside it
//	trash, restore                            kept
//	delete for good, purge, empty the trash   retired, never handed out again
//
// The helpers below are called by the code that changes the storage folder,
// each with the same two steps: the ID is read (or given) BEFORE the change
// (idBefore, idxTagFresh), and written to the index AFTER the disk change has
// succeeded (idxPlaceAs, idxTrashed, idxRetire...), under the namespace lock,
// before the journal event is recorded. A new item gets its ID on disk before it
// is visible under its final name (a temp file is tagged before the rename that
// publishes it; a folder right after mkdir, before the parent is flushed).
//
// A failure to tag or to write the index never fails the user's operation: the
// index is only an index. It is logged, the index is marked so that the next
// start walks the disk, and the item gets its ID at that walk.

// IndexOptions configures OpenIndex.
type IndexOptions struct {
	// Logf receives the index's messages; default log.Printf.
	Logf func(format string, args ...any)
	// DisableXattr makes the index behave as on a file system without user
	// extended attributes. For tests.
	DisableXattr bool
}

// indexState is the part of Storage that belongs to the item IDs.
type indexState struct {
	mu      sync.Mutex
	cancel  context.CancelFunc
	walking sync.WaitGroup
	walkErr error
	closed  bool
	logf    func(format string, args ...any)
}

// ix returns the item index, nil while none is open (IDs are then off).
func (s *Storage) ix() *itemindex.Index { return s.idx.Load() }

// ItemIDs reports whether item IDs are on (the index is open).
func (s *Storage) ItemIDs() bool { return s.ix() != nil }

// ItemIDsDurable reports whether the IDs are kept on the items themselves (the
// file system holds user extended attributes) and not only in the index.
func (s *Storage) ItemIDsDurable() bool {
	x := s.ix()
	return x != nil && x.Durable()
}

// VaultID is the ID of this storage folder ("" while IDs are off).
func (s *Storage) VaultID() string {
	if x := s.ix(); x != nil {
		return x.VaultID()
	}
	return ""
}

// RootID is the ID of the storage folder itself ("" while IDs are off).
func (s *Storage) RootID() string {
	if x := s.ix(); x != nil {
		return x.RootID()
	}
	return ""
}

// ItemIndex is the item index, nil while IDs are off.
func (s *Storage) ItemIndex() *itemindex.Index { return s.ix() }

// IndexReady reports whether lookups by ID can be answered: false only while
// the index is rebuilt from the disk after a damaged, foreign or unclean start.
func (s *Storage) IndexReady() bool {
	x := s.ix()
	return x != nil && x.Ready()
}

// OpenIndex turns item IDs on: it opens <root>/.cache/index/items.db and checks
// it against the disk. A missing, damaged, foreign or uncleanly closed database
// is rebuilt by walking the storage folder in the background (IndexReady says
// when; paths work meanwhile); otherwise only the trash is compared with the
// database. Call it once, right after New, in the process that serves the API: a
// second Storage on the same folder (the dashboard's) leaves IDs off.
func (s *Storage) OpenIndex(opts IndexOptions) error {
	if s.ix() != nil {
		return errors.New("the item index is already open")
	}
	logf := opts.Logf
	if logf == nil {
		logf = log.Printf
	}
	x, err := itemindex.Open(itemindex.Options{Root: s.rootDir, Logf: logf, DisableXattr: opts.DisableXattr})
	if err != nil {
		return fmt.Errorf("opening the item index: %w", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	s.idxState.mu.Lock()
	s.idxState.cancel, s.idxState.closed, s.idxState.logf, s.idxState.walkErr = cancel, false, logf, nil
	s.idxState.mu.Unlock()
	s.catchupOpen(x)
	s.idx.Store(x)
	if !x.Durable() {
		logf("Item IDs: kept in the index only (this file system has no user extended attributes)")
	}

	reason := x.NeedsWalk()
	s.idxState.walking.Add(1)
	run := func() {
		defer s.idxState.walking.Done()
		var res itemindex.WalkResult
		var err error
		if reason != "" {
			logf("Item IDs: walking the storage folder to rebuild the index (%s)", reason)
			res, err = x.Reconcile(ctx, s.walkOptions())
		} else {
			res, err = x.ReconcileTrash(ctx, s.walkOptions())
		}
		s.idxState.mu.Lock()
		s.idxState.walkErr = err
		s.idxState.mu.Unlock()
		switch {
		case err != nil && ctx.Err() == nil:
			x.Degrade()
			logf("Item IDs: the walk of the storage folder failed: %v", err)
		case reason != "" && err == nil:
			s.flushIDSync() // the walk tagged items that already existed
			// The walk changed rows without events: no catch-up for a position
			// from before it.
			_, seq := s.Journal().State()
			s.raiseCatchupFloor(x, seq)
			// Listings answered during the rebuild may lack IDs or carry ones the
			// walk then changed: nothing cached may vouch for them.
			s.lcache.invalidate(nil, []string{"/"})
			logf("Item IDs: index rebuilt in %s: %d items, %d tagged, %d duplicate ids, %d gone", res.Elapsed.Round(time.Millisecond), res.Items, res.Tagged, res.Duplicates, res.Retired)
		}
	}
	if reason == "" {
		run() // the trash check is quick: finish it before the first request
	} else {
		go run()
	}
	return nil
}

// WaitIndex blocks until the walk started by OpenIndex has finished and returns
// its error. For tests and for callers that must not answer before the rebuild.
func (s *Storage) WaitIndex() error {
	s.idxState.walking.Wait()
	s.idxState.mu.Lock()
	defer s.idxState.mu.Unlock()
	return s.idxState.walkErr
}

// CloseIndex stops a running walk and closes the index, marking it as cleanly
// closed so that the next start does not walk the disk.
func (s *Storage) CloseIndex() error {
	s.idxState.mu.Lock()
	if s.idxState.closed {
		s.idxState.mu.Unlock()
		return nil
	}
	s.idxState.closed = true
	cancel := s.idxState.cancel
	s.idxState.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	s.idxState.walking.Wait()
	s.flushIDSync()
	// Where the journal is as the index stops listening; read before the index
	// is detached, so an event after it makes the next start raise the floor.
	_, seq := s.Journal().State()
	x := s.idx.Swap(nil)
	if x == nil {
		return nil
	}
	s.catchupClose(x, seq)
	return x.Close()
}

// indexLog logs an index problem without failing the operation, and has the
// next start walk the disk.
func (s *Storage) indexLog(x *itemindex.Index, what string, err error) {
	x.Degrade()
	s.idxState.mu.Lock()
	logf := s.idxState.logf
	s.idxState.mu.Unlock()
	if logf == nil {
		logf = log.Printf
	}
	logf("Item IDs: %s: %v", what, err)
}

// walkOptions says what the walk skips and how it takes the namespace lock.
func (s *Storage) walkOptions() itemindex.WalkOptions {
	return itemindex.WalkOptions{
		Skip: func(dir, name string) bool {
			if isTempName(name) || s.IsOSJunk(name) {
				return true
			}
			return filepath.Clean(dir) == s.rootDir && (name == ".trash" || name == ".cache")
		},
		Lock: func() func() {
			if h := s.hooks.Load(); h != nil && h.IndexWalkLock != nil {
				h.IndexWalkLock()
			}
			s.nsMu.Lock()
			return s.nsMu.Unlock
		},
		Trash: func() ([]itemindex.TrashEntry, error) {
			items, err := s.ListTrash()
			if err != nil {
				return nil, fmt.Errorf("listing the trash: %w", err)
			}
			out := make([]itemindex.TrashEntry, 0, len(items))
			for _, it := range items {
				if validTrashID(it.ID) {
					out = append(out, itemindex.TrashEntry{TrashID: it.ID, Path: filepath.Join(s.trashDir, it.ID)})
				}
			}
			return out, nil
		},
	}
}

// tracked reports whether the item at full is one that has an ID: inside the
// storage folder, not in the trash, .cache, a temp file or OS junk.
func (s *Storage) tracked(full string) bool {
	_, ok := s.journalPath(full)
	return ok
}

// itemID returns the ID of the item at full. A symbolic link or special file has
// none (""). With create an item without an ID gets one: written to the item
// when the file system allows, else (and for hard links' further names) kept
// in the index only, in which case the caller must put the row (idxPlaceAs).
func (s *Storage) itemID(x *itemindex.Index, full string, create bool) string {
	full = filepath.Clean(full)
	if full == s.rootDir {
		return x.RootID()
	}
	fi, err := os.Lstat(full)
	if err != nil || !(fi.IsDir() || fi.Mode().IsRegular()) {
		return ""
	}
	if x.Durable() {
		if id, handled := s.durableItemID(x, full, create); handled {
			return id
		}
	}
	parent := s.itemID(x, filepath.Dir(full), create)
	if parent == "" {
		return ""
	}
	dev, ino := itemindex.StatIDs(fi)
	if row, ok, err := x.Child(parent, filepath.Base(full)); err == nil && ok && row.Dev == dev && row.Ino == ino && row.IsDir == fi.IsDir() {
		return row.ID
	}
	if !create {
		return ""
	}
	return x.NewID()
}

func (s *Storage) durableItemID(x *itemindex.Index, full string, create bool) (string, bool) {
	id, err := x.ReadID(full)
	if err == nil {
		return id, true
	}
	if !errors.Is(err, itemindex.ErrNoID) {
		return "", false
	}
	if !create {
		return "", true
	}
	id, fresh, tagErr := x.TagID(full)
	if tagErr == nil {
		if fresh {
			s.scheduleIDSync()
		}
		return id, true
	}
	if !errors.Is(tagErr, itemindex.ErrXattrUnsupported) {
		s.indexLog(x, "could not tag "+s.ToRelPath(full), tagErr)
	}
	return "", false
}

// idBefore returns the ID of the item at full, giving it one when it has none,
// before a change that keeps it (rename, move, trash, restore, overwrite).
// "" when IDs are off or the item has none to give (a symbolic link).
func (s *Storage) idBefore(full string) string {
	x := s.ix()
	if x == nil {
		return ""
	}
	return s.itemID(x, full, true)
}

// idLookup is idBefore without giving an ID: "" for an item that has none.
func (s *Storage) idLookup(full string) string {
	x := s.ix()
	if x == nil {
		return ""
	}
	return s.itemID(x, full, false)
}

// idxTagFresh gives the item at path a NEW ID, whatever it carried (a copy,
// which must not carry the original's), and returns it.
func (s *Storage) idxTagFresh(path string) string {
	x := s.ix()
	if x == nil {
		return ""
	}
	id := x.NewID()
	if err := x.WriteID(path, id); err != nil && !errors.Is(err, itemindex.ErrXattrUnsupported) {
		s.indexLog(x, "could not tag "+filepath.Base(path), err)
	}
	return id
}

// idxTagAs writes id onto the item at path before it is published under its
// final name (a temp file that replaces a file carries the old file's ID).
func (s *Storage) idxTagAs(path, id string) {
	x := s.ix()
	if x == nil || id == "" {
		return
	}
	if err := x.WriteID(path, id); err != nil && !errors.Is(err, itemindex.ErrXattrUnsupported) {
		s.indexLog(x, "could not tag "+filepath.Base(path), err)
	}
}

// idxNewDir gives the folder at full its ID right after it was made, and its
// row.
func (s *Storage) idxNewDir(full string) {
	x := s.ix()
	if x == nil || !s.tracked(full) {
		return
	}
	s.idxPlaceAs(full, s.idxTagFresh(full))
}

// carryID copies the ID of the item at src onto its copy at dst, for a move
// that had to copy across file systems.
func (s *Storage) carryID(src, dst string) {
	x := s.ix()
	if x == nil || !x.Durable() {
		return
	}
	if err := x.CopyID(src, dst); err != nil && !errors.Is(err, itemindex.ErrNoID) && !errors.Is(err, itemindex.ErrXattrUnsupported) {
		s.indexLog(x, "could not carry the id to "+filepath.Base(dst), err)
	}
}

// dirRow returns the ID of the folder dirFull and makes sure its row (and the
// rows above it) exist. "" when the folder has no ID (a symbolic link).
func (s *Storage) dirRow(x *itemindex.Index, dirFull string) string {
	dirFull = filepath.Clean(dirFull)
	if dirFull == s.rootDir {
		return x.RootID()
	}
	id := s.itemID(x, dirFull, true)
	if id == "" {
		return ""
	}
	if _, found, err := x.Get(id); err == nil && !found {
		s.idxPlaceAs(dirFull, id)
	}
	return id
}

// idxPlaceAs records that the item with id is now at full: the attribute on
// the item is made to agree (a move across file systems, or a file system that
// dropped it) and the row gets its new parent and name. A folder rename changes
// this one row; what is below keeps pointing at the folder's ID.
func (s *Storage) idxPlaceAs(full, id string) {
	x := s.ix()
	if x == nil || id == "" || !s.tracked(full) {
		return
	}
	fi, err := os.Lstat(full)
	if err != nil || !(fi.IsDir() || fi.Mode().IsRegular()) {
		return
	}
	if x.Durable() {
		if cur, err := x.ReadID(full); err != nil || cur != id {
			s.idxTagAs(full, id)
		}
	}
	parent := s.dirRow(x, filepath.Dir(full))
	if parent == "" {
		return
	}
	dev, ino := itemindex.StatIDs(fi)
	_, err = x.Put(itemindex.Item{
		ID: id, ParentID: parent, Name: filepath.Base(full), IsDir: fi.IsDir(),
		Size: fi.Size(), MtimeNs: fi.ModTime().UnixNano(), Dev: dev, Ino: ino,
	})
	switch {
	case err == nil:
	case errors.Is(err, itemindex.ErrRetired):
		// Should not happen: nothing hands out a retired ID. Give the item a new one.
		s.indexLog(x, "the item at "+s.ToRelPath(full)+" carried a retired id", err)
		s.idxPlaceAs(full, s.idxTagFresh(full))
	default:
		s.indexLog(x, "could not record "+s.ToRelPath(full), err)
	}
}

// idxTrashed records that the item with id is now the trash item trashID.
func (s *Storage) idxTrashed(id, trashID, name string, isDir bool) {
	x := s.ix()
	if x == nil || id == "" {
		return
	}
	switch ok, err := x.Trash(id, trashID); {
	case err != nil:
		s.indexLog(x, "could not record the trash item "+trashID, err)
	case !ok:
		// the item had no row yet
		if _, found, _ := x.Get(id); !found {
			if _, err := x.Put(itemindex.Item{ID: id, Name: name, IsDir: isDir, State: itemindex.StateTrash, TrashID: trashID}); err != nil {
				s.indexLog(x, "could not record the trash item "+trashID, err)
			}
		}
	}
}

// trashEntryID returns the permanent ID of the trash item trashID, whose files
// are at path: the one on the item, else the one the index holds for it, else
// the one its manifest names. manifestID may be empty.
func (s *Storage) trashEntryID(trashID, path, manifestID string) string {
	x := s.ix()
	if x == nil {
		return ""
	}
	if x.Durable() {
		if id, fresh, err := x.TagID(path); err == nil {
			if fresh {
				s.scheduleIDSync()
			}
			return id
		}
	}
	if row, ok, err := x.TrashItem(trashID); err == nil && ok {
		return row.ID
	}
	if itemindex.ValidID(manifestID) {
		return manifestID
	}
	return x.NewID()
}

// idxRetire retires the item with id and everything below it: its ID is never
// handed out again.
func (s *Storage) idxRetire(id string) {
	x := s.ix()
	if x == nil || id == "" {
		return
	}
	if _, err := x.Retire(id); err != nil {
		s.indexLog(x, "could not retire an item id", err)
	}
}

// idxRetireTrash retires the tree held by the trash item trashID.
func (s *Storage) idxRetireTrash(trashID string) {
	x := s.ix()
	if x == nil {
		return
	}
	if _, err := x.RetireTrash(trashID); err != nil {
		s.indexLog(x, "could not retire the trash item "+trashID, err)
	}
}

// idxRetireAllTrash retires every trashed tree (the trash was emptied).
func (s *Storage) idxRetireAllTrash() {
	x := s.ix()
	if x == nil {
		return
	}
	if _, err := x.RetireAllTrash(); err != nil {
		s.indexLog(x, "could not retire the emptied trash", err)
	}
}

// purgeRetiredIDs forgets the IDs retired more than 30 days ago.
func (s *Storage) purgeRetiredIDs() { s.purgeRetiredIDsAt(time.Now()) }

// idxReadTree reads the IDs of the item at root and of everything below it (a
// copy that is about to be published, whose files copyTree tagged as it made
// them). It returns the root's ID and the rows of the items below it, parents
// before children, to be written by idxPutTree once the copy is in place. The
// root's own row is written by the move that publishes it.
func (s *Storage) idxReadTree(root string) (rootID string, below []itemindex.Item) {
	x := s.ix()
	if x == nil {
		return "", nil
	}
	root = filepath.Clean(root)
	ids := map[string]string{}
	_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if !(d.IsDir() || d.Type().IsRegular()) {
			return nil
		}
		id, err := x.ReadID(p)
		if err != nil {
			id = s.idxTagFresh(p) // the tag at copy time failed: the item is still new
		}
		ids[p] = id
		if p == root {
			rootID = id
			return nil
		}
		parent := ids[filepath.Dir(p)]
		if parent == "" {
			return nil
		}
		it := itemindex.Item{ID: id, ParentID: parent, Name: d.Name(), IsDir: d.IsDir()}
		if fi, err := d.Info(); err == nil {
			it.Size, it.MtimeNs = fi.Size(), fi.ModTime().UnixNano()
			it.Dev, it.Ino = itemindex.StatIDs(fi)
		}
		below = append(below, it)
		return nil
	})
	return rootID, below
}

// idxPutTree writes the rows of a published copy (see idxTagTree).
func (s *Storage) idxPutTree(below []itemindex.Item) {
	x := s.ix()
	if x == nil || len(below) == 0 {
		return
	}
	if err := x.PutAll(below); err != nil {
		s.indexLog(x, "could not record a copied folder", err)
	}
}

// ItemIDAt returns the permanent ID of the item at relPath ("" when item IDs
// are off, the item does not exist or has none, as a symbolic link). It never
// gives an ID; see the callers that change items for that.
func (s *Storage) ItemIDAt(relPath string) string {
	x := s.ix()
	if x == nil {
		return ""
	}
	full, err := s.SafePath(relPath)
	if err != nil {
		return ""
	}
	return s.itemID(x, full, false)
}
