package storage_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"cloudvault/internal/storage"
)

func writeText(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0644); err != nil {
		t.Fatal(err)
	}
}

func readText(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func trashItems(t *testing.T, st *storage.Storage) []storage.TrashItem {
	t.Helper()
	items, err := st.ListTrash()
	if err != nil {
		t.Fatal(err)
	}
	return items
}

func wantNoTempFiles(t *testing.T, dir string) {
	t.Helper()
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".cv-write-") {
			t.Fatalf("temp file %s left behind in %s", e.Name(), dir)
		}
	}
}

var errInjected = errors.New("injected failure")

// failRenameTo makes the rename that puts something at dest fail with err.
func failRenameTo(st *storage.Storage, dest string, err error) {
	st.SetTestHooks(&storage.TestHooks{Rename: func(oldpath, newpath string) error {
		if newpath == dest {
			return &os.LinkError{Op: "rename", Old: oldpath, New: newpath, Err: err}
		}
		return os.Rename(oldpath, newpath)
	}})
}

func TestCut_OverwriteMovesTheReplacedFileToTheTrash(t *testing.T) {
	st, root := newTestStorage(t)
	writeText(t, filepath.Join(root, "a.txt"), "new")
	writeText(t, filepath.Join(root, "b.txt"), "old")
	oldInfo, _ := os.Stat(filepath.Join(root, "b.txt"))

	var etag, replaced string
	evs := eventsAfter(t, st, func() {
		var err error
		etag, replaced, err = st.Cut(bg, "/a.txt", "/b.txt", true, "")
		must(t, err)
	})
	if replaced == "" || etag == "" {
		t.Fatalf("etag %q replaced %q: want both", etag, replaced)
	}
	if got := readText(t, filepath.Join(root, "b.txt")); got != "new" {
		t.Fatalf("b.txt = %q, want the moved content", got)
	}
	if _, err := os.Stat(filepath.Join(root, "a.txt")); !os.IsNotExist(err) {
		t.Fatalf("the source is still there: %v", err)
	}
	items := trashItems(t, st)
	if len(items) != 1 || items[0].ID != replaced || items[0].OriginalPath != "/b.txt" || items[0].Name != "b.txt" ||
		items[0].IsDir || items[0].SizeBytes != 3 || items[0].ExpiresAt <= items[0].DeletedAt {
		t.Fatalf("trash = %+v, want one manifest for /b.txt with id %s", items, replaced)
	}
	trashed := filepath.Join(st.TrashDir(), replaced)
	if got := readText(t, trashed); got != "old" {
		t.Fatalf("trashed content = %q, want the replaced file", got)
	}
	if info, err := os.Stat(trashed); err != nil || !os.SameFile(info, oldInfo) {
		t.Fatalf("the replaced file was copied, not kept (same inode expected): %v", err)
	}
	wantEvents(t, evs, "remove /b.txt", "rename /b.txt <- /a.txt")

	// and it can be restored: the name is taken, so it comes back under another one
	mustRestore(t, st, replaced)
	found := false
	entries, _ := os.ReadDir(root)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "b_restored_") && readText(t, filepath.Join(root, e.Name())) == "old" {
			found = true
		}
	}
	if !found {
		t.Fatal("the replaced file did not come back from the trash")
	}
}

func TestCut_OverwriteIntoFolderReplacesTheFileInside(t *testing.T) {
	st, root := newTestStorage(t)
	writeText(t, filepath.Join(root, "a.txt"), "new")
	writeText(t, filepath.Join(root, "dir", "a.txt"), "old")
	_, replaced, err := st.Cut(bg, "/a.txt", "/dir", true, "")
	must(t, err)
	if replaced == "" || readText(t, filepath.Join(root, "dir", "a.txt")) != "new" || readText(t, filepath.Join(st.TrashDir(), replaced)) != "old" {
		t.Fatalf("replaced %q", replaced)
	}
}

func TestCut_OverwriteFalseRefusesAndChangesNothing(t *testing.T) {
	st, root := newTestStorage(t)
	writeText(t, filepath.Join(root, "a.txt"), "new")
	writeText(t, filepath.Join(root, "b.txt"), "old")
	evs := eventsAfter(t, st, func() {
		_, replaced, err := st.Cut(bg, "/a.txt", "/b.txt", false, "")
		if !errors.Is(err, storage.ErrDestinationExists) || replaced != "" {
			t.Fatalf("err %v replaced %q, want destination_exists", err, replaced)
		}
	})
	wantEvents(t, evs)
	if readText(t, filepath.Join(root, "a.txt")) != "new" || readText(t, filepath.Join(root, "b.txt")) != "old" || len(trashItems(t, st)) != 0 {
		t.Fatal("a refused move changed something")
	}
}

func TestCut_FailureOfTheSecondStepRestoresTheOldFile(t *testing.T) {
	for name, errno := range map[string]error{"rename fails": syscall.EACCES, "cross-device copy would be tried": errInjected} {
		t.Run(name, func(t *testing.T) {
			st, root := newTestStorage(t)
			writeText(t, filepath.Join(root, "a.txt"), "new")
			writeText(t, filepath.Join(root, "b.txt"), "old")
			failRenameTo(st, filepath.Join(root, "b.txt"), errno)

			evs := eventsAfter(t, st, func() {
				_, replaced, err := st.Cut(bg, "/a.txt", "/b.txt", true, "")
				if err == nil || replaced != "" {
					t.Fatalf("err %v replaced %q, want the injected failure", err, replaced)
				}
			})
			wantEvents(t, evs)
			if readText(t, filepath.Join(root, "b.txt")) != "old" || readText(t, filepath.Join(root, "a.txt")) != "new" {
				t.Fatal("the files changed although the move failed")
			}
			if items := trashItems(t, st); len(items) != 0 {
				t.Fatalf("trash = %+v, want nothing left over", items)
			}
			if entries, _ := os.ReadDir(st.TrashDir()); len(entries) != 0 {
				t.Fatalf("trash folder is not empty: %v", entries)
			}
		})
	}
}

func TestCut_OverwriteReplacesAFolderAndRestoresItOnFailure(t *testing.T) {
	st, root := newTestStorage(t)
	writeText(t, filepath.Join(root, "src", "x.txt"), "new")
	// /dst is a folder, so the move goes into it and replaces /dst/src
	writeText(t, filepath.Join(root, "dst", "src", "old.txt"), "older")

	failRenameTo(st, filepath.Join(root, "dst", "src"), syscall.EACCES)
	if _, _, err := st.Cut(bg, "/src", "/dst", true, ""); err == nil {
		t.Fatal("the injected failure was not reported")
	}
	if readText(t, filepath.Join(root, "dst", "src", "old.txt")) != "older" || readText(t, filepath.Join(root, "src", "x.txt")) != "new" || len(trashItems(t, st)) != 0 {
		t.Fatal("a failed folder replace changed something")
	}
	if _, err := os.Stat(filepath.Join(root, "dst", "src", "x.txt")); !os.IsNotExist(err) {
		t.Fatal("the failed move left parts of the source in the destination")
	}

	st.SetTestHooks(nil)
	_, replaced, err := st.Cut(bg, "/src", "/dst", true, "")
	must(t, err)
	if replaced == "" || readText(t, filepath.Join(root, "dst", "src", "x.txt")) != "new" ||
		readText(t, filepath.Join(st.TrashDir(), replaced, "old.txt")) != "older" {
		t.Fatalf("folder replace: replaced=%q", replaced)
	}
	if items := trashItems(t, st); len(items) != 1 || !items[0].IsDir || items[0].OriginalPath != "/dst/src" {
		t.Fatalf("trash = %+v", items)
	}
}

func TestCut_AcrossFileSystemsStillReplacesSafely(t *testing.T) {
	st, root := newTestStorage(t)
	writeText(t, filepath.Join(root, "a.txt"), "new")
	writeText(t, filepath.Join(root, "b.txt"), "old")
	failRenameTo(st, filepath.Join(root, "b.txt"), syscall.EXDEV) // moving onto b.txt needs a copy

	_, replaced, err := st.Cut(bg, "/a.txt", "/b.txt", true, "")
	must(t, err)
	if readText(t, filepath.Join(root, "b.txt")) != "new" || replaced == "" || readText(t, filepath.Join(st.TrashDir(), replaced)) != "old" {
		t.Fatal("copy fallback did not replace safely")
	}
	if _, err := os.Stat(filepath.Join(root, "a.txt")); !os.IsNotExist(err) {
		t.Fatal("the source stayed after a copy-and-remove move")
	}
	if len(trashItems(t, st)) != 1 {
		t.Fatalf("trash = %+v, want exactly the replaced file", trashItems(t, st))
	}
}

func TestCut_FolderIntoItselfIsRefusedBeforeAnythingMoves(t *testing.T) {
	st, root := newTestStorage(t)
	writeText(t, filepath.Join(root, "d", "sub", "f.txt"), "x")
	if _, _, err := st.Cut(bg, "/d", "/d/sub", true, ""); !errors.Is(err, storage.ErrCopyIntoSelf) {
		t.Fatalf("err = %v, want ErrCopyIntoSelf", err)
	}
	if readText(t, filepath.Join(root, "d", "sub", "f.txt")) != "x" || len(trashItems(t, st)) != 0 {
		t.Fatal("something changed")
	}
}

func TestCutMultiple_OverwriteTrashesEachReplacedItem(t *testing.T) {
	st, root := newTestStorage(t)
	writeText(t, filepath.Join(root, "a.txt"), "A")
	writeText(t, filepath.Join(root, "b.txt"), "B")
	writeText(t, filepath.Join(root, "dst", "a.txt"), "oldA")
	moved, failed, replaced := st.CutMultiple(bg, []string{"/a.txt", "/b.txt"}, "/dst", true)
	if len(moved) != 2 || len(failed) != 0 || len(replaced) != 1 || replaced["/a.txt"] == "" {
		t.Fatalf("moved %v failed %v replaced %v", moved, failed, replaced)
	}
	if readText(t, filepath.Join(st.TrashDir(), replaced["/a.txt"])) != "oldA" {
		t.Fatal("the replaced file is not in the trash")
	}

	writeText(t, filepath.Join(root, "c.txt"), "C")
	writeText(t, filepath.Join(root, "dst", "c.txt"), "oldC")
	moved, failed, replaced = st.CutMultiple(bg, []string{"/c.txt"}, "/dst", false)
	if len(moved) != 0 || len(failed) != 1 || failed[0].Code != "destination_exists" || len(replaced) != 0 {
		t.Fatalf("without overwrite: moved %v failed %v replaced %v", moved, failed, replaced)
	}
	if readText(t, filepath.Join(root, "dst", "c.txt")) != "oldC" || readText(t, filepath.Join(root, "c.txt")) != "C" {
		t.Fatal("a refused item changed something")
	}
}

func TestRename_NeverReplacesAnExistingItem(t *testing.T) {
	st, root := newTestStorage(t)
	writeText(t, filepath.Join(root, "a.txt"), "A")
	writeText(t, filepath.Join(root, "b.txt"), "B")
	if _, err := st.Rename(bg, "/a.txt", "/b.txt", ""); !errors.Is(err, storage.ErrDestinationExists) {
		t.Fatalf("err = %v, want destination_exists", err)
	}
	if readText(t, filepath.Join(root, "a.txt")) != "A" || readText(t, filepath.Join(root, "b.txt")) != "B" {
		t.Fatal("a refused rename changed something")
	}
	if _, err := st.Rename(bg, "/missing.txt", "/c.txt", ""); !os.IsNotExist(err) {
		t.Fatalf("missing source: %v", err)
	}
	if _, err := st.Rename(bg, "/a.txt", "/c.txt", ""); err != nil {
		t.Fatal(err)
	}
}

func TestCopy_OverFileReplacesAtomicallyAndKeepsTheOldOneInTheTrash(t *testing.T) {
	st, root := newTestStorage(t)
	writeText(t, filepath.Join(root, "a.txt"), "new")
	writeText(t, filepath.Join(root, "b.txt"), "old")

	var replaced string
	evs := eventsAfter(t, st, func() {
		var err error
		_, replaced, err = st.Copy(bg, "/a.txt", "/b.txt", "")
		must(t, err)
	})
	if replaced == "" || readText(t, filepath.Join(root, "b.txt")) != "new" || readText(t, filepath.Join(root, "a.txt")) != "new" ||
		readText(t, filepath.Join(st.TrashDir(), replaced)) != "old" {
		t.Fatalf("replaced = %q", replaced)
	}
	wantEvents(t, evs, "remove /b.txt", "add /b.txt") // the replaced file is removed first
	wantNoTempFiles(t, root)

	// a plain copy to a new name replaces nothing
	_, replaced, err := st.Copy(bg, "/a.txt", "/c.txt", "")
	must(t, err)
	if replaced != "" {
		t.Fatalf("replaced = %q for a new name", replaced)
	}
}

func TestCopy_FailureLeavesTheOldFileAndNoTempFile(t *testing.T) {
	st, root := newTestStorage(t)
	writeText(t, filepath.Join(root, "a.txt"), "new")
	writeText(t, filepath.Join(root, "b.txt"), "old")
	failRenameTo(st, filepath.Join(root, "b.txt"), syscall.EACCES)
	if _, _, err := st.Copy(bg, "/a.txt", "/b.txt", ""); err == nil {
		t.Fatal("the injected failure was not reported")
	}
	if readText(t, filepath.Join(root, "b.txt")) != "old" || len(trashItems(t, st)) != 0 {
		t.Fatal("the old file changed")
	}
	wantNoTempFiles(t, root)
}

func TestCopy_OntoAFolderIsRefusedAndMergesNothing(t *testing.T) {
	st, root := newTestStorage(t)
	writeText(t, filepath.Join(root, "src", "f.txt"), "from src")
	writeText(t, filepath.Join(root, "parent", "src", "f.txt"), "precious")
	if _, _, err := st.Copy(bg, "/src", "/parent", ""); !errors.Is(err, storage.ErrDestinationExists) {
		t.Fatalf("err = %v, want destination_exists", err)
	}
	if readText(t, filepath.Join(root, "parent", "src", "f.txt")) != "precious" {
		t.Fatal("a refused folder copy overwrote a file")
	}

	failed, replaced, err := st.CopyMultiple(bg, []string{"/src"}, "/parent")
	must(t, err)
	if len(failed) != 1 || failed[0].Code != "destination_exists" || len(replaced) != 0 {
		t.Fatalf("CopyMultiple failed %v replaced %v", failed, replaced)
	}

	// a file over a folder of the same name is refused too
	writeText(t, filepath.Join(root, "x"), "file")
	writeText(t, filepath.Join(root, "p2", "x", "inner.txt"), "i")
	if _, _, err := st.Copy(bg, "/x", "/p2", ""); !errors.Is(err, storage.ErrDestinationExists) {
		t.Fatalf("file over folder: %v", err)
	}
}

func TestCopyMultiple_ReplacedFilesAreNamedByPath(t *testing.T) {
	st, root := newTestStorage(t)
	writeText(t, filepath.Join(root, "a.txt"), "A")
	writeText(t, filepath.Join(root, "b.txt"), "B")
	writeText(t, filepath.Join(root, "dst", "a.txt"), "oldA")
	failed, replaced, err := st.CopyMultiple(bg, []string{"/a.txt", "/b.txt"}, "/dst")
	must(t, err)
	if len(failed) != 0 || len(replaced) != 1 || readText(t, filepath.Join(st.TrashDir(), replaced["/a.txt"])) != "oldA" ||
		readText(t, filepath.Join(root, "dst", "a.txt")) != "A" || readText(t, filepath.Join(root, "dst", "b.txt")) != "B" {
		t.Fatalf("failed %v replaced %v", failed, replaced)
	}
}

func mustRestore(t *testing.T, st *storage.Storage, id string) storage.RestoreResult {
	t.Helper()
	res, err := st.RestoreTrash(bg, id)
	if err != nil {
		t.Fatal(err)
	}
	return res
}
