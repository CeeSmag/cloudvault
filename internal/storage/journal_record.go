package storage

import (
	"os"
	"path/filepath"
	"strings"

	"cloudvault/internal/storage/journal"
)

// Change operations carried by ChangeEvent.Op.
const (
	OpAdd    = journal.OpAdd
	OpChange = journal.OpChange
	OpRemove = journal.OpRemove
	OpRename = journal.OpRename
)

// Defaults of the change journal (see JournalOptions).
const (
	DefaultJournalRing         = journal.DefaultRing
	DefaultJournalMaxFileBytes = journal.DefaultMaxFileBytes
	DefaultJournalFlush        = journal.DefaultFlush
	MaxJournalWaiters          = journal.MaxWaiters
)

// ErrJournalLocked means another process holds the journal file.
var ErrJournalLocked = journal.ErrLocked

// Aliases to the standalone internal/storage/journal package.
type (
	Journal        = journal.Log
	ChangeEvent    = journal.Event
	JournalOptions = journal.Options
	ReadResult     = journal.ReadResult
)

// NewJournal returns an empty in-memory journal with a new epoch.
func NewJournal(opts JournalOptions) *Journal { return journal.New(opts) }

// journalFileRel is where the persistent change journal lives, below the
// storage root. .cache is hidden from listings, left out of the storage
// totals and never journaled, like the upload spool next to it.
var journalFileRel = filepath.Join(".cache", "journal", "changes.log")

// Journal returns the change journal. Every mutation of the storage folder
// goes through record* below, so each one gets exactly one event.
func (s *Storage) Journal() *Journal { return s.journal.Load() }

// OpenJournal makes the change journal persistent (see Journal.OpenJournalFile).
// Call it once, right after New, in the process that serves the API: a second
// Storage on the same folder (the dashboard's) keeps a memory-only journal.
func (s *Storage) OpenJournal(opts JournalOptions) error {
	if opts.IsZero() {
		opts = s.journalOpts
	}
	if opts.LogWarn == nil {
		opts.LogWarn = s.emitWarn
	}
	if opts.LogDebug == nil {
		opts.LogDebug = s.emitDebug
	}
	j := NewJournal(opts)
	if err := j.OpenJournalFile(filepath.Join(s.rootDir, journalFileRel)); err != nil {
		return err
	}
	s.journal.Store(j)
	_, seq := j.State()
	s.dirSeq.reset(seq) // folder numbers older than this start are unknown
	s.catchupJournalReplaced()
	return nil
}

// JournalPath is the journal file of a persistent journal.
func (s *Storage) JournalPath() string { return filepath.Join(s.rootDir, journalFileRel) }

// WakeJournalWaiters makes the requests waiting on the change feed answer at
// once (see Journal.WakeWaiters). Call it first when the server shuts down.
func (s *Storage) WakeJournalWaiters() { s.Journal().WakeWaiters() }

// CloseJournal writes what is queued and marks the journal file closed.
func (s *Storage) CloseJournal() error { return s.Journal().Close() }

// journalPath turns an absolute path into the path events use, and reports
// false for what is never journaled: anything outside the root, the trash and
// .cache folders, upload/write temp files and OS junk (while its filter is on).
func (s *Storage) journalPath(full string) (string, bool) {
	full = filepath.Clean(full)
	if !IsWithin(full, s.rootDir) || IsWithin(full, s.trashDir) {
		return "", false
	}
	rel := s.ToRelPath(full)
	if rel == "/" {
		return rel, true
	}
	segs := strings.Split(rel[1:], "/")
	if segs[0] == ".trash" || segs[0] == ".cache" {
		return "", false
	}
	for _, seg := range segs {
		if isTempName(seg) || s.IsOSJunk(seg) {
			return "", false
		}
	}
	return rel, true
}

func eventFor(op, rel string, info os.FileInfo) ChangeEvent {
	ev := ChangeEvent{Op: op, Path: rel}
	if info != nil {
		ev.IsDir = info.IsDir()
		ev.Size = info.Size()
		ev.MtimeMs = info.ModTime().UnixMilli()
		if !ev.IsDir {
			ev.ETag = FileETag(info)
		}
	}
	return ev
}

// emit stores one event. It runs after the filesystem operation succeeded and
// before the caller answers its client.
func (s *Storage) emit(ev ChangeEvent) { s.emitEvent(ev, true) }

// emitAnswer stores an event that an answer to a read (a listing, properties)
// had to announce: the read found an item that came back or moved without the
// feed knowing. The answer being made already shows it, so the folder's listing
// in progress stays valid as the rescan's baseline.
func (s *Storage) emitAnswer(ev ChangeEvent) { s.emitEvent(ev, false) }

func (s *Storage) emitEvent(ev ChangeEvent, touch bool) {
	// Cached listings go first: a reader that sees this event's seq must not
	// still be told that its listing is unchanged.
	s.invalidateForEvent(ev)
	s.applySnapshots(ev, touch) // so the rescan does not find this change again
	// numbered and stamped as one step for a catch-up (see catchupState.stampMu)
	s.catch.stampMu.Lock()
	ev = s.Journal().Append(ev)
	if h := s.hooks.Load(); h != nil && h.AfterEventNumbered != nil {
		h.AfterEventNumbered(ev)
	}
	s.noteCatchup(ev) // the item's row remembers this seq (feed-catchup)
	s.catch.stampMu.Unlock()
	if ev.Op == OpRename && ev.From != "" {
		s.dirSeq.note(ev.Seq, ev.Path, ev.From)
	} else {
		s.dirSeq.note(ev.Seq, ev.Path)
	}
}

// record journals op for the item at full, with its metadata as it is now.
func (s *Storage) record(origin, op, full string) {
	info, _ := os.Stat(full) // gone again already: the event carries the path only
	s.recordInfo(origin, op, full, info)
}

// noteChurn tells the listing cache that an operation which did not complete
// may still have touched the folder around full (a temp file made and removed,
// a partial copy): the folder's time changed without an event, and the listing
// of its own folder and of its parent (which shows that time) cannot be trusted.
func (s *Storage) noteChurn(full string) {
	if rel, ok := s.journalPath(full); ok {
		parent := parentDir(rel)
		s.lcache.invalidate([]string{parent, parentDir(parent)}, nil)
	}
}

// recordInfo is record for a caller that already has the item's metadata. The
// event carries the item's IDs as the index holds them now, so the row must be
// written before this is called. (A remove names the ID the item had: use
// recordRemovedRef.)
func (s *Storage) recordInfo(origin, op, full string, info os.FileInfo) {
	var ref ItemRef
	if op != OpRemove {
		ref = s.eventRef(full)
	}
	s.recordWith(origin, op, full, info, ref)
}

// recordRaw is recordInfo without IDs: the rescan's events for an item that has
// none (a symbolic link) or when the index cannot be used.
func (s *Storage) recordRaw(origin, op, full string, info os.FileInfo) {
	s.recordWith(origin, op, full, info, ItemRef{})
}

func (s *Storage) recordWith(origin, op, full string, info os.FileInfo, ref ItemRef) {
	if rel, ok := s.journalPath(full); ok {
		ev := eventFor(op, rel, info)
		ev.Origin = origin
		ev.ID, ev.ParentID = ref.ID, ref.ParentID
		s.emit(ev)
	}
}

// recordRemovedRef is recordRemoved for an item whose IDs were read before it
// was removed (refBefore): the event names the ID the item had.
func (s *Storage) recordRemovedRef(origin, full string, before os.FileInfo, ref ItemRef) {
	s.recordWith(origin, OpRemove, full, before, ref)
}

// recordRename journals one rename event for the moved root, however many
// items are below it. A move between a journaled and an unjournaled place
// (into the trash folder) is a remove or an add for the journaled side.
func (s *Storage) recordRename(origin, from, to string) {
	if filepath.Clean(from) == filepath.Clean(to) {
		return
	}
	info, _ := os.Stat(to)
	fromRel, fromOK := s.journalPath(from)
	toRel, toOK := s.journalPath(to)
	switch {
	case fromOK && toOK:
		ev := eventFor(OpRename, toRel, info)
		ev.From = fromRel
		ev.Origin = origin
		ref := s.eventRef(to)
		ev.ID, ev.ParentID = ref.ID, ref.ParentID
		if ref.ID != "" {
			// the folder it left is still there, with the row it always had
			ev.FromParentID = s.eventRef(filepath.Dir(from)).ID
		}
		s.emit(ev)
	case fromOK:
		ev := eventFor(OpRemove, fromRel, info)
		ev.Origin = origin
		s.emit(ev)
	case toOK:
		ev := eventFor(OpAdd, toRel, info)
		ev.Origin = origin
		ref := s.eventRef(to)
		ev.ID, ev.ParentID = ref.ID, ref.ParentID
		s.emit(ev)
	}
}

// mkdirAll is os.MkdirAll that journals an add for every folder it creates.
func (s *Storage) mkdirAll(origin, full string, perm os.FileMode) error {
	var missing []string
	for p := filepath.Clean(full); ; p = filepath.Dir(p) {
		if _, err := os.Stat(p); err == nil {
			break
		}
		missing = append(missing, p)
		if filepath.Dir(p) == p {
			break
		}
	}
	err := os.MkdirAll(full, perm)
	var created []string
	for i := len(missing) - 1; i >= 0; i-- { // parents first
		if _, statErr := os.Stat(missing[i]); statErr == nil {
			s.idxNewDir(missing[i]) // its ID is on disk before the answer
			s.record(origin, OpAdd, missing[i])
			created = append(created, missing[i])
		}
	}
	if len(created) == 0 {
		return err
	}
	// Each new folder is an entry of its parent, and the deeper ones are
	// entries of the new folders: flush the parent of the first and every new
	// folder (the last one only holds nothing yet, but with item IDs on it also
	// holds the ID just set on it, which must be on disk before the answer).
	flush := created[:len(created)-1]
	if s.ix() != nil {
		flush = created
	}
	syncErr := s.syncDirs(append([]string{filepath.Dir(created[0])}, flush...)...)
	if err == nil {
		err = syncErr
	}
	return err
}

// EnsureDir creates the folder at the absolute path full and its parents,
// journaling the ones it creates. Uploads use it for their destination.
func (s *Storage) EnsureDir(full string) error {
	return s.mkdirAll("", full, 0755)
}

// RecordUpload journals a finished upload: a change when it replaced a file
// that was there, an add otherwise. Call it after the file's time and
// checksum record are set, so the event carries its final ETag.
func (s *Storage) RecordUpload(destFile string, replaced bool) {
	op := OpAdd
	if replaced {
		op = OpChange
	}
	s.record("", op, destFile)
}
