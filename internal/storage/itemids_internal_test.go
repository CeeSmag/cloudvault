package storage

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"cloudvault/internal/storage/itemindex"
)

// newIDStorageInternal is a storage with item IDs on, for tests that call the
// internals under the namespace lock.
func newIDStorageInternal(t *testing.T) (*Storage, string) {
	t.Helper()
	tmp := t.TempDir()
	s, err := New(Options{RootDir: tmp, TrashDir: filepath.Join(tmp, ".trash"), DiskReserveMB: 10, TrashTTLDays: 30, IgnoreOSJunk: true})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	probe := filepath.Join(tmp, ".probe")
	if err := os.WriteFile(probe, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	xerr := unix.Lsetxattr(probe, "user.cloudvault.probe", []byte("x"), 0)
	_ = os.Remove(probe)
	if xerr != nil {
		t.Skipf("this file system has no user extended attributes: %v", xerr)
	}
	if err := s.OpenIndex(IndexOptions{Logf: t.Logf}); err != nil {
		t.Fatalf("OpenIndex: %v", err)
	}
	if err := s.WaitIndex(); err != nil {
		t.Fatalf("index walk: %v", err)
	}
	t.Cleanup(func() { _ = s.CloseIndex() })
	return s, tmp
}

// requireFreshID checks that got is not the ID of the file that used to be at
// the name, and that the index has no row for it that belongs to something else.
func requireFreshID(t *testing.T, s *Storage, got, old string) {
	t.Helper()
	if got == old {
		t.Fatalf("the new file took the id %s of the file that was trashed or deleted meanwhile", old)
	}
	if row, found, _ := s.ix().Get(got); found {
		t.Fatalf("the new file's id %s already has a row: %+v", got, row)
	}
}

// How the file at the name goes away between the first look and the commit.
var vanishings = map[string]func(t *testing.T, s *Storage){
	"trashed": func(t *testing.T, s *Storage) {
		if _, err := s.MoveToTrash(bg, "/x.txt", ""); err != nil {
			t.Fatal(err)
		}
	},
	"deleted": func(t *testing.T, s *Storage) {
		if err := s.RemovePermanently(bg, "/x.txt"); err != nil {
			t.Fatal(err)
		}
	},
}

func TestRecheckUploadID_DoesNotTakeTheIDOfAFileThatIsGone(t *testing.T) {
	for name, vanish := range vanishings {
		t.Run(name, func(t *testing.T) {
			s, root := newIDStorageInternal(t)
			if err := s.CreateFile(bg, "/x.txt", []byte("old")); err != nil {
				t.Fatal(err)
			}
			dest := filepath.Join(root, "x.txt")
			spool := filepath.Join(root, ".cache", "spool-x")
			if err := os.MkdirAll(filepath.Dir(spool), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(spool, []byte("new"), 0o644); err != nil {
				t.Fatal(err)
			}
			id := s.uploadID(spool, dest)
			if old := s.idLookup(dest); old != id {
				t.Fatalf("uploadID = %s, the replaced file has %s", id, old)
			}
			vanish(t, s)

			s.nsMu.Lock()
			got, err := s.recheckUploadID(spool, dest, id)
			s.nsMu.Unlock()
			if err != nil {
				t.Fatal(err)
			}
			requireFreshID(t, s, got, id)
			if onSpool, err := s.ix().ReadID(spool); err != nil || onSpool != got {
				t.Errorf("the spool file carries %q (%v), want %s", onSpool, err, got)
			}
		})
	}
}

func TestPublishSaved_DoesNotTakeTheIDOfAFileThatIsGone(t *testing.T) {
	for name, vanish := range vanishings {
		t.Run(name, func(t *testing.T) {
			s, root := newIDStorageInternal(t)
			if err := s.CreateFile(bg, "/x.txt", []byte("old")); err != nil {
				t.Fatal(err)
			}
			full := filepath.Join(root, "x.txt")
			oldID := s.idBefore(full)
			id := oldID
			tmp := filepath.Join(root, ".cv-save-tmp")
			if err := os.WriteFile(tmp, []byte("new"), 0o644); err != nil {
				t.Fatal(err)
			}
			s.idxTagAs(tmp, id)
			vanish(t, s)

			if _, err := s.publishSaved(tmp, full, &id, nil); err != nil {
				t.Fatal(err)
			}
			onDisk, err := s.ix().ReadID(full)
			if err != nil {
				t.Fatal(err)
			}
			if onDisk != id {
				t.Fatalf("publishSaved says %s, the file carries %s", id, onDisk)
			}
			if id == oldID {
				t.Fatalf("the saved file took the id %s of the file that was trashed or deleted meanwhile", oldID)
			}
			if old, found, _ := s.ix().Get(oldID); found && old.State == itemindex.StateLive {
				t.Fatalf("the old file's row was taken over: %+v", old)
			}
			if row, found, _ := s.ix().Get(id); !found || row.State != itemindex.StateLive || row.Name != "x.txt" {
				t.Fatalf("row of the new file = %+v found=%v", row, found)
			}
		})
	}
}

// ListTrash failing must not look like an empty trash to the walk.
func TestWalkOptions_TrashListerReportsAnError(t *testing.T) {
	s, root := newIDStorageInternal(t)
	if err := os.MkdirAll(filepath.Join(root, ".trash"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(root, ".trash"), 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(filepath.Join(root, ".trash"), 0o700) })
	if _, err := os.ReadDir(filepath.Join(root, ".trash")); err == nil {
		t.Skip("the trash folder is readable although its mode is 0 (running as root?)")
	}
	if entries, err := s.walkOptions().Trash(); err == nil {
		t.Fatalf("Trash() = %v, nil: a trash that could not be listed must be an error", entries)
	}
}

// With the trash folder unreadable at start, the trashed trees keep their rows.
func TestOpenIndex_UnreadableTrashRetiresNothing(t *testing.T) {
	s, root := newIDStorageInternal(t)
	if err := os.MkdirAll(filepath.Join(root, "d"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateFile(bg, "/d/in.txt", []byte("i")); err != nil {
		t.Fatal(err)
	}
	item, err := s.MoveToTrash(bg, "/d", "")
	if err != nil {
		t.Fatal(err)
	}
	row, found, _ := s.ix().TrashItem(item.ID)
	if !found {
		t.Fatal("no row for the trash item")
	}
	s.ix().Degrade() // the next start walks the disk
	if err := s.CloseIndex(); err != nil {
		t.Fatal(err)
	}
	trash := filepath.Join(root, ".trash")
	if err := os.Chmod(trash, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(trash, 0o700) })
	if _, err := os.ReadDir(trash); err == nil {
		t.Skip("the trash folder is readable although its mode is 0 (running as root?)")
	}
	if err := s.OpenIndex(IndexOptions{Logf: t.Logf}); err != nil {
		t.Fatal(err)
	}
	_ = s.WaitIndex()
	if got, _, _ := s.ix().Get(row.ID); got.State != itemindex.StateTrash {
		t.Fatalf("the trashed folder's row is %+v after a walk that could not list the trash", got)
	}
}

// IDs given to items that already exist are flushed together by one syncfs.
func TestIDSync_LazyIDsAreFlushedTogether(t *testing.T) {
	s, root := newIDStorageInternal(t)
	var mu sync.Mutex
	calls := 0
	old := syncFilesystem
	syncFilesystem = func(dir string) error {
		mu.Lock()
		defer mu.Unlock()
		calls++
		return nil
	}
	t.Cleanup(func() { syncFilesystem = old })
	s.idsync.delay = time.Second

	for i := range 40 {
		if err := os.WriteFile(filepath.Join(root, fmt.Sprintf("legacy-%02d.txt", i)), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, _, err := s.ListDir("/", false, "", 0); err != nil { // gives all of them an ID
		t.Fatal(err)
	}
	get := func() int { mu.Lock(); defer mu.Unlock(); return calls }
	if get() != 0 {
		t.Fatalf("syncfs ran %d times before the delay", get())
	}
	deadline := time.Now().Add(10 * time.Second)
	for get() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(100 * time.Millisecond)
	if get() != 1 {
		t.Fatalf("40 lazily given ids caused %d syncfs calls, want 1", get())
	}

	// nothing pending: nothing to flush, also at close
	if err := s.CloseIndex(); err != nil {
		t.Fatal(err)
	}
	if get() != 1 {
		t.Errorf("CloseIndex flushed with nothing pending: %d calls", get())
	}
}

func TestIDSync_CloseFlushesWhatIsPending(t *testing.T) {
	s, root := newIDStorageInternal(t)
	calls := 0
	old := syncFilesystem
	syncFilesystem = func(dir string) error { calls++; return nil }
	t.Cleanup(func() { syncFilesystem = old })
	s.idsync.delay = time.Hour
	if err := os.WriteFile(filepath.Join(root, "legacy.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if id := s.ItemIDAt("/legacy.txt"); id != "" {
		t.Fatalf("ItemIDAt gives no ids, got %s", id)
	}
	if ref := s.ItemRefAt("/legacy.txt"); ref.ID == "" {
		t.Fatal("no id for a legacy item")
	}
	if err := s.CloseIndex(); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Errorf("CloseIndex ran syncfs %d times, want 1", calls)
	}
}
