package storage

import (
	"context"
	"errors"
	"os"
	"path"
	"path/filepath"
	"strings"

	"cloudvault/internal/storage/itemindex"
)

// With item IDs on, what the rescan finds outside the API carries IDs (see
// ITEM_IDS_PLAN.md, step 4):
//
//   - an item that shows up under an ID the index knows live elsewhere, and is
//     gone from there, is ONE rename event with that ID (a moved folder too: the
//     rows below it point at the folder's ID, and the snapshots follow);
//   - an item that is missing is NOT retired: its row becomes lost and the
//     remove carries its ID. If the ID shows up again the row is live again and
//     that is an add with the same ID (the remove was already sent);
//   - a new item gets an ID (the mark changes the file's ctime, not its mtime, so
//     its ETag stays) and a row, and an add;
//   - a copy that carries the mark of an item the index knows elsewhere (cp -a)
//     gets a new ID; a file replaced by rename-over is a remove of the old ID
//     and an add of the new one.
//
// A remove and the add that it pairs with can be found in different folders, so
// the removes of a round are held back until every folder was read. The rows are
// written under nsMu before the event is recorded: an event never names an ID
// the index lacks. While the index is not ready (a walk is running) the rescan
// works as it always did and its events carry no IDs.

// rescanRound is the state of one RescanOnce round that works with IDs.
type rescanRound struct {
	x       *itemindex.Index // nil: no IDs in this round
	removes []rescanRemove
}

// rescanRemove is a removal found in a folder, held back until the round's
// adds were seen.
type rescanRemove struct {
	dir  string // the folder the entry was in; the folder itself for dirGone
	name string
	old  snapEntry
	// dirGone: the watched folder itself no longer exists.
	dirGone bool
}

func (s *Storage) newRescanRound() *rescanRound {
	rd := &rescanRound{}
	if x := s.ix(); x != nil && x.Ready() {
		rd.x = x
	}
	return rd
}

// placeKind says what the index knows about the item found at a place.
type placeKind int

const (
	placeNew   placeKind = iota // an item the index has no row for (or a copy)
	placeSame                   // the index already has this item here
	placeMoved                  // the item came from another place that is gone
	placeBack                   // a lost item (or one whose old place is unknown) is found again
)

type rescanPlacement struct {
	kind placeKind
	id   string
	from itemindex.Item // placeMoved: the row before the move
	// fromRel is where it was.
	fromRel string
}

// rescanStale reports whether the API changed the entry after the rescan began
// reading its folder (or the folder is not watched any more): then this round
// leaves it alone.
func (s *Storage) rescanStale(dir, name string, genBefore uint64) bool {
	sn := &s.snap
	sn.mu.Lock()
	defer sn.mu.Unlock()
	ds := sn.dirs[dir]
	if ds == nil {
		return true
	}
	e, had := ds.entries[name]
	return had && e.gen > genBefore
}

// rescanApplyID records an add or a change that the rescan found, with IDs. It
// returns how many events it recorded.
func (s *Storage) rescanApplyID(rd *rescanRound, dir string, f pendingScan, genBefore uint64) int {
	x := rd.x
	rel := path.Join(dir, f.name)
	full := filepath.Join(s.rootDir, filepath.FromSlash(rel))
	if _, ok := s.journalPath(full); !ok {
		return 0
	}
	s.nsMu.Lock()
	defer s.nsMu.Unlock()
	if s.rescanStale(dir, f.name, genBefore) {
		return 0
	}
	lst, err := os.Lstat(full)
	if err != nil {
		return 0 // gone again: the next round sees it
	}
	info, err := os.Stat(full)
	if err != nil {
		return 0
	}
	plain := func() int { // no ID to give: as before
		s.recordRaw("", f.op, full, info)
		return 1
	}
	if !(lst.IsDir() || lst.Mode().IsRegular()) {
		return plain() // a symbolic link or special file has no ID
	}
	dirID := s.dirRow(x, filepath.Dir(full))
	if dirID == "" {
		return plain()
	}

	// A name that was in the snapshot may now hold another item (an editor's
	// rename-over, a `mv b a`): the old one is removed, the new one is added.
	var here itemindex.Item
	var hereKnown bool
	if f.op == OpChange {
		here, hereKnown, _ = x.Child(dirID, f.name)
		if hereKnown && s.sameItem(x, full, lst, here) {
			return s.rescanChanged(x, full, rel, info, lst, here, dirID)
		}
	}

	pl := s.rescanPlace(x, full, lst, dirID)
	if pl.id == "" || !s.rescanPut(x, full, lst, &pl, dirID) {
		return plain()
	}
	if pl.kind == placeNew {
		s.scheduleIDSync() // the mark was written to an item that existed
	}
	return s.emitRescanPlaced(rel, dirID, f, info, here, hereKnown, pl)
}

func (s *Storage) emitRescanPlaced(rel, dirID string, f pendingScan, info os.FileInfo, here itemindex.Item, hereKnown bool, pl rescanPlacement) int {
	n := 0
	if hereKnown && here.ID != pl.id {
		s.emit(ChangeEvent{Op: OpRemove, Path: rel, IsDir: f.old.isDir, Size: f.old.size, MtimeMs: f.old.mtimeMs, ID: here.ID, ParentID: dirID})
		n++
	}
	ev := eventFor(f.op, rel, info)
	ev.ID, ev.ParentID = pl.id, dirID
	switch {
	case pl.kind == placeMoved:
		ev.Op, ev.From, ev.FromParentID = OpRename, pl.fromRel, pl.from.ParentID
	case f.op == OpChange && hereKnown:
		ev.Op = OpAdd // the old item was removed above
	}
	s.emit(ev)
	return n + 1
}

// rescanChanged records a change of an item the index knows at this place.
func (s *Storage) rescanChanged(x *itemindex.Index, full, rel string, info, lst os.FileInfo, row itemindex.Item, dirID string) int {
	dev, ino := itemindex.StatIDs(lst)
	if row.Dev != dev || row.Ino != ino || row.Size != lst.Size() || row.MtimeNs != lst.ModTime().UnixNano() {
		// same item on another inode (a tool that keeps the mark) or changed
		// in place: the row follows
		if x.Durable() {
			if cur, err := x.ReadID(full); err != nil || cur != row.ID {
				s.idxTagAs(full, row.ID)
			}
		}
		row.Size, row.MtimeNs, row.Dev, row.Ino = lst.Size(), lst.ModTime().UnixNano(), dev, ino
		if _, err := x.Put(row); err != nil {
			s.indexLog(x, "could not record "+rel, err)
		}
	}
	ev := eventFor(OpChange, rel, info)
	ev.ID, ev.ParentID = row.ID, dirID
	s.emit(ev)
	return 1
}

// sameItem reports whether the item at full (looked at as lst) is the one the
// row stands for: it carries the row's ID, or (no ID on it) it is on the inode
// the row was last seen on.
func (s *Storage) sameItem(x *itemindex.Index, full string, lst os.FileInfo, row itemindex.Item) bool {
	if row.IsDir != lst.IsDir() {
		return false
	}
	if x.Durable() {
		switch id, err := x.ReadID(full); {
		case err == nil:
			return id == row.ID
		case !errors.Is(err, itemindex.ErrNoID) && !errors.Is(err, itemindex.ErrXattrUnsupported):
			return false
		}
	}
	dev, ino := itemindex.StatIDs(lst)
	return row.Dev == dev && row.Ino == ino
}

// rescanPlace decides which ID the item at full has and what its arrival
// means. It gives a new item its ID (written to the item when the file system
// allows) but writes no row: rescanPut does.
func (s *Storage) rescanPlace(x *itemindex.Index, full string, lst os.FileInfo, dirID string) rescanPlacement {
	if x.Durable() {
		switch id, err := x.ReadID(full); {
		case err == nil:
			return s.placeByID(x, full, lst, dirID, id)
		case errors.Is(err, itemindex.ErrNoID):
			// no mark: a new inode, whatever name it has (an inode number alone
			// proves nothing here, numbers are reused)
			return rescanPlacement{kind: placeNew, id: s.itemID(x, full, true)}
		}
		// this item cannot hold a mark: by inode, like a file system without them
	}
	return s.placeByInode(x, full, lst, dirID)
}

func (s *Storage) placeByID(x *itemindex.Index, full string, lst os.FileInfo, dirID, id string) rescanPlacement {
	row, found, err := x.Get(id)
	if err != nil {
		s.indexLog(x, "could not read an item", err)
		return rescanPlacement{}
	}
	switch {
	case !found:
		return rescanPlacement{kind: placeNew, id: id} // marked by something we did not see (a restored backup)
	case row.State == itemindex.StateGone, row.State == itemindex.StateTrash, row.IsDir != lst.IsDir():
		// retired, or the trash's: this one is a stranger with a copied mark
		return rescanPlacement{kind: placeNew, id: s.idxTagFresh(full)}
	case row.State == itemindex.StateLost:
		return rescanPlacement{kind: placeBack, id: id}
	}
	if row.ParentID == dirID && row.Name == filepath.Base(full) {
		return rescanPlacement{kind: placeSame, id: id}
	}
	dev, ino := itemindex.StatIDs(lst)
	fromRel, there, known := s.rowStillThere(x, row)
	switch {
	case there && row.Dev == dev && row.Ino == ino:
		// the same inode under a second name: a hard link. Its ID lives in the
		// index only; the mark belongs to the first name.
		return rescanPlacement{kind: placeNew, id: x.NewID()}
	case there:
		// two inodes with one ID (cp -a): the one the index knows keeps it
		return rescanPlacement{kind: placeNew, id: s.idxTagFresh(full)}
	case !known:
		return rescanPlacement{kind: placeBack, id: id}
	}
	return rescanPlacement{kind: placeMoved, id: id, from: row, fromRel: fromRel}
}

// placeByInode is placeByID for an item that carries no mark and cannot take
// one: the inode it is on stands for the item (rule 8 of the plan).
func (s *Storage) placeByInode(x *itemindex.Index, full string, lst os.FileInfo, dirID string) rescanPlacement {
	dev, ino := itemindex.StatIDs(lst)
	rows, err := x.ByInode(dev, ino)
	if err != nil {
		s.indexLog(x, "could not read an item", err)
		return rescanPlacement{}
	}
	var cand *itemindex.Item
	for i, r := range rows {
		if r.State != itemindex.StateLive || r.IsDir != lst.IsDir() {
			continue
		}
		if r.ParentID == dirID && r.Name == filepath.Base(full) {
			return rescanPlacement{kind: placeSame, id: r.ID}
		}
		if cand == nil {
			cand = &rows[i]
		}
	}
	if cand != nil {
		fromRel, there, known := s.rowStillThere(x, *cand)
		switch {
		case there:
			return rescanPlacement{kind: placeNew, id: x.NewID()} // a hard link: the ID lives in the index only
		case !known:
			return rescanPlacement{kind: placeBack, id: cand.ID}
		}
		return rescanPlacement{kind: placeMoved, id: cand.ID, from: *cand, fromRel: fromRel}
	}
	if lost, err := x.LostByInode(dev, ino); err == nil {
		for _, r := range lost {
			if r.IsDir == lst.IsDir() {
				return rescanPlacement{kind: placeBack, id: r.ID}
			}
		}
	}
	return rescanPlacement{kind: placeNew, id: x.NewID()}
}

// rowStillThere says where the index puts the item of row and whether it is
// still there. known is false when the place cannot be worked out (a folder
// above it is lost or in the trash).
func (s *Storage) rowStillThere(x *itemindex.Index, row itemindex.Item) (rel string, there, known bool) {
	chain, ok, err := x.Chain(row.ID)
	if err != nil || !ok || len(chain) < 2 || chain[len(chain)-1].ParentID != "" {
		return "", false, false
	}
	parts := make([]string, 0, len(chain))
	for i := len(chain) - 2; i >= 0; i-- { // the last element is the root
		if chain[i].State != itemindex.StateLive {
			return "", false, false
		}
		parts = append(parts, chain[i].Name)
	}
	rel = "/" + strings.Join(parts, "/")
	full := filepath.Join(s.rootDir, filepath.FromSlash(rel))
	fi, err := os.Lstat(full)
	if err != nil || fi.IsDir() != row.IsDir {
		return rel, false, true
	}
	if id, err := x.ReadID(full); err == nil && id == row.ID {
		return rel, true, true
	}
	dev, ino := itemindex.StatIDs(fi)
	return rel, row.Dev == dev && row.Ino == ino, true
}

// rescanPut writes the row of the item placed at full. A retired ID that was
// carried in from outside is replaced by a new one.
func (s *Storage) rescanPut(x *itemindex.Index, full string, lst os.FileInfo, pl *rescanPlacement, dirID string) bool {
	dev, ino := itemindex.StatIDs(lst)
	for attempt := 0; attempt < 2; attempt++ {
		_, err := x.Put(itemindex.Item{
			ID: pl.id, ParentID: dirID, Name: filepath.Base(full), IsDir: lst.IsDir(),
			Size: lst.Size(), MtimeNs: lst.ModTime().UnixNano(), Dev: dev, Ino: ino,
		})
		switch {
		case err == nil:
			return true
		case errors.Is(err, itemindex.ErrRetired) && attempt == 0 && pl.kind != placeMoved:
			pl.id = s.idxTagFresh(full)
		default:
			s.indexLog(x, "could not record "+s.ToRelPath(full), err)
			return false
		}
	}
	return false
}

// rescanFlushRemoves records the removals held back during the round. An item
// that was paired with an add in the meantime has had its snapshot entry
// updated by that event, and is skipped.
func (s *Storage) rescanFlushRemoves(ctx context.Context, rd *rescanRound) (events int) {
	for _, r := range rd.removes {
		if !s.waitIdle(ctx) {
			return events
		}
		events += s.rescanRemoveID(rd.x, r)
	}
	return events
}

func (s *Storage) rescanRemoveID(x *itemindex.Index, r rescanRemove) int {
	rel := path.Join(r.dir, r.name)
	if r.dirGone {
		rel = r.dir
	}
	full := filepath.Join(s.rootDir, filepath.FromSlash(rel))
	if _, ok := s.journalPath(full); !ok {
		return 0
	}
	s.nsMu.Lock()
	defer s.nsMu.Unlock()
	sn := &s.snap
	sn.mu.Lock()
	ds := sn.dirs[r.dir]
	valid := ds != nil
	if valid && !r.dirGone {
		e, had := ds.entries[r.name]
		valid = had && !e.gone && e.gen == r.old.gen
	}
	sn.mu.Unlock()
	if !valid {
		return 0 // the item was paired with an add, or the API dealt with it
	}
	if _, err := os.Lstat(full); err == nil {
		return 0 // back again: the next round compares it
	}
	ev := ChangeEvent{Op: OpRemove, Path: rel, IsDir: r.old.isDir, Size: r.old.size, MtimeMs: r.old.mtimeMs}
	if row, ok := s.rowAtRel(x, rel); ok {
		if _, err := x.Lose(row.ID); err != nil {
			s.indexLog(x, "could not record the loss of "+rel, err)
		}
		ev.ID, ev.ParentID = row.ID, row.ParentID
	}
	s.emit(ev)
	return 1
}

// rowAtRel finds the live row at rel by following the names down from the root,
// so it also works for an item that is no longer on the disk.
func (s *Storage) rowAtRel(x *itemindex.Index, rel string) (itemindex.Item, bool) {
	id := x.RootID()
	var row itemindex.Item
	for _, seg := range strings.Split(strings.Trim(rel, "/"), "/") {
		if seg == "" {
			continue
		}
		it, ok, err := x.Child(id, seg)
		if err != nil || !ok {
			return itemindex.Item{}, false
		}
		row, id = it, it.ID
	}
	return row, row.ID != ""
}
