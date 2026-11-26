package itemindex

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestStore_QueriesRetirePurgeAndChangedSince(t *testing.T) {
	dir := t.TempDir()
	idx, err := Open(Options{Root: dir, Dir: filepath.Join(dir, "idx")})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = idx.Close() })

	// Empty ID Put fails; empty PutAll and SetChangedSeq are no-ops.
	if _, err := idx.Put(Item{}); err == nil {
		t.Fatal("Put with empty ID should fail")
	}
	if err := idx.PutAll(nil); err != nil {
		t.Fatalf("PutAll(nil): %v", err)
	}
	if err := idx.SetChangedSeq(5); err != nil {
		t.Fatalf("SetChangedSeq empty: %v", err)
	}

	rootID := idx.RootID()
	idA := idx.NewID()
	idB := idx.NewID()
	idC := idx.NewID()
	idDir := idx.NewID()
	idChild := idx.NewID()

	if err := idx.PutAll([]Item{
		{ID: idA, ParentID: rootID, Name: "a.txt", Size: 10, Dev: 1, Ino: 101, State: StateLive, ChangedSeq: 2},
		{ID: idB, ParentID: rootID, Name: "b.txt", Size: 20, Dev: 1, Ino: 102, State: StateLive, ChangedSeq: 2},
		{ID: idC, ParentID: rootID, Name: "c.txt", Size: 30, Dev: 1, Ino: 103, State: StateLive, ChangedSeq: 2},
		{ID: idDir, ParentID: rootID, Name: "dir", IsDir: true, Dev: 1, Ino: 104, State: StateLive, ChangedSeq: 3},
		{ID: idChild, ParentID: idDir, Name: "sub.txt", Dev: 1, Ino: 105, State: StateLive, ChangedSeq: 4},
	}); err != nil {
		t.Fatalf("PutAll: %v", err)
	}

	// Child / Children / ByInode / Count
	if it, ok, err := idx.Child(rootID, "a.txt"); err != nil || !ok || it.ID != idA {
		t.Fatalf("Child = (%+v, %v, %v)", it, ok, err)
	}
	if _, ok, err := idx.Child(rootID, "missing"); err != nil || ok {
		t.Fatalf("Child missing = (%v, %v)", ok, err)
	}
	if kids, err := idx.Children(rootID); err != nil || len(kids) != 4 {
		t.Fatalf("Children = (%d, %v)", len(kids), err)
	}
	if got, err := idx.ByInode(1, 101); err != nil || len(got) != 1 || got[0].ID != idA {
		t.Fatalf("ByInode = (%+v, %v)", got, err)
	}
	if n, err := idx.Count(StateLive); err != nil || n < 5 {
		t.Fatalf("Count(live) = (%d, %v)", n, err)
	}

	// ChangedSince group boundary (limit < group size returns whole group with more=true)
	rows, more, err := idx.ChangedSince(0, 0) // limit < 1 clamped to 1, group of 3 at seq=2 returned whole!
	if err != nil || !more || len(rows) != 3 {
		t.Fatalf("ChangedSince whole-group = (%d rows, more=%v, err=%v)", len(rows), more, err)
	}
	rows2, more2, err := idx.ChangedSince(2, 1)
	if err != nil || !more2 || len(rows2) != 1 || rows2[0].ID != idDir {
		t.Fatalf("ChangedSince next = (%+v, more=%v, err=%v)", rows2, more2, err)
	}

	// Multi-ID SetChangedSeq + ClearChangedSeq
	if err := idx.SetChangedSeq(10, idA, idB); err != nil {
		t.Fatalf("SetChangedSeq multi: %v", err)
	}
	if err := idx.ClearChangedSeq(); err != nil {
		t.Fatalf("ClearChangedSeq: %v", err)
	}

	// Lose + LostByInode
	if changed, err := idx.Lose(idA); err != nil || !changed {
		t.Fatalf("Lose = (%v, %v)", changed, err)
	}
	if lost, err := idx.LostByInode(1, 101); err != nil || len(lost) != 1 || lost[0].ID != idA {
		t.Fatalf("LostByInode = (%+v, %v)", lost, err)
	}

	// Trash + TrashItem + TrashIDs + RetireTrash + RetireAllTrash
	if changed, err := idx.Trash(idB, "trash-b"); err != nil || !changed {
		t.Fatalf("Trash idB = (%v, %v)", changed, err)
	}
	if changed, err := idx.Trash(idC, "trash-c"); err != nil || !changed {
		t.Fatalf("Trash idC = (%v, %v)", changed, err)
	}
	if it, ok, err := idx.TrashItem("trash-b"); err != nil || !ok || it.ID != idB {
		t.Fatalf("TrashItem = (%+v, %v, %v)", it, ok, err)
	}
	if _, ok, err := idx.TrashItem("nope"); err != nil || ok {
		t.Fatalf("TrashItem missing = (%v, %v)", ok, err)
	}
	if tids, err := idx.TrashIDs(); err != nil || len(tids) != 2 {
		t.Fatalf("TrashIDs = (%v, %v)", tids, err)
	}
	if n, err := idx.RetireTrash("trash-b"); err != nil || n != 1 {
		t.Fatalf("RetireTrash = (%d, %v)", n, err)
	}
	if n, err := idx.RetireAllTrash(); err != nil || n != 1 {
		t.Fatalf("RetireAllTrash = (%d, %v)", n, err)
	}

	// Putting a retired ID returns ErrRetired
	if _, err := idx.Put(Item{ID: idB, ParentID: rootID, Name: "b2.txt", State: StateLive}); err != ErrRetired {
		t.Fatalf("Put retired err = %v, want ErrRetired", err)
	}

	// Lose a folder that still has a live child, then PurgeGone removes both the lost folder and its orphan child
	if _, err := idx.Lose(idDir); err != nil {
		t.Fatal(err)
	}
	if n, err := idx.PurgeGone(time.Now().Add(40 * 24 * time.Hour)); err != nil || n < 2 {
		t.Fatalf("PurgeGone with orphan child = (%d, %v)", n, err)
	}

	// StatIDs helper on a real file
	tmpFile := filepath.Join(dir, "stat.txt")
	if err := os.WriteFile(tmpFile, []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(tmpFile)
	if err != nil {
		t.Fatal(err)
	}
	if _, ino := StatIDs(fi); ino == 0 {
		t.Fatal("StatIDs returned 0 inode on real file")
	}
}
