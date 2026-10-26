package storage_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"cloudvault/internal/storage"
)

func withSeq(st *storage.Storage, rel string) context.Context {
	epoch, _ := st.Journal().State()
	return storage.WithDirSeq(context.Background(), st.DirSeq(rel), epoch)
}

func TestDirSeq_AnUnchangedFolderPassesAndAChangeAnywhereBelowItFails(t *testing.T) {
	st, root := newTestStorage(t)
	must(t, st.Mkdir(bg, "/a/b/c"))
	must(t, st.Mkdir(bg, "/other"))
	must(t, st.Mkdir(bg, "/ab")) // a sibling whose name starts like /a

	base := withSeq(st, "/a")
	must(t, st.CreateFile(bg, "/other/x.txt", []byte("x"))) // elsewhere
	must(t, st.CreateFile(bg, "/ab/y.txt", []byte("y")))    // a path that only starts with the same letters
	if st.DirSeq("/a") != storage.WithDirSeqValueForTest(base) {
		t.Fatalf("unrelated changes moved /a: %d", st.DirSeq("/a"))
	}

	// a file added deep inside
	must(t, st.CreateFile(bg, "/a/b/c/deep.txt", []byte("d")))
	if _, err := st.Rename(base, "/a", "/renamed", ""); !errors.Is(err, storage.ErrDirChanged) {
		t.Fatalf("rename after a deep change: %v, want ErrDirChanged", err)
	}
	if _, err := st.MoveToTrash(base, "/a", ""); !errors.Is(err, storage.ErrDirChanged) {
		t.Fatalf("trash after a deep change: %v", err)
	}
	if _, _, err := st.Cut(base, "/a", "/moved", false, ""); !errors.Is(err, storage.ErrDirChanged) {
		t.Fatalf("cut after a deep change: %v", err)
	}
	if err := st.RemovePermanently(base, "/a"); !errors.Is(err, storage.ErrDirChanged) {
		t.Fatalf("delete after a deep change: %v", err)
	}
	if !st.ItemExists("/a/b/c/deep.txt") || st.ItemExists("/renamed") || st.ItemExists("/moved") || len(trashItems(t, st)) != 0 {
		t.Fatal("a refused operation changed something")
	}

	// read again, and it passes
	fresh := withSeq(st, "/a")
	if _, err := st.Rename(fresh, "/a", "/renamed", ""); err != nil {
		t.Fatalf("rename with a fresh number: %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "renamed", "b", "c", "deep.txt")); err != nil {
		t.Fatal(err)
	}
}

func TestDirSeq_EveryKindOfChangeCounts(t *testing.T) {
	changes := map[string]func(st *storage.Storage, root string){
		"new file": func(st *storage.Storage, _ string) { must(t, st.CreateFile(bg, "/d/sub/n.txt", []byte("n"))) },
		"mkdir":    func(st *storage.Storage, _ string) { must(t, st.Mkdir(bg, "/d/sub/newdir")) },
		"rename": func(st *storage.Storage, _ string) {
			_, err := st.Rename(bg, "/d/sub/f.txt", "/d/sub/g.txt", "")
			must(t, err)
		},
		"trash":  func(st *storage.Storage, _ string) { _, err := st.MoveToTrash(bg, "/d/sub/f.txt", ""); must(t, err) },
		"delete": func(st *storage.Storage, _ string) { must(t, st.RemovePermanently(bg, "/d/sub/f.txt")) },
		"copy in": func(st *storage.Storage, _ string) {
			_, _, err := st.Copy(bg, "/f2.txt", "/d/sub/c.txt", "")
			must(t, err)
		},
		"cut in": func(st *storage.Storage, _ string) {
			_, _, err := st.Cut(bg, "/f2.txt", "/d/sub", false, "")
			must(t, err)
		},
		"cut out": func(st *storage.Storage, _ string) {
			_, _, err := st.Cut(bg, "/d/sub/f.txt", "/", false, "")
			must(t, err)
		},
		"save": func(st *storage.Storage, _ string) {
			_, err := st.WriteFile("/d/sub/f.txt", []byte("changed"), "")
			must(t, err)
		},
		"upload": func(st *storage.Storage, root string) {
			writeText(t, filepath.Join(root, "d", "sub", "u.txt"), "u")
			st.RecordUpload(filepath.Join(root, "d", "sub", "u.txt"), false)
		},
		"found by the rescan": func(st *storage.Storage, root string) {
			listed(t, st, "/d/sub")
			write(t, root, "d/sub/outside.txt", "o")
			rescan(st)
		},
	}
	for name, change := range changes {
		st, root := newTestStorage(t)
		writeText(t, filepath.Join(root, "d", "sub", "f.txt"), "f")
		writeText(t, filepath.Join(root, "f2.txt"), "f2")
		listed(t, st, "/d/sub")
		before := st.DirSeq("/d")
		change(st, root)
		if st.DirSeq("/d") <= before {
			t.Errorf("%s: dir_seq of the grandparent stayed %d", name, before)
		}
	}
}

func TestDirSeq_RestartMakesOldNumbersFailSafe(t *testing.T) {
	st, root := newTestStorage(t)
	must(t, st.OpenJournal(storage.JournalOptions{}))
	must(t, st.Mkdir(bg, "/a"))
	old := withSeq(st, "/a") // read before the restart
	for i := 0; i < 3; i++ { // other folders move the journal on
		must(t, st.Mkdir(bg, "/x"+string(rune('0'+i))))
	}
	_, seq := st.Journal().State()
	must(t, st.CloseJournal())

	st2, err := storage.New(storage.Options{RootDir: root, TrashDir: filepath.Join(root, ".trash")})
	must(t, err)
	must(t, st2.OpenJournal(storage.JournalOptions{}))
	defer st2.CloseJournal()
	if got := st2.DirSeq("/a"); got != seq {
		t.Fatalf("after the restart /a reports %d, want the journal seq at the start (%d)", got, seq)
	}
	// the same epoch, but a number older than the start: unknown, so changed
	if _, err := st2.Rename(old, "/a", "/b", ""); !errors.Is(err, storage.ErrDirChanged) {
		t.Fatalf("a number from before the restart: %v, want ErrDirChanged", err)
	}
	if !st2.ItemExists("/a") {
		t.Fatal("the folder moved")
	}
	// read after the restart, it works again, and a change makes it fail again
	fresh := withSeq(st2, "/a")
	must(t, st2.CreateFile(bg, "/a/new.txt", []byte("n")))
	if _, err := st2.Rename(fresh, "/a", "/b", ""); !errors.Is(err, storage.ErrDirChanged) {
		t.Fatalf("change after the restart: %v", err)
	}
	fresh = withSeq(st2, "/a")
	if _, err := st2.Rename(fresh, "/a", "/b", ""); err != nil {
		t.Fatalf("unchanged since the number was read: %v", err)
	}
}

func TestDirSeq_AnotherEpochFails(t *testing.T) {
	st, _ := newTestStorage(t)
	must(t, st.Mkdir(bg, "/a"))
	_, seq := st.Journal().State()
	ctx := storage.WithDirSeq(bg, seq, "00000000000000000000000000000000")
	if _, err := st.MoveToTrash(ctx, "/a", ""); !errors.Is(err, storage.ErrDirChanged) {
		t.Fatalf("a number from another epoch: %v", err)
	}
	epoch, _ := st.Journal().State()
	ctx = storage.WithDirSeq(bg, seq, epoch)
	if _, err := st.MoveToTrash(ctx, "/a", ""); err != nil {
		t.Fatalf("the right epoch: %v", err)
	}
	// without an epoch only the number is compared
	must(t, st.Mkdir(bg, "/b"))
	if _, err := st.MoveToTrash(storage.WithDirSeq(bg, st.DirSeq("/b"), ""), "/b", ""); err != nil {
		t.Fatal(err)
	}
}

func TestDirSeq_ConcurrentChangeAndPreconditionedDeleteNeverLoseTheChange(t *testing.T) {
	// The check and the delete are one step under the namespace lock: either the
	// create is numbered before the delete runs and the delete is refused, or the
	// delete runs first (the file is created again afterwards, or goes to the trash).
	for round := 0; round < 50; round++ {
		st, _ := newTestStorage(t)
		must(t, st.Mkdir(bg, "/a"))
		ctx := withSeq(st, "/a")
		var delErr, createErr error
		runTogether(2, func(i int) {
			if i == 0 {
				_, delErr = st.MoveToTrash(ctx, "/a", "")
			} else {
				createErr = st.CreateFile(bg, "/a/new.txt", []byte("n"))
			}
		})
		switch {
		case delErr == nil && createErr == nil && !st.ItemExists("/a/new.txt") && !trashHolds(t, st, "new.txt"):
			t.Fatal("the delete went through and the new file is nowhere")
		case delErr != nil && !errors.Is(delErr, storage.ErrDirChanged):
			t.Fatalf("delete: %v", delErr)
		case delErr != nil && createErr != nil:
			t.Fatalf("both failed: %v / %v", delErr, createErr)
		case delErr != nil && !st.ItemExists("/a/new.txt"):
			t.Fatal("the delete was refused but the new file is gone")
		}
	}
}

// trashHolds reports whether a trashed folder contains a file called name.
func trashHolds(t *testing.T, st *storage.Storage, name string) bool {
	t.Helper()
	for _, it := range trashItems(t, st) {
		if _, err := os.Stat(filepath.Join(st.TrashDir(), it.ID, name)); err == nil {
			return true
		}
	}
	return false
}
