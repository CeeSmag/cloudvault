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

func TestTrash_ManifestFailureLeavesTheItemWhereItWas(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("a read-only folder does not stop root")
	}
	st, root := newTestStorage(t)
	writeText(t, filepath.Join(root, "keep.txt"), "precious")
	if err := os.Chmod(st.TrashDir(), 0500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(st.TrashDir(), 0700) })

	evs := eventsAfter(t, st, func() {
		if _, err := st.MoveToTrash(bg, "/keep.txt", ""); err == nil {
			t.Fatal("the trash move was reported as done although no manifest could be written")
		}
	})
	wantEvents(t, evs)
	if readText(t, filepath.Join(root, "keep.txt")) != "precious" {
		t.Fatal("the item changed")
	}
	_ = os.Chmod(st.TrashDir(), 0700)
	if entries, _ := os.ReadDir(st.TrashDir()); len(entries) != 0 {
		t.Fatalf("trash is not empty: %v", entries)
	}
}

func TestTrash_FailedMoveRemovesTheManifest(t *testing.T) {
	st, root := newTestStorage(t)
	writeText(t, filepath.Join(root, "keep.txt"), "precious")
	st.SetTestHooks(&storage.TestHooks{Rename: func(oldpath, newpath string) error {
		return &os.LinkError{Op: "rename", Old: oldpath, New: newpath, Err: syscall.EACCES}
	}})
	evs := eventsAfter(t, st, func() {
		if _, err := st.MoveToTrash(bg, "/keep.txt", ""); err == nil {
			t.Fatal("expected the injected failure")
		}
	})
	wantEvents(t, evs)
	if entries, _ := os.ReadDir(st.TrashDir()); len(entries) != 0 {
		t.Fatalf("a manifest was left behind: %v", entries)
	}
	if readText(t, filepath.Join(root, "keep.txt")) != "precious" {
		t.Fatal("the item changed")
	}
}

func TestTrash_RestoreSaysWhereItWentAndWhetherItWasRenamed(t *testing.T) {
	st, root := newTestStorage(t)
	writeText(t, filepath.Join(root, "docs", "a.txt"), "first")
	item, err := st.MoveToTrash(bg, "/docs/a.txt", "")
	must(t, err)
	res := mustRestore(t, st, item.ID)
	if res.Path != "/docs/a.txt" || res.Renamed {
		t.Fatalf("restore = %+v, want /docs/a.txt not renamed", res)
	}
	if readText(t, filepath.Join(root, "docs", "a.txt")) != "first" {
		t.Fatal("content differs")
	}

	// the name is taken now: two items are restored beside it, in the same second
	item1, err := st.MoveToTrash(bg, "/docs/a.txt", "")
	must(t, err)
	writeText(t, filepath.Join(root, "docs", "a.txt"), "second")
	item2, err := st.MoveToTrash(bg, "/docs/a.txt", "")
	must(t, err)
	writeText(t, filepath.Join(root, "docs", "a.txt"), "occupant")
	r1, r2 := mustRestore(t, st, item1.ID), mustRestore(t, st, item2.ID)
	if !r1.Renamed || !r2.Renamed || r1.Path == r2.Path || r1.Path == "/docs/a.txt" || r2.Path == "/docs/a.txt" {
		t.Fatalf("restores = %+v %+v: want two different new names", r1, r2)
	}
	if !strings.HasPrefix(r1.Path, "/docs/a_restored_") || !strings.HasSuffix(r1.Path, ".txt") {
		t.Fatalf("alternate name = %s", r1.Path)
	}
	got := map[string]bool{
		readText(t, filepath.Join(root, filepath.FromSlash(r1.Path))): true,
		readText(t, filepath.Join(root, filepath.FromSlash(r2.Path))): true,
	}
	if !got["first"] || !got["second"] || readText(t, filepath.Join(root, "docs", "a.txt")) != "occupant" {
		t.Fatalf("restored contents %v, occupant must stay", got)
	}
	if len(trashItems(t, st)) != 0 {
		t.Fatal("restored items are still listed")
	}
}

func TestTrash_UnknownOrMaliciousIDsAreNotFound(t *testing.T) {
	st, root := newTestStorage(t)
	writeText(t, filepath.Join(root, "victim.txt"), "must survive")
	writeText(t, filepath.Join(root, "victim.txt.meta.json"), `{"id":"x","name":"victim.txt","original_path":"/stolen.txt"}`)
	for _, id := range []string{"nope", "", "..", ".", "../victim.txt", "../victim.txt.meta.json", "a/b", `a\b`, "x.meta.json"} {
		if _, err := st.RestoreTrash(bg, id); !errors.Is(err, storage.ErrNotFound) {
			t.Fatalf("RestoreTrash(%q) = %v, want not found", id, err)
		}
	}
	for _, id := range []string{"..", "../victim.txt", "a/b"} {
		if err := st.DeletePermanentlyFromTrash(id); !errors.Is(err, storage.ErrNotFound) {
			t.Fatalf("DeletePermanentlyFromTrash(%q) = %v, want not found", id, err)
		}
	}
	if readText(t, filepath.Join(root, "victim.txt")) != "must survive" {
		t.Fatal("a trash id reached outside the trash")
	}
	if _, err := os.Stat(filepath.Join(root, "stolen.txt")); err == nil {
		t.Fatal("a forged manifest outside the trash was used")
	}
}

func TestTrash_AManifestWithoutItsItemIsNotListedOrRestorable(t *testing.T) {
	st, root := newTestStorage(t)
	writeText(t, filepath.Join(root, "a.txt"), "x")
	item, err := st.MoveToTrash(bg, "/a.txt", "")
	must(t, err)
	must(t, os.RemoveAll(filepath.Join(st.TrashDir(), item.ID)))
	if items := trashItems(t, st); len(items) != 0 {
		t.Fatalf("listed %+v", items)
	}
	if _, err := st.RestoreTrash(bg, item.ID); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("restore = %v, want not found", err)
	}
	if _, err := os.Stat(filepath.Join(st.TrashDir(), item.ID+".meta.json")); !os.IsNotExist(err) {
		t.Fatal("the dangling manifest was kept")
	}
}
