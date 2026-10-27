package storage

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// openCatchupStorage opens a storage on root with a persistent journal and the
// item index (kept in the index only, so the test runs on any file system).
func openCatchupStorage(t *testing.T, root string) *Storage {
	t.Helper()
	st, err := New(Options{RootDir: root, TrashDir: filepath.Join(root, ".trash"), DiskReserveMB: 10})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.OpenJournal(JournalOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := st.OpenIndex(IndexOptions{Logf: t.Logf, DisableXattr: true}); err != nil {
		t.Fatal(err)
	}
	if err := st.WaitIndex(); err != nil {
		t.Fatal(err)
	}
	return st
}

func closeCatchupStorage(t *testing.T, st *Storage, journal bool) {
	t.Helper()
	if err := st.CloseIndex(); err != nil {
		t.Fatal(err)
	}
	if journal {
		if err := st.CloseJournal(); err != nil {
			t.Fatal(err)
		}
	}
}

func (s *Storage) rowSeq(t *testing.T, id string) int64 {
	t.Helper()
	row, ok, err := s.ix().Get(id)
	if err != nil || !ok {
		t.Fatalf("no row for %s: %v", id, err)
	}
	return row.ChangedSeq
}

func TestCatchup_EveryEventStampsItsRow(t *testing.T) {
	st := openCatchupStorage(t, t.TempDir())
	defer closeCatchupStorage(t, st, true)
	if err := st.CreateFile(bg, "/a.txt", []byte("a")); err != nil {
		t.Fatal(err)
	}
	id := st.ItemIDAt("/a.txt")
	_, seq := st.Journal().State()
	if got := st.rowSeq(t, id); got != seq {
		t.Fatalf("changed_seq = %d, want the seq of the add, %d", got, seq)
	}
	if _, err := st.Rename(bg, "/a.txt", "/b.txt", ""); err != nil {
		t.Fatal(err)
	}
	_, seq = st.Journal().State()
	if got := st.rowSeq(t, id); got != seq {
		t.Fatalf("after the rename: %d, want %d", got, seq)
	}
	if err := st.RemovePermanently(bg, "/b.txt"); err != nil { // the row is retired, its seq is the remove's
		t.Fatal(err)
	}
	_, seq = st.Journal().State()
	if got := st.rowSeq(t, id); got != seq {
		t.Fatalf("after the delete: %d, want %d", got, seq)
	}
	if f := st.catchupFloorForTest(); f != 0 {
		t.Fatalf("ordinary changes raised the floor to %d", f)
	}
}

func TestCatchup_PurgingRowsRaisesTheFloorToTheirHighestSeq(t *testing.T) {
	st := openCatchupStorage(t, t.TempDir())
	defer closeCatchupStorage(t, st, true)
	for _, n := range []string{"/a.txt", "/b.txt", "/keep.txt"} {
		if err := st.CreateFile(bg, n, []byte("x")); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.RemovePermanently(bg, "/a.txt"); err != nil {
		t.Fatal(err)
	}
	if err := st.RemovePermanently(bg, "/b.txt"); err != nil {
		t.Fatal(err)
	}
	_, last := st.Journal().State()
	if err := st.CreateFile(bg, "/later.txt", []byte("x")); err != nil {
		t.Fatal(err)
	}
	st.purgeRetiredIDsAt(time.Now()) // nothing is 30 days old yet
	if f := st.catchupFloorForTest(); f != 0 {
		t.Fatalf("floor = %d after a purge that removed nothing", f)
	}
	st.purgeRetiredIDsAt(time.Now().Add(31 * 24 * time.Hour))
	if f := st.catchupFloorForTest(); f != last {
		t.Fatalf("floor = %d, want the highest changed_seq of the purged rows, %d", f, last)
	}
}

// An event the index cannot describe (a symbolic link has no ID; the rescan
// reports it raw) means a client from before it cannot be caught up.
func TestCatchup_AnEventWithoutAnIDRaisesTheFloor(t *testing.T) {
	st := openCatchupStorage(t, t.TempDir())
	defer closeCatchupStorage(t, st, true)
	if err := st.CreateFile(bg, "/a.txt", []byte("a")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/nonexistent-target", filepath.Join(st.rootDir, "link")); err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(filepath.Join(st.rootDir, "link"))
	if err != nil {
		t.Fatal(err)
	}
	st.recordRaw("", OpAdd, filepath.Join(st.rootDir, "link"), info)
	_, seq := st.Journal().State()
	if f := st.catchupFloorForTest(); f != seq {
		t.Fatalf("floor = %d, want the seq of the event without an id, %d", f, seq)
	}
	// raising never lowers
	st.raiseCatchupFloor(st.ix(), 1)
	if f := st.catchupFloorForTest(); f != seq {
		t.Fatalf("floor = %d after a lower raise", f)
	}
	if _, ok, err := st.Catchup(st.catchupEpochForTest(), seq-1, seq, 10); ok || err != nil {
		t.Fatalf("answered below the floor: %v %v", ok, err)
	}
	if _, ok, err := st.Catchup(st.catchupEpochForTest(), seq, seq, 10); !ok || err != nil {
		t.Fatalf("refused at the floor: %v %v", ok, err)
	}
}

func TestCatchup_ARunWithoutTheIndexRaisesTheFloor(t *testing.T) {
	root := t.TempDir()
	st := openCatchupStorage(t, root)
	if err := st.CreateFile(bg, "/a.txt", []byte("a")); err != nil {
		t.Fatal(err)
	}
	closeCatchupStorage(t, st, true)

	// same journal, index closed cleanly, nothing happened in between: continuity
	st = openCatchupStorage(t, root)
	if f := st.catchupFloorForTest(); f != 0 {
		t.Fatalf("floor = %d after a clean restart", f)
	}
	if err := st.CreateFile(bg, "/b.txt", []byte("b")); err != nil {
		t.Fatal(err)
	}
	// a run that records events without the index
	if err := st.CloseIndex(); err != nil {
		t.Fatal(err)
	}
	if err := st.CreateFile(bg, "/c.txt", []byte("c")); err != nil {
		t.Fatal(err)
	}
	_, seq := st.Journal().State()
	if err := st.CloseJournal(); err != nil {
		t.Fatal(err)
	}

	st = openCatchupStorage(t, root)
	defer closeCatchupStorage(t, st, true)
	if f := st.catchupFloorForTest(); f != seq {
		t.Fatalf("floor = %d, want the journal seq %d: the event for c.txt never reached the index", f, seq)
	}
	// the raise is kept across the next restart
	closeCatchupStorage(t, st, true)
	st = openCatchupStorage(t, root)
	defer closeCatchupStorage(t, st, true)
	if f := st.catchupFloorForTest(); f != seq {
		t.Fatalf("floor = %d after another restart, want %d", f, seq)
	}
}

func TestCatchup_ANewEpochClearsTheNumbers(t *testing.T) {
	root := t.TempDir()
	st := openCatchupStorage(t, root)
	if err := st.CreateFile(bg, "/a.txt", []byte("a")); err != nil {
		t.Fatal(err)
	}
	id := st.ItemIDAt("/a.txt")
	if st.rowSeq(t, id) == 0 {
		t.Fatal("no seq to clear")
	}
	oldEpoch, _ := st.Journal().State()
	closeCatchupStorage(t, st, true)

	if err := os.Remove(filepath.Join(root, journalFileRel)); err != nil { // the journal is lost: a new epoch
		t.Fatal(err)
	}
	st = openCatchupStorage(t, root)
	defer closeCatchupStorage(t, st, true)
	if epoch, _ := st.Journal().State(); epoch == oldEpoch {
		t.Fatal("same epoch")
	}
	if got := st.rowSeq(t, id); got != 0 {
		t.Fatalf("changed_seq = %d survived into the new epoch", got)
	}
	if f := st.catchupFloorForTest(); f != 0 {
		t.Fatalf("floor = %d at the start of a new epoch", f)
	}
	epoch, _ := st.Journal().State()
	if e := st.catchupEpochForTest(); e != epoch {
		t.Fatalf("catch-up epoch %q, journal %q", e, epoch)
	}
	// numbers of the new epoch are written again
	if err := st.CreateFile(bg, "/b.txt", []byte("b")); err != nil {
		t.Fatal(err)
	}
	if st.rowSeq(t, st.ItemIDAt("/b.txt")) != 1 {
		t.Fatal("first event of the new epoch not stamped")
	}
}

func (s *Storage) catchupFloorForTest() int64 {
	s.catch.mu.Lock()
	defer s.catch.mu.Unlock()
	return s.catch.floor
}

func (s *Storage) catchupEpochForTest() string {
	s.catch.mu.Lock()
	defer s.catch.mu.Unlock()
	return s.catch.epoch
}
