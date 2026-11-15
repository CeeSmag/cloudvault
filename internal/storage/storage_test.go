package storage_test

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cloudvault/internal/storage"
)

func newTestStorage(t *testing.T) (*storage.Storage, string) {
	t.Helper()
	tmp := t.TempDir()
	store, err := storage.New(storage.Options{
		RootDir:       tmp,
		TrashDir:      filepath.Join(tmp, ".trash"),
		DiskReserveMB: 10,
		TrashTTLDays:  30,
		IgnoreOSJunk:  true,
	})
	if err != nil {
		t.Fatalf("Failed to create storage: %v", err)
	}
	return store, tmp
}

func TestStorage_BasicCRUD(t *testing.T) {
	store, tmp := newTestStorage(t)
	_ = tmp

	// Mkdir
	err := store.Mkdir(bg, "/documents")
	if err != nil {
		t.Fatalf("Mkdir failed: %v", err)
	}
	if !store.ItemExists("/documents") {
		t.Fatalf("Expected /documents to exist")
	}

	// CreateFile
	content := []byte("hello world")
	err = store.CreateFile(bg, "/documents/test.txt", content)
	if err != nil {
		t.Fatalf("CreateFile failed: %v", err)
	}
	if !store.ItemExists("/documents/test.txt") {
		t.Fatalf("Expected /documents/test.txt to exist")
	}

	// ReadFile
	readData, err := store.ReadFile("/documents/test.txt", 1024)
	if err != nil {
		t.Fatalf("ReadFile failed: %v", err)
	}
	if string(readData) != "hello world" {
		t.Fatalf("Expected content 'hello world', got '%s'", string(readData))
	}

	// GetFileInfo
	fi, err := store.GetFileInfo("/documents/test.txt")
	if err != nil {
		t.Fatalf("GetFileInfo failed: %v", err)
	}
	if fi.Name != "test.txt" || fi.IsDir || fi.SizeBytes != int64(len(content)) {
		t.Fatalf("Unexpected FileInfo: %+v", fi)
	}

	// WriteFile (update)
	newContent := []byte("hello updated")
	newETag, err := store.WriteFile("/documents/test.txt", newContent, fi.ETag)
	if err != nil {
		t.Fatalf("WriteFile with match failed: %v", err)
	}
	if newETag == "" || newETag == fi.ETag {
		t.Fatalf("Expected new ETag, got '%s'", newETag)
	}

	// WriteFile with outdated ETag should fail
	_, err = store.WriteFile("/documents/test.txt", []byte("fail"), "outdated-etag")
	if err != storage.ErrETagMismatch {
		t.Fatalf("Expected ErrETagMismatch, got: %v", err)
	}
}

func TestStorage_SafePathTraversal(t *testing.T) {
	store, _ := newTestStorage(t)

	// Attempts to escape
	badPaths := []string{
		"../outside",
		"/../../etc/passwd",
		"documents/../../outside",
		"test\x00file",
	}

	for _, p := range badPaths {
		_, err := store.SafePath(p)
		if err == nil {
			t.Fatalf("Expected error for unsafe path %q, got nil", p)
		}
	}
}

func TestStorage_SafePathDotsInsideNames(t *testing.T) {
	store, root := newTestStorage(t)

	for _, p := range []string{"a..b", "Wait... what.mkv", "..x", "x..", "x....y.txt", "dir/..leading.txt", "dir../f"} {
		got, err := store.SafePath(p)
		if err != nil {
			t.Fatalf("name %q should be accepted, got %v", p, err)
		}
		if !storage.IsWithin(got, filepath.Clean(root)) {
			t.Fatalf("name %q resolved outside the root: %q", p, got)
		}
	}

	for _, p := range []string{"..", "../x", "a/../b", "a/..", "..\\x", "a\\..\\b", "x\x00y"} {
		if _, err := store.SafePath(p); err == nil {
			t.Fatalf("path %q should be refused", p)
		}
	}
}

func TestStorage_ListDirAndPaging(t *testing.T) {
	store, _ := newTestStorage(t)

	_ = store.Mkdir(bg, "/dir")
	_ = store.CreateFile(bg, "/dir/a.txt", []byte("a"))
	_ = store.CreateFile(bg, "/dir/b.txt", []byte("b"))
	_ = store.CreateFile(bg, "/dir/c.txt", []byte("c"))

	// List with item count
	items, nextCursor, etag, err := store.ListDir("/dir", true, "", 2)
	if err != nil {
		t.Fatalf("ListDir failed: %v", err)
	}
	if len(items) != 2 {
		t.Fatalf("Expected 2 items, got %d", len(items))
	}
	if items[0].Name != "a.txt" || items[1].Name != "b.txt" {
		t.Fatalf("Expected [a.txt, b.txt], got [%s, %s]", items[0].Name, items[1].Name)
	}
	if nextCursor != "b.txt" {
		t.Fatalf("Expected nextCursor 'b.txt', got '%s'", nextCursor)
	}
	if etag == "" {
		t.Fatalf("Expected non-empty ETag")
	}

	// Next page using cursor
	items2, nextCursor2, _, err := store.ListDir("/dir", true, nextCursor, 2)
	if err != nil {
		t.Fatalf("ListDir page 2 failed: %v", err)
	}
	if len(items2) != 1 || items2[0].Name != "c.txt" {
		t.Fatalf("Expected [c.txt], got %+v", items2)
	}
	if nextCursor2 != "" {
		t.Fatalf("Expected empty nextCursor, got '%s'", nextCursor2)
	}
}

func TestStorage_RenameCopyCut(t *testing.T) {
	store, _ := newTestStorage(t)

	_ = store.CreateFile(bg, "/original.txt", []byte("data"))

	// Rename
	_, err := store.Rename(bg, "/original.txt", "/renamed.txt", "")
	if err != nil {
		t.Fatalf("Rename failed: %v", err)
	}
	if store.ItemExists("/original.txt") || !store.ItemExists("/renamed.txt") {
		t.Fatalf("Rename state inconsistent")
	}

	// Copy
	_, _, err = store.Copy(bg, "/renamed.txt", "/copied.txt", "")
	if err != nil {
		t.Fatalf("Copy failed: %v", err)
	}
	if !store.ItemExists("/renamed.txt") || !store.ItemExists("/copied.txt") {
		t.Fatalf("Copy state inconsistent")
	}

	// Cut
	_, _, err = store.Cut(bg, "/copied.txt", "/moved.txt", false, "")
	if err != nil {
		t.Fatalf("Cut failed: %v", err)
	}
	if store.ItemExists("/copied.txt") || !store.ItemExists("/moved.txt") {
		t.Fatalf("Cut state inconsistent")
	}

	// Copy into self should fail
	_ = store.Mkdir(bg, "/folder")
	err = store.CopyInternal(filepath.Join(store.RootDir(), "folder"), filepath.Join(store.RootDir(), "folder", "sub"))
	if err != storage.ErrCopyIntoSelf {
		t.Fatalf("Expected ErrCopyIntoSelf, got: %v", err)
	}
}

func TestStorage_TrashOperations(t *testing.T) {
	store, _ := newTestStorage(t)

	_ = store.CreateFile(bg, "/to_delete.txt", []byte("delete me"))

	// Move to trash
	item, err := store.MoveToTrash(bg, "/to_delete.txt", "")
	if err != nil {
		t.Fatalf("MoveToTrash failed: %v", err)
	}
	if store.ItemExists("/to_delete.txt") {
		t.Fatalf("Item still exists in root after MoveToTrash")
	}
	if item.Name != "to_delete.txt" {
		t.Fatalf("Trash item name mismatch: %s", item.Name)
	}

	// List trash
	trashList, err := store.ListTrash()
	if err != nil {
		t.Fatalf("ListTrash failed: %v", err)
	}
	if len(trashList) != 1 || trashList[0].ID != item.ID {
		t.Fatalf("Expected 1 item in trash, got %+v", trashList)
	}

	// Restore from trash
	_, err = store.RestoreTrash(bg, item.ID)
	if err != nil {
		t.Fatalf("RestoreTrash failed: %v", err)
	}
	if !store.ItemExists("/to_delete.txt") {
		t.Fatalf("Expected restored item to exist at /to_delete.txt")
	}

	// Move to trash again and permanently delete
	item2, err := store.MoveToTrash(bg, "/to_delete.txt", "")
	if err != nil {
		t.Fatalf("MoveToTrash 2 failed: %v", err)
	}
	err = store.DeletePermanentlyFromTrash(item2.ID)
	if err != nil {
		t.Fatalf("DeletePermanentlyFromTrash failed: %v", err)
	}
	trashList2, _ := store.ListTrash()
	if len(trashList2) != 0 {
		t.Fatalf("Expected 0 items in trash after permanent delete, got %d", len(trashList2))
	}

	// Empty trash
	_ = store.CreateFile(bg, "/empty1.txt", []byte("1"))
	_ = store.CreateFile(bg, "/empty2.txt", []byte("2"))
	_, _ = store.MoveToTrash(bg, "/empty1.txt", "")
	_, _ = store.MoveToTrash(bg, "/empty2.txt", "")
	err = store.EmptyTrash()
	if err != nil {
		t.Fatalf("EmptyTrash failed: %v", err)
	}
	trashList3, _ := store.ListTrash()
	if len(trashList3) != 0 {
		t.Fatalf("Expected empty trash, got %d items", len(trashList3))
	}
}

func TestStorage_StatsAndTotals(t *testing.T) {
	store, _ := newTestStorage(t)

	_ = store.Mkdir(bg, "/sub")
	_ = store.CreateFile(bg, "/sub/f1.txt", []byte("12345"))
	_ = store.CreateFile(bg, "/sub/f2.txt", []byte("1234567890"))

	totalBytes, fileCount, dirCount := store.VaultTotals()
	if totalBytes != 15 || fileCount != 2 || dirCount != 1 {
		t.Fatalf("VaultTotals mismatch: bytes=%d, files=%d, dirs=%d", totalBytes, fileCount, dirCount)
	}

	stats, err := store.Stats()
	if err != nil {
		t.Fatalf("Stats failed: %v", err)
	}
	if stats.VaultBytes != 15 || stats.FileCount != 2 || stats.DirCount != 1 {
		t.Fatalf("Stats values mismatch: %+v", stats)
	}
}

func TestStorage_ZipArchive(t *testing.T) {
	store, _ := newTestStorage(t)

	_ = store.CreateFile(bg, "/file1.txt", []byte("content 1"))
	_ = store.CreateFile(bg, "/file2.txt", []byte("content 2"))

	var buf bytes.Buffer
	err := store.WriteZipArchive(&buf, []string{"/file1.txt", "/file2.txt"})
	if err != nil {
		t.Fatalf("WriteZipArchive failed: %v", err)
	}
	if buf.Len() == 0 {
		t.Fatalf("Expected non-empty zip buffer")
	}
}

func TestStorage_ResizeImage(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 100, 100))
	for y := 0; y < 100; y++ {
		for x := 0; x < 100; x++ {
			img.Set(x, y, color.RGBA{R: 255, G: 0, B: 0, A: 255})
		}
	}

	resized := storage.ResizeImage(img, 50, 50)
	if resized.Bounds().Dx() != 50 || resized.Bounds().Dy() != 50 {
		t.Fatalf("Expected resized dimensions 50x50, got %dx%d", resized.Bounds().Dx(), resized.Bounds().Dy())
	}
}

func TestStorage_ResolveMimeType(t *testing.T) {
	tests := map[string]string{
		"video.mp4":           "video/mp4",
		"audio.mp3":           "audio/mpeg",
		"doc.pdf":             "application/pdf",
		"pic.jpg":             "image/jpeg",
		"notes.txt":           "text/plain; charset=utf-8",
		"page.html":           "text/html; charset=utf-8",
		"data.json":           "application/json",
		"other.unknownext123": "application/octet-stream",
	}

	for filename, expected := range tests {
		actual := storage.ResolveMimeType(filename)
		if actual != expected {
			t.Errorf("ResolveMimeType(%q) = %q; expected %q", filename, actual, expected)
		}
	}
}

func TestStorage_ConflictResolution(t *testing.T) {
	tmp := t.TempDir()
	_ = os.WriteFile(filepath.Join(tmp, "doc.txt"), []byte("data"), 0644)

	// skip
	p, name, ok := storage.ResolveConflictFilename(tmp, "doc.txt", "skip")
	if ok || p != "" || name != "" {
		t.Fatalf("Expected skip to return false, got ok=%v", ok)
	}

	// rename
	p, name, ok = storage.ResolveConflictFilename(tmp, "doc.txt", "rename")
	if !ok || name != "doc (1).txt" || !strings.HasSuffix(p, "doc (1).txt") {
		t.Fatalf("Expected rename to produce 'doc (1).txt', got name=%q path=%q", name, p)
	}

	// overwrite
	p, name, ok = storage.ResolveConflictFilename(tmp, "doc.txt", "overwrite")
	if !ok || name != "doc.txt" || !strings.HasSuffix(p, "doc.txt") {
		t.Fatalf("Expected overwrite to keep 'doc.txt', got name=%q path=%q", name, p)
	}
}

// dir_etag is the tag of the folder's own entry (its time and size). It moves
// when an entry is added, removed or renamed directly inside, and it does NOT
// move when a file inside is rewritten in place or something changes deeper.
// docs/client-api.md tells clients never to use it to skip a tree: this pins
// what that warning rests on.
func TestStorage_DirETagDescribesOnlyTheFoldersOwnEntry(t *testing.T) {
	store, root := newTestStorage(t)
	must(t, store.Mkdir(bg, "/top"))
	must(t, store.Mkdir(bg, "/top/sub"))
	must(t, store.CreateFile(bg, "/top/sub/deep.txt", []byte("one")))
	must(t, store.CreateFile(bg, "/top/file.txt", []byte("one")))

	age := func() {
		old := time.Now().Add(-time.Hour)
		for _, d := range []string{"top", "top/sub"} {
			must(t, os.Chtimes(filepath.Join(root, d), old, old))
		}
	}
	dirETag := func(rel string) string {
		t.Helper()
		fi, err := store.GetFileInfo(rel)
		must(t, err)
		if fi.DirETag == "" {
			t.Fatalf("%s has no dir_etag", rel)
		}
		return fi.DirETag
	}

	age()
	top, sub := dirETag("/top"), dirETag("/top/sub")

	// a file inside rewritten in place: nothing moves
	must(t, os.WriteFile(filepath.Join(root, "top", "file.txt"), []byte("rewritten in place, longer"), 0644))
	// a file two levels down rewritten, and one inside the subfolder rewritten
	must(t, os.WriteFile(filepath.Join(root, "top", "sub", "deep.txt"), []byte("rewritten too"), 0644))
	if got := dirETag("/top"); got != top {
		t.Fatalf("dir_etag of /top moved when files inside were rewritten: %s -> %s", top, got)
	}
	if got := dirETag("/top/sub"); got != sub {
		t.Fatalf("dir_etag of /top/sub moved when a file inside was rewritten: %s -> %s", sub, got)
	}

	// an entry added to /top/sub moves that folder's tag, but not its parent's
	must(t, store.CreateFile(bg, "/top/sub/another.txt", nil))
	if got := dirETag("/top/sub"); got == sub {
		t.Fatal("dir_etag of /top/sub did not move when an entry was added to it")
	}
	if got := dirETag("/top"); got != top {
		t.Fatalf("dir_etag of /top moved for a change one level down: %s -> %s", top, got)
	}

	// an entry added directly in /top moves it
	must(t, store.CreateFile(bg, "/top/direct.txt", nil))
	if got := dirETag("/top"); got == top {
		t.Fatal("dir_etag of /top did not move when an entry was added to it")
	}
}

func TestStorage_RootBlocksPostSafePathSymlinkSwap(t *testing.T) {
	store, root := newTestStorage(t)
	outsideDir := t.TempDir()
	outsideFile := filepath.Join(outsideDir, "secret.txt")
	must(t, os.WriteFile(outsideFile, []byte("top-secret-outside-root"), 0600))

	must(t, store.CreateFile(bg, "/legit.txt", []byte("public")))
	fullPath, err := store.SafePath("/legit.txt")
	must(t, err)

	// Simulate a TOCTOU symlink race occurring after SafePath succeeded:
	// replace /legit.txt with a relative symlink escaping the storage root.
	relEscape, err := filepath.Rel(root, outsideFile)
	must(t, err)
	must(t, os.Remove(fullPath))
	must(t, os.Symlink(relEscape, fullPath))

	if f, err := store.OpenFull(fullPath); err == nil {
		_ = f.Close()
		t.Fatal("expected OpenFull to block symlink escape after SafePath")
	} else if !errors.Is(err, storage.ErrInvalidPath) {
		t.Fatalf("expected ErrInvalidPath from OpenFull, got %v", err)
	}

	if _, err := store.StatFull(fullPath); !errors.Is(err, storage.ErrInvalidPath) {
		t.Fatalf("expected ErrInvalidPath from StatFull on escaping symlink, got %v", err)
	}

	if _, err := store.ReadFile("/legit.txt", 0); !errors.Is(err, storage.ErrInvalidPath) {
		t.Fatalf("expected ErrInvalidPath from ReadFile on escaping symlink, got %v", err)
	}

	// Verify a relative symlink staying inside root is permitted by os.Root.
	must(t, store.CreateFile(bg, "/inside.txt", []byte("inside-ok")))
	must(t, os.Symlink("inside.txt", filepath.Join(root, "inside-link.txt")))
	data, err := store.ReadFile("/inside-link.txt", 0)
	must(t, err)
	if string(data) != "inside-ok" {
		t.Fatalf("expected inside-ok, got %q", string(data))
	}
}

// *os.Root refuses every absolute symbolic link. One that points inside the
// storage folder ("ln -s /full/path/inside link") must keep working, as it did
// before the storage went through os.Root; one that points outside must not.
func TestStorage_AbsoluteSymlinksInsideTheRootStillWork(t *testing.T) {
	store, root := newTestStorage(t)
	must(t, store.CreateFile(bg, "/sub/f.txt", []byte("inside-ok")))
	must(t, os.Symlink(filepath.Join(root, "sub", "f.txt"), filepath.Join(root, "abs-file")))
	must(t, os.Symlink(filepath.Join(root, "sub"), filepath.Join(root, "abs-dir")))
	outside := filepath.Join(t.TempDir(), "secret.txt")
	must(t, os.WriteFile(outside, []byte("top-secret-outside-root"), 0600))
	must(t, os.Symlink(outside, filepath.Join(root, "abs-out")))

	for _, p := range []string{"/abs-file", "/abs-dir/f.txt"} {
		data, err := store.ReadFile(p, 0)
		if err != nil || string(data) != "inside-ok" {
			t.Fatalf("ReadFile(%s) = %q, %v; want inside-ok", p, data, err)
		}
		if _, err := store.GetFileInfo(p); err != nil {
			t.Fatalf("GetFileInfo(%s): %v", p, err)
		}
	}
	full, err := store.SafePath("/abs-dir/f.txt")
	must(t, err)
	if fi, err := store.LstatFull(full); err != nil || fi.Name() != "f.txt" {
		t.Fatalf("LstatFull through an absolute folder link = %v, %v", fi, err)
	}
	if fi, err := store.LstatFull(filepath.Join(root, "abs-file")); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("LstatFull of the link itself = %v, %v; want the link", fi, err)
	}

	items, _, _, err := store.ListDir("/", false, "", 0)
	must(t, err)
	seen := map[string]bool{}
	for _, it := range items {
		seen[it.Name] = true
	}
	if !seen["abs-file"] || !seen["abs-dir"] || seen["abs-out"] {
		t.Fatalf("listing = %v; want abs-file and abs-dir, not abs-out", seen)
	}

	if _, err := store.ReadFile("/abs-out", 0); !errors.Is(err, storage.ErrInvalidPath) {
		t.Fatalf("ReadFile through a link to outside = %v, want ErrInvalidPath", err)
	}
	full, err = store.SafePath("/sub/f.txt")
	must(t, err)
	must(t, os.Remove(full))
	must(t, os.Symlink(outside, full))
	if _, err := store.ReadFile("/abs-dir/f.txt", 0); !errors.Is(err, storage.ErrInvalidPath) {
		t.Fatalf("ReadFile through an inside link to a link outside = %v, want ErrInvalidPath", err)
	}
}
