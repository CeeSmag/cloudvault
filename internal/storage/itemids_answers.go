package storage

import (
	"io/fs"
	"os"
	"path/filepath"

	"cloudvault/internal/storage/itemindex"
)

// ItemRef is what an answer or an event says about where an item is in the
// ID tree: its ID and the ID of the folder holding it. Both are empty while
// item IDs are off, for an item that has none (a symbolic link) and for what
// is never tracked (the trash, .cache, temp files, OS junk); the storage root
// has no ParentID.
type ItemRef struct {
	ID       string
	ParentID string
}

// ItemRefAt returns the IDs of the item at relPath, giving it an ID and a row
// when the index does not know it yet. It never fails: an item that cannot be
// given an ID is answered without one.
func (s *Storage) ItemRefAt(relPath string) ItemRef {
	x := s.ix()
	if x == nil {
		return ItemRef{}
	}
	full, err := s.SafePath(relPath)
	if err != nil {
		return ItemRef{}
	}
	return s.refAt(x, full)
}

// refAt is ItemRefAt for an absolute path. The common case (the index knows
// the item, and agrees with the disk about its name and parent) is read-only;
// otherwise the item is looked at under the namespace lock, so that the row it
// writes cannot interleave with a rename.
func (s *Storage) refAt(x *itemindex.Index, full string) ItemRef {
	full = filepath.Clean(full)
	if full == s.rootDir {
		return ItemRef{ID: x.RootID()}
	}
	if !s.tracked(full) {
		return ItemRef{}
	}
	if ref, ok := s.knownRef(x, full); ok {
		return ref
	}
	s.nsMu.Lock()
	defer s.nsMu.Unlock()
	id := s.itemID(x, full, true)
	if id == "" {
		return ItemRef{}
	}
	id = s.settleCopy(x, full, id)
	arr := s.arrivalOf(x, full, id)
	s.idxPlaceAs(full, id)
	s.announceArrival(arr, full, id)
	if row, found, err := x.Get(id); err == nil && found && row.State == itemindex.StateLive {
		return ItemRef{ID: id, ParentID: row.ParentID}
	}
	return ItemRef{}
}

// settleCopy is rule 7 of the plan for an item met by a listing: if it carries
// the ID of another inode that is still where the index has it (a `cp -a` made
// on the server machine), the ID stays with that one and this item gets a new
// ID. Otherwise id is returned: a stranger with an unknown ID, a move the
// rescan has not seen yet, a second name of a hard link.
func (s *Storage) settleCopy(x *itemindex.Index, full, id string) string {
	row, found, err := x.Get(id)
	if err != nil || !found {
		return id
	}
	if row.State == itemindex.StateGone || row.State == itemindex.StateTrash {
		// retired, or the trash's: a stranger that carries a copied mark
		return s.idxTagFresh(full)
	}
	if row.State != itemindex.StateLive {
		return id
	}
	if row.Name == filepath.Base(full) && row.ParentID == s.itemID(x, filepath.Dir(full), false) {
		return id
	}
	fi, err := os.Lstat(full)
	if err != nil {
		return id
	}
	if dev, ino := itemindex.StatIDs(fi); row.Dev == dev && row.Ino == ino {
		return id
	}
	if _, there, _ := s.rowStillThere(x, row); there {
		return s.idxTagFresh(full)
	}
	return id
}

// An answer that reads (a listing, properties, stat, tree, search) may meet an
// item the index has down somewhere else: one that came back from lost, one
// that was moved outside the API and not seen by the rescan yet, one that took
// the name of another. It writes the row, which changes what the index says, so
// it must also say it in the feed (the rescan would not: the listing is the
// baseline it compares with). The caller holds nsMu; the row is written before
// the event, as everywhere.
type arrival struct {
	back       bool // a lost row, or one whose old place cannot be told, is live again
	moved      bool // the item is gone from its old place
	fromRel    string
	fromParent string
	parentID   string
	replaced   *itemindex.Item // the live row that held the name
}

// arrivalOf works out what placing id at full will change. It writes nothing
// but the row of the folder above, if that was missing.
func (s *Storage) arrivalOf(x *itemindex.Index, full, id string) (a arrival) {
	a.parentID = s.dirRow(x, filepath.Dir(full))
	if a.parentID == "" {
		return a
	}
	if occ, ok, err := x.Child(a.parentID, filepath.Base(full)); err == nil && ok && occ.ID != id {
		a.replaced = &occ
	}
	row, found, err := x.Get(id)
	if err != nil || !found {
		return a
	}
	switch {
	case row.State == itemindex.StateLost:
		a.back = true
	case row.State == itemindex.StateLive && (row.ParentID != a.parentID || row.Name != filepath.Base(full)):
		rel, there, known := s.rowStillThere(x, row)
		switch {
		case there: // a second name of a hard link: the row stays as step 3 had it
		case known:
			a.moved, a.fromRel, a.fromParent = true, rel, row.ParentID
		default:
			a.back = true
		}
	}
	return a
}

// announceArrival records the events for arr after the row was written: a
// remove of the item whose name was taken, then an add (back) or a rename
// (moved) of the item that arrived.
func (s *Storage) announceArrival(a arrival, full, id string) {
	if a.parentID == "" || (!a.back && !a.moved && a.replaced == nil) {
		return
	}
	rel, ok := s.journalPath(full)
	if !ok {
		return
	}
	info, err := os.Stat(full)
	if err != nil {
		return
	}
	if r := a.replaced; r != nil {
		s.emitAnswer(ChangeEvent{Op: OpRemove, Path: rel, IsDir: r.IsDir, Size: r.Size, MtimeMs: r.MtimeNs / 1e6, ID: r.ID, ParentID: a.parentID})
	}
	ev := eventFor(OpAdd, rel, info)
	ev.ID, ev.ParentID = id, a.parentID
	if a.moved {
		ev.Op, ev.From, ev.FromParentID = OpRename, a.fromRel, a.fromParent
	}
	s.emitAnswer(ev)
}

// knownRef answers from the item's ID and the index, without writing: the item
// must carry an ID whose live row has the item's name and sits in the folder
// the disk says holds it.
func (s *Storage) knownRef(x *itemindex.Index, full string) (ItemRef, bool) {
	id := s.itemID(x, full, false)
	if id == "" {
		return ItemRef{}, false
	}
	row, found, err := x.Get(id)
	if err != nil || !found || row.State != itemindex.StateLive || row.Name != filepath.Base(full) {
		return ItemRef{}, false
	}
	if row.ParentID != s.itemID(x, filepath.Dir(full), false) {
		return ItemRef{}, false
	}
	return ItemRef{ID: id, ParentID: row.ParentID}, true
}

// eventRef is the IDs an event for the item at full carries: only what the
// index already holds (events never write rows), so an event never names an ID
// the index does not have. Empty for an item the index does not know, such as
// one that appeared outside the API and was not met yet (the rescan gives such an
// item its row before it records the event: rescan_ids.go).
func (s *Storage) eventRef(full string) ItemRef {
	x := s.ix()
	if x == nil {
		return ItemRef{}
	}
	full = filepath.Clean(full)
	id := s.itemID(x, full, false)
	if id == "" {
		return ItemRef{}
	}
	row, found, err := x.Get(id)
	if err != nil || !found || row.State != itemindex.StateLive {
		return ItemRef{}
	}
	return ItemRef{ID: id, ParentID: row.ParentID}
}

// refOf pairs the ID an item has (read before a change takes it away: a remove
// event names it) with the ID of the folder holding the item at full. With
// create the folder is given an ID and a row if it has none; the caller holds
// nsMu then.
func (s *Storage) refOf(id, full string, create bool) ItemRef {
	x := s.ix()
	if x == nil || id == "" {
		return ItemRef{}
	}
	return ItemRef{ID: id, ParentID: s.parentIDOf(x, full, create)}
}

// parentIDOf is the ID of the folder holding full.
func (s *Storage) parentIDOf(x *itemindex.Index, full string, create bool) string {
	dir := filepath.Dir(filepath.Clean(full))
	if create {
		return s.dirRow(x, dir)
	}
	return s.itemID(x, dir, false)
}

// dirIDs hands out the IDs of the entries of one folder for a listing: the
// folder's rows are read with one query, and an entry whose row agrees with
// the disk (same kind and inode) costs nothing more. An entry the index does
// not know, or no longer agrees with, is looked at on its own (refAt), which
// also gives it its row. It is nil while item IDs are off.
type dirIDs struct {
	s       *Storage
	x       *itemindex.Index
	dirFull string
	loaded  bool
	id      string
	rows    map[string]itemindex.Item
}

func (s *Storage) newDirIDs(dirFull string) *dirIDs {
	x := s.ix()
	if x == nil {
		return nil
	}
	return &dirIDs{s: s, x: x, dirFull: filepath.Clean(dirFull)}
}

func (d *dirIDs) load() {
	d.loaded = true
	d.id = d.s.refAt(d.x, d.dirFull).ID
	if d.id == "" {
		return
	}
	kids, err := d.x.Children(d.id)
	if err != nil {
		return
	}
	d.rows = make(map[string]itemindex.Item, len(kids))
	for _, k := range kids {
		d.rows[k.Name] = k
	}
}

// of returns the IDs of the entry called name, whose metadata is st (isLink:
// the entry is a symbolic link, which has no ID).
func (d *dirIDs) of(name string, st os.FileInfo, isLink bool) (id, parentID string) {
	if d == nil || isLink {
		return "", ""
	}
	if !d.loaded {
		d.load()
	}
	if d.id == "" {
		return "", ""
	}
	if row, ok := d.rows[name]; ok && row.IsDir == st.IsDir() {
		if dev, ino := itemindex.StatIDs(st); row.Dev == dev && row.Ino == ino {
			return row.ID, d.id
		}
	}
	ref := d.s.refAt(d.x, filepath.Join(d.dirFull, name))
	return ref.ID, ref.ParentID
}

// isSymlink reports whether a directory entry is a symbolic link.
func isSymlink(e fs.DirEntry) bool { return e.Type()&fs.ModeSymlink != 0 }

// placedRef is the ref of the item the operation just placed at full with the
// ID id, for the answer of that operation. The caller holds nsMu and has
// written the row. The ID is the one the operation used; the parent comes from
// the row. "" when IDs are off or the item has none.
func (s *Storage) placedRef(full, id string) ItemRef {
	x := s.ix()
	if x == nil || id == "" {
		return ItemRef{}
	}
	if row, found, err := x.Get(id); err == nil && found && row.State == itemindex.StateLive {
		return ItemRef{ID: id, ParentID: row.ParentID}
	}
	return ItemRef{ID: id}
}
