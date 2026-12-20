package storage

import (
	"os"
	"strconv"
	"sync"
	"time"

	"cloudvault/internal/storage/itemindex"
)

// Catching up from the index (`feed-catchup`, step 6 of ITEM_IDS_PLAN.md).
//
// The change journal keeps the latest 50,000 events. A client older than that
// used to get `reset` and list everything again. The index can say what changed
// since any older position as well: every row has changed_seq, the journal seq
// of the last event about that item (written by emitEvent, right after the event
// is numbered). Rows with changed_seq > since are the items that changed after
// the client's position, and a short event is made for each from where the row
// is now.
//
// That only works while every event since the position has reached a row. The
// floor is the lowest position the index can answer for; it is raised, never
// lowered, whenever that stops being true:
//
//	an event for a tracked path that carries no ID (a symbolic link, the rescan
//	  while the index was not ready), or whose row could not be stamped
//	rows were purged (their changed_seq is gone with them)
//	events were recorded while the index was not open (a run without it)
//	the index was rebuilt by a walk
//
// and it is meaningful only for one journal epoch: changed_seq numbers of an
// earlier epoch would collide with the new ones, so a new epoch clears them.
// The state lives in the index's meta table (catchup_epoch, catchup_floor,
// catchup_close_seq) so that it survives a restart.

const (
	metaCatchupEpoch = "catchup_epoch"
	metaCatchupFloor = "catchup_floor"
	// metaCatchupClose is the journal seq at the moment the index was closed
	// cleanly; if the journal is at the same seq when the index is opened again,
	// no event was recorded in between.
	metaCatchupClose = "catchup_close_seq"
)

// catchupState is the part of Storage that belongs to the catch-up.
type catchupState struct {
	// stampMu makes "numbered" and "stamped" one step for a reader: emitEvent
	// holds it from Journal.Append until the row has its seq, and Catchup reads
	// the journal seq under it. Lock order: nsMu, stampMu, mu, the index's lock.
	stampMu sync.Mutex
	mu      sync.Mutex
	epoch   string // the journal epoch the row numbers belong to
	floor   int64
}

// catchupOpen settles the catch-up state when the index is opened. The journal
// is open already (its epoch and seq are final for this run).
func (s *Storage) catchupOpen(x *itemindex.Index) {
	epoch, seq := s.Journal().State()
	s.catch.mu.Lock()
	defer s.catch.mu.Unlock()
	floor, _ := strconv.ParseInt(x.Meta(metaCatchupFloor), 10, 64)
	switch {
	case x.Meta(metaCatchupEpoch) != epoch:
		// a new epoch (or a fresh index): the old numbers mean nothing
		if err := x.ClearChangedSeq(); err != nil {
			s.indexLog(x, "could not clear the change numbers", err)
		}
		floor = seq
	case x.Meta(metaCatchupClose) != strconv.FormatInt(seq, 10):
		// events were recorded while the index was not looking (or it was not
		// closed cleanly): the rows lack them
		floor = max(floor, seq)
	}
	s.catch.epoch, s.catch.floor = epoch, floor
	s.catchupSave(x)
	// If this run ends without a clean close, the next one must not take the old
	// value for continuity.
	if err := x.SetMeta(metaCatchupClose, ""); err != nil {
		s.indexLog(x, "could not write the catch-up state", err)
	}
}

// catchupSave writes epoch and floor to the index; the caller holds catch.mu.
func (s *Storage) catchupSave(x *itemindex.Index) {
	if err := x.SetMeta(metaCatchupEpoch, s.catch.epoch); err != nil {
		s.indexLog(x, "could not write the catch-up state", err)
		return
	}
	if err := x.SetMeta(metaCatchupFloor, strconv.FormatInt(s.catch.floor, 10)); err != nil {
		s.indexLog(x, "could not write the catch-up state", err)
	}
}

// catchupClose records where the journal is as the index is closed.
func (s *Storage) catchupClose(x *itemindex.Index, seq int64) {
	if err := x.SetMeta(metaCatchupClose, strconv.FormatInt(seq, 10)); err != nil {
		s.indexLog(x, "could not write the catch-up state", err)
	}
}

// raiseCatchupFloor makes the index refuse catch-ups for positions below seq.
func (s *Storage) raiseCatchupFloor(x *itemindex.Index, seq int64) {
	s.catch.mu.Lock()
	defer s.catch.mu.Unlock()
	if seq <= s.catch.floor {
		return
	}
	s.catch.floor = seq
	s.catchupSave(x)
}

// catchupJournalReplaced is called when the journal is replaced while the index
// is open (OpenJournal after OpenIndex): the numbers are those of another epoch.
func (s *Storage) catchupJournalReplaced() {
	if x := s.ix(); x != nil {
		s.catchupOpen(x)
	}
}

// noteCatchup runs after an event was numbered: it stamps the row of the item
// the event is about, or raises the floor when it cannot.
func (s *Storage) noteCatchup(ev ChangeEvent) {
	x := s.ix()
	if x == nil {
		return
	}
	if ev.ID == "" {
		// An event for a path the index has no ID for. While the index is being
		// rebuilt the walk raises the floor when it ends.
		if x.Ready() {
			s.raiseCatchupFloor(x, ev.Seq)
		}
		return
	}
	if err := x.SetChangedSeq(ev.Seq, ev.ID); err != nil {
		s.indexLog(x, "could not stamp an item with its change number", err)
		s.raiseCatchupFloor(x, ev.Seq)
	}
}

// purgeRetiredIDsAt forgets the IDs retired more than 30 days before now. The
// rows it deletes can no longer be named by a catch-up, so the floor goes up to
// their highest change number.
func (s *Storage) purgeRetiredIDsAt(now time.Time) {
	x := s.ix()
	if x == nil {
		return
	}
	n, top, err := x.PurgeGoneSeq(now)
	if err != nil {
		s.indexLog(x, "could not forget old retired ids", err)
	}
	if n > 0 {
		s.raiseCatchupFloor(x, top)
	}
}

// CatchupResult is what Catchup answers.
type CatchupResult struct {
	// Seq is where the client continues in the journal: the last event's number
	// when More, else the journal seq read before the rows were.
	Seq    int64
	Events []ChangeEvent
	More   bool
}

// Catchup answers a client whose position since is older than the journal's
// ring from the index: one event per item that changed after since, in the
// order of its last change. The answer's Seq when nothing is left is the
// journal's seq read here, before the rows, under stampMu: every event up to it
// has its row stamped, so a client that continues from the ring after it misses
// nothing. ok is false when the index cannot
// answer: IDs off, a rebuild running, another epoch, or since below the floor.
func (s *Storage) Catchup(epoch string, since int64, limit int) (res CatchupResult, ok bool, err error) {
	x := s.ix()
	if x == nil || !x.Ready() {
		return CatchupResult{}, false, nil
	}
	if jepoch, _ := s.Journal().State(); epoch == "" || epoch != jepoch {
		return CatchupResult{}, false, nil
	}
	if !s.catchupCan(epoch, since) {
		return CatchupResult{}, false, nil
	}
	s.catch.stampMu.Lock()
	_, journalSeq := s.Journal().State()
	s.catch.stampMu.Unlock()
	rows, more, err := x.ChangedSince(since, limit)
	if err != nil {
		return CatchupResult{}, false, err
	}
	res.Events = make([]ChangeEvent, 0, len(rows))
	root := x.RootID()
	parents := make(map[string]parentChain, 16)
	parents[root] = parentChain{rel: "", whole: true, live: true}
	for _, row := range rows {
		if row.ID == root {
			continue
		}
		if ev, ok := s.catchupEvent(x, root, row, parents); ok {
			res.Events = append(res.Events, ev)
		}
	}
	// The floor may have been raised while the rows were read.
	if !x.Ready() || !s.catchupCan(epoch, since) {
		return CatchupResult{}, false, nil
	}
	res.More = more
	res.Seq = journalSeq
	if more && len(rows) > 0 {
		res.Seq = rows[len(rows)-1].ChangedSeq
	}
	return res, true, nil
}

// catchupCan reports whether the index can answer for position since of epoch.
func (s *Storage) catchupCan(epoch string, since int64) bool {
	s.catch.mu.Lock()
	defer s.catch.mu.Unlock()
	return s.catch.epoch == epoch && since >= s.catch.floor
}

type parentChain struct {
	rel   string
	whole bool
	live  bool
}

func resolveParentChain(x *itemindex.Index, root, parentID string, cache map[string]parentChain) parentChain {
	if parentID == "" {
		return parentChain{}
	}
	if p, ok := cache[parentID]; ok {
		return p
	}
	chain, found, err := x.Chain(parentID)
	if err != nil || !found {
		cache[parentID] = parentChain{}
		return parentChain{}
	}
	top := chain[len(chain)-1]
	whole := top.ID == root && top.ParentID == ""
	// Populate cache from top down so sibling subtrees reuse ancestor paths.
	curRel := ""
	curLive := top.State == itemindex.StateLive
	if whole {
		cache[top.ID] = parentChain{rel: "", whole: true, live: curLive}
	}
	for i := len(chain) - 2; i >= 0; i-- {
		c := chain[i]
		if c.State != itemindex.StateLive {
			curLive = false
		}
		if whole {
			curRel += "/" + c.Name
		}
		cache[c.ID] = parentChain{rel: curRel, whole: whole, live: curLive}
	}
	return cache[parentID]
}

// catchupEvent makes the event for one changed row from where the row is now:
// an add with the current path for an item that is in the folder tree, a remove
// for one that is gone, lost or in the trash (or below such a folder), with the
// last path the row's parents still give.
func (s *Storage) catchupEvent(x *itemindex.Index, root string, row itemindex.Item, parents map[string]parentChain) (ChangeEvent, bool) {
	p := resolveParentChain(x, root, row.ParentID, parents)
	whole := p.whole
	live := p.live && row.State == itemindex.StateLive
	rel := ""
	if whole {
		if p.rel == "" {
			rel = "/" + row.Name
		} else {
			rel = p.rel + "/" + row.Name
		}
	}
	ev := ChangeEvent{
		Seq: row.ChangedSeq, Path: rel, IsDir: row.IsDir, Size: row.Size,
		MtimeMs: row.MtimeNs / int64(time.Millisecond), ID: row.ID, ParentID: row.ParentID,
	}
	if !(live && whole) {
		ev.Op = OpRemove
		return ev, true
	}
	ev.Op = OpAdd
	// size, time and ETag as the item is now (the row may lag behind the disk)
	if full, err := s.SafePath(rel); err == nil {
		if info, err := os.Lstat(full); err == nil {
			now := eventFor(OpAdd, rel, info)
			now.Seq, now.ID, now.ParentID = ev.Seq, ev.ID, ev.ParentID
			return now, true
		}
	}
	return ev, true
}
