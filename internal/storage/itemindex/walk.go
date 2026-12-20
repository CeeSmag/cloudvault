package itemindex

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// TrashEntry is one item of the trash folder: the trash item's ID and where it
// is on disk.
type TrashEntry struct {
	TrashID string
	Path    string
}

// WalkOptions tells Reconcile what the storage folder holds besides items.
type WalkOptions struct {
	// Skip reports entries that are not items (temp files, OS junk, the .cache
	// and .trash folders). dir is the absolute folder, name the entry.
	Skip func(dir, name string) bool
	// Lock, when set, is called around each batch of entries of a folder; the
	// walk reads and tags them while the returned function has not been called,
	// so a rename made through the API cannot interleave with it.
	Lock func() (unlock func())
	// Trash lists the items of the trash folder. Without it the trash is not
	// walked.
	Trash func() ([]TrashEntry, error)
}

// WalkResult says what a Reconcile did.
type WalkResult struct {
	Items      int // items found on disk
	Tagged     int // items that had no ID and got one
	Duplicates int // IDs found on two inodes: the other one got a new ID
	Retired    int // rows whose item is not on disk any more
	Elapsed    time.Duration
}

// walkBatch is how many entries of a folder are handled under one lock.
const walkBatch = 256

// occ is what the walk saw of one item.
type occ struct {
	id       string
	parentID string
	path     string
	name     string
	isDir    bool
	dev, ino uint64
	size     int64
	mtimeNs  int64
	state    State
	trashID  string
	kids     []*occ
}

func (o *occ) item() Item {
	return Item{ID: o.id, ParentID: o.parentID, Name: o.name, IsDir: o.isDir, Size: o.size,
		MtimeNs: o.mtimeNs, Dev: o.dev, Ino: o.ino, State: o.state, TrashID: o.trashID}
}

type inodeKey struct{ dev, ino uint64 }

type walker struct {
	x     *Index
	ctx   context.Context
	opts  WalkOptions
	gen   int64
	seen  map[string]*occ
	links map[inodeKey]bool
	// known is the inode the index had recorded for an ID before the walk
	// rewrote its row.
	known  map[string]inodeKey
	res    WalkResult
	failed error
	// trashListed says the walk saw the whole trash: only then may it retire
	// the trashed trees it did not meet.
	trashListed bool
}

// Reconcile walks the storage folder and the trash and makes the index agree
// with the disk: every item without an ID gets one, an ID found on two inodes
// stays with the inode the index already knows and the other one gets a new ID,
// the rows are written, and the rows of items that are not on disk any more are
// retired. Items are only read (one lstat and one getxattr each) and tagged;
// nothing else on disk changes. It marks the index ready when it is done.
//
// Lookups by ID answer "rebuilding" until then (Ready); paths work throughout.
func (x *Index) Reconcile(ctx context.Context, opts WalkOptions) (WalkResult, error) {
	start := time.Now()
	w := x.newWalker(ctx, opts)
	defer x.walkGen.Store(0)

	rootOcc := &occ{id: x.rootID, path: x.root, isDir: true, state: StateLive}
	if st, err := os.Stat(x.root); err == nil {
		rootOcc.dev, rootOcc.ino = statIDs(st)
	}
	w.seen[x.rootID] = rootOcc
	if _, err := x.Put(rootOcc.item()); err != nil {
		return w.res, err
	}
	if err := w.walkDir(rootOcc); err != nil {
		return w.res, err
	}
	if err := w.walkTrash(); err != nil {
		return w.res, err
	}
	sweep := `UPDATE items SET state = 2, gone_at = ?, trash_id = NULL WHERE state IN (0, 1, 3) AND (seen IS NULL OR seen <> ?)`
	if !w.trashListed {
		// The trash was not seen: the trashed trees (their roots and what is
		// below them) are not on the list of what is gone.
		sweep += ` AND id NOT IN (WITH RECURSIVE trashed(id) AS (SELECT id FROM items WHERE state = 1 UNION SELECT i.id FROM items i JOIN trashed t ON i.parent_id = t.id) SELECT id FROM trashed)`
	}
	x.wmu.Lock()
	res, err := x.db.Exec(sweep, time.Now().Unix(), w.gen)
	x.wmu.Unlock()
	if err != nil {
		return w.res, fmt.Errorf("retiring the items that are gone: %w", err)
	}
	n, _ := res.RowsAffected()
	w.res.Retired = int(n)
	w.res.Elapsed = time.Since(start)
	if w.failed != nil {
		return w.res, w.failed
	}
	x.ready.Store(true)
	return w.res, nil
}

// ReconcileTrash makes the rows of the trash agree with the trash folder: a
// trashed tree that is not there any more is retired, one that has no row gets
// one. Unlike Reconcile it does not touch the rest of the index, so it is cheap
// enough for every start (the dashboard can empty the trash while the server is
// not running). Without a trash list (WalkOptions.Trash unset or failing) it
// does nothing.
func (x *Index) ReconcileTrash(ctx context.Context, opts WalkOptions) (WalkResult, error) {
	start := time.Now()
	w := x.newWalker(ctx, opts)
	defer x.walkGen.Store(0)
	if err := w.walkTrash(); err != nil {
		return w.res, err
	}
	if !w.trashListed {
		w.res.Elapsed = time.Since(start)
		return w.res, nil
	}
	x.wmu.Lock()
	rows, err := x.db.Query(`SELECT id FROM items WHERE state = 1 AND (seen IS NULL OR seen <> ?)`, w.gen)
	var ids []string
	if err == nil {
		for rows.Next() {
			var id string
			if err = rows.Scan(&id); err != nil {
				break
			}
			ids = append(ids, id)
		}
		if err == nil {
			err = rows.Err()
		}
		_ = rows.Close()
	}
	if err == nil {
		for _, id := range ids {
			var n int
			if n, err = x.retireLocked(id); err != nil {
				break
			}
			w.res.Retired += n
		}
	}
	x.wmu.Unlock()
	if err != nil {
		return w.res, fmt.Errorf("retiring the trash items that are gone: %w", err)
	}
	w.res.Elapsed = time.Since(start)
	return w.res, nil
}

func (x *Index) nextWalkGen() int64 {
	x.wmu.Lock()
	defer x.wmu.Unlock()
	var prev int64
	if raw, ok := x.getMeta("walk_gen"); ok {
		_, _ = fmt.Sscanf(raw, "%d", &prev)
	}
	gen := max(prev+1, x.walkGen.Load()+1)
	if gen <= 0 {
		gen = 1
	}
	_, _ = x.db.Exec(`INSERT INTO meta(key, value) VALUES('walk_gen', ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, fmt.Sprintf("%d", gen))
	x.walkGen.Store(gen)
	return gen
}

func (x *Index) newWalker(ctx context.Context, opts WalkOptions) *walker {
	gen := x.nextWalkGen()
	if ctx == nil {
		ctx = context.Background()
	}
	return &walker{x: x, ctx: ctx, opts: opts, gen: gen, seen: map[string]*occ{}, links: map[inodeKey]bool{}, known: map[string]inodeKey{}}
}

func (w *walker) lock() func() {
	if w.opts.Lock != nil {
		return w.opts.Lock()
	}
	return func() {}
}

// walkTrash walks every trash item: the item is the root of a trashed tree
// (StateTrash), what is below it stays live.
func (w *walker) walkTrash() error {
	if w.opts.Trash == nil {
		return nil
	}
	entries, err := w.opts.Trash()
	if err != nil {
		w.x.printf("Item index: the trash could not be listed (%v); its items are left as they are", err)
		return nil
	}
	w.trashListed = true
	for _, te := range entries {
		if err := w.ctx.Err(); err != nil {
			return err
		}
		unlock := w.lock()
		fi, err := os.Lstat(te.Path)
		if err != nil || !(fi.IsDir() || fi.Mode().IsRegular()) {
			unlock()
			continue
		}
		o := &occ{path: te.Path, name: filepath.Base(te.Path), isDir: fi.IsDir(), state: StateTrash, trashID: te.TrashID}
		o.dev, o.ino = statIDs(fi)
		o.size, o.mtimeNs = fi.Size(), fi.ModTime().UnixNano()
		o.id = w.identify(o)
		w.seen[o.id] = o
		w.res.Items++
		err = w.x.PutAll([]Item{o.item()})
		unlock()
		if err != nil {
			return err
		}
		if o.isDir {
			if err := w.walkDir(o); err != nil {
				return err
			}
		}
	}
	return nil
}

// walkDir tags and records the entries of the folder dir.
func (w *walker) walkDir(dir *occ) error {
	if err := w.ctx.Err(); err != nil {
		return err
	}
	entries, err := os.ReadDir(dir.path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("reading %s: %w", dir.path, err)
	}
	var names []string
	for _, e := range entries {
		if w.opts.Skip != nil && w.opts.Skip(dir.path, e.Name()) {
			continue
		}
		names = append(names, e.Name())
	}
	var subdirs []*occ
	for start := 0; start < len(names); start += walkBatch {
		end := min(start+walkBatch, len(names))
		batchSubs, err := w.walkDirBatch(dir, names[start:end])
		if err != nil {
			return err
		}
		subdirs = append(subdirs, batchSubs...)
	}
	for _, sd := range subdirs {
		if err := w.walkDir(sd); err != nil {
			return err
		}
	}
	return nil
}

func (w *walker) walkDirBatch(dir *occ, names []string) ([]*occ, error) {
	unlock := w.lock()
	defer unlock()

	var batch []*occ
	var subdirs []*occ
	for _, name := range names {
		p := filepath.Join(dir.path, name)
		fi, err := os.Lstat(p)
		if err != nil || !(fi.IsDir() || fi.Mode().IsRegular()) {
			continue // gone meanwhile, or a link or special file, which has no ID
		}
		o := &occ{path: p, parentID: dir.id, name: name, isDir: fi.IsDir(), state: StateLive,
			size: fi.Size(), mtimeNs: fi.ModTime().UnixNano()}
		o.dev, o.ino = statIDs(fi)
		o.id = w.identifyWithInfo(o, fi)
		w.seen[o.id] = o
		dir.kids = append(dir.kids, o)
		w.res.Items++
		batch = append(batch, o)
		if o.isDir {
			subdirs = append(subdirs, o)
		}
	}
	items := make([]Item, len(batch))
	for i, o := range batch {
		items[i] = o.item()
	}
	if err := w.x.PutAll(items); err != nil {
		return nil, err
	}
	return subdirs, nil
}

func (w *walker) identify(o *occ) string {
	fi, err := os.Lstat(o.path)
	if err != nil {
		return w.x.newID()
	}
	return w.identifyWithInfo(o, fi)
}

// identifyWithInfo decides the ID of the item o on disk: the one it carries
// (unless that is retired or claimed by another inode that owns it), else a new
// one written to it, else (no attributes here) one kept in the index only.
func (w *walker) identifyWithInfo(o *occ, fi os.FileInfo) string {
	x := w.x
	if w.isSecondaryHardLink(o, fi) {
		return w.indexOnlyID(o)
	}
	cur, err := x.ReadID(o.path)
	switch {
	case err == nil:
		return w.resolveExistingID(o, cur)
	case errors.Is(err, ErrNoID):
		if id, ok := w.restoreID(o); ok {
			return id
		}
		return w.retag(o)
	case errors.Is(err, ErrXattrUnsupported):
		return w.indexOnlyID(o)
	default:
		x.printf("Item index: could not read the id of %s: %v", o.path, err)
		return w.indexOnlyID(o)
	}
}

func (w *walker) isSecondaryHardLink(o *occ, fi os.FileInfo) bool {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok || o.isDir || st.Nlink <= 1 {
		return false
	}
	key := inodeKey{o.dev, o.ino}
	if w.links[key] {
		return true
	}
	w.links[key] = true
	return false
}

func (w *walker) resolveExistingID(o *occ, cur string) string {
	x := w.x
	row, found, _ := x.Get(cur)
	if _, had := w.known[cur]; !had {
		w.known[cur] = inodeKey{row.Dev, row.Ino}
	}
	if found && row.State == StateGone {
		x.printf("Item index: %s carries the retired id %s; it gets a new one", o.path, cur)
		return w.retag(o)
	}
	prev := w.seen[cur]
	if prev == nil {
		return cur
	}
	if found && w.known[cur] == (inodeKey{o.dev, o.ino}) && (prev.dev != o.dev || prev.ino != o.ino) {
		w.reassign(prev)
		return cur
	}
	x.printf("Item index: %s carries the id %s of %s; it gets a new one", o.path, cur, prev.path)
	w.res.Duplicates++
	return w.retag(o)
}

// restoreID gives an item that carries no ID the one the index holds for the
// item at its place: the live row, not met yet, at the same parent and name
// that is of the same kind (for the root of a trashed tree, the trash row of
// the same trash item). It is how the IDs come back after the attributes were
// lost (a copy to another file system, a restore from a backup that dropped
// them). The ID is written to the item again.
//
// Only when every mark was lost (xattrsLost) is the name enough: the inodes
// cannot be compared then. In any other walk the item must also be the inode
// the row was last seen on, because a file moved away outside the API leaves
// its name to a new file, and the moved one still carries the ID.
func (w *walker) restoreID(o *occ) (string, bool) {
	var row Item
	var ok bool
	var err error
	if o.state == StateTrash {
		row, ok, err = w.x.TrashItem(o.trashID)
	} else {
		row, ok, err = w.x.Child(o.parentID, o.name)
	}
	if err != nil || !ok || row.IsDir != o.isDir || row.ID == w.x.rootID || w.seen[row.ID] != nil {
		return "", false
	}
	known := inodeKey{row.Dev, row.Ino}
	if !w.x.xattrsLost && known != (inodeKey{o.dev, o.ino}) {
		return "", false
	}
	if err := w.x.WriteID(o.path, row.ID); err != nil {
		if !errors.Is(err, ErrXattrUnsupported) {
			w.x.printf("Item index: could not give %s back its id: %v", o.path, err)
		}
		return "", false
	}
	// Remember the inode before the batch rewrites the row: an item met later
	// that carries this ID in its attribute and is that inode is the owner.
	if _, had := w.known[row.ID]; !had {
		w.known[row.ID] = known
	}
	w.res.Tagged++
	return row.ID, true
}

// retag gives o a new ID and writes it to the item.
func (w *walker) retag(o *occ) string {
	id := w.x.newID()
	if err := w.x.WriteID(o.path, id); err != nil {
		if !errors.Is(err, ErrXattrUnsupported) {
			w.x.printf("Item index: could not tag %s: %v", o.path, err)
		}
		return w.indexOnlyIDFresh(o, id)
	}
	w.res.Tagged++
	return id
}

// indexOnlyID is the ID of an item that cannot carry one: the row that already
// stands for this inode at this name, or for this inode where it was before an
// outside rename, else a new one.
func (w *walker) indexOnlyID(o *occ) string {
	if row, ok, _ := w.x.Child(o.parentID, o.name); ok && row.Dev == o.dev && row.Ino == o.ino && row.IsDir == o.isDir && w.seen[row.ID] == nil {
		return row.ID
	}
	if rows, err := w.x.ByInode(o.dev, o.ino); err == nil {
		for _, row := range rows {
			if row.IsDir == o.isDir && w.seen[row.ID] == nil && row.ID != w.x.rootID {
				return row.ID
			}
		}
	}
	return w.indexOnlyIDFresh(o, w.x.newID())
}

func (w *walker) indexOnlyIDFresh(_ *occ, id string) string {
	w.res.Tagged++
	return id
}

// reassign gives the item prev, which the walk met first, a new ID because a
// later one turned out to be the owner of the old one.
func (w *walker) reassign(prev *occ) {
	x := w.x
	old := prev.id
	id := x.newID()
	if err := x.WriteID(prev.path, id); err != nil {
		x.printf("Item index: could not give %s a new id: %v", prev.path, err)
		return
	}
	x.printf("Item index: %s carries the id %s of another item; it gets a new one", prev.path, old)
	w.res.Duplicates++
	prev.id = id
	w.seen[id] = prev
	delete(w.seen, old)
	if err := x.PutAll([]Item{prev.item()}); err != nil {
		w.failed = err
	}
	if len(prev.kids) > 0 {
		ids := make([]string, 0, len(prev.kids))
		for _, k := range prev.kids {
			k.parentID = id
			ids = append(ids, k.id)
		}
		if err := x.reparent(id, ids); err != nil {
			w.failed = err
		}
	}
}

// reparent points the rows ids at the folder parentID.
func (x *Index) reparent(parentID string, ids []string) error {
	x.wmu.Lock()
	defer x.wmu.Unlock()
	tx, err := x.db.Begin()
	if err != nil {
		return fmt.Errorf("writing the item index: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	for _, id := range ids {
		if _, err := tx.Exec(`UPDATE items SET parent_id = ? WHERE id = ?`, parentID, id); err != nil {
			return fmt.Errorf("writing the item index: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("writing the item index: %w", err)
	}
	return nil
}
