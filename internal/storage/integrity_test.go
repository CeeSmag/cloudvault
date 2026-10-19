package storage_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"cloudvault/internal/storage"
)

func sumOf(data []byte) string {
	s := sha256.Sum256(data)
	return hex.EncodeToString(s[:])
}

func TestWriteFileAtomicReplacesContentAndLeavesNoTemp(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "doc.txt")
	if err := os.WriteFile(target, []byte("old content"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := storage.WriteFileAtomic(target, []byte("new"), 0644); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(target)
	if string(got) != "new" {
		t.Fatalf("content = %q", got)
	}
	if fi, _ := os.Stat(target); fi.Mode().Perm() != 0644 {
		t.Fatalf("mode = %v, want 0644", fi.Mode().Perm())
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Fatalf("directory holds %d entries after the write, want only the target", len(entries))
	}
}

// Concurrent saves of one file never interleave: the result is exactly one of
// the written contents.
func TestWriteFileAtomicConcurrentWritersDoNotInterleave(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "shared.txt")
	var wg sync.WaitGroup
	contents := make([][]byte, 12)
	for i := range contents {
		contents[i] = bytes.Repeat([]byte{byte('a' + i)}, 64*1024)
	}
	for _, c := range contents {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := storage.WriteFileAtomic(target, c, 0644); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()

	got, _ := os.ReadFile(target)
	for _, c := range contents {
		if bytes.Equal(got, c) {
			entries, _ := os.ReadDir(dir)
			if len(entries) != 1 {
				t.Fatalf("temp files left behind: %d entries", len(entries))
			}
			return
		}
	}
	t.Fatal("file holds a mix of the concurrent writes")
}

func TestWriteFileAtomicFailsCleanlyWithoutDirectory(t *testing.T) {
	err := storage.WriteFileAtomic(filepath.Join(t.TempDir(), "missing", "f.txt"), []byte("x"), 0644)
	if err == nil {
		t.Fatal("expected an error for a missing directory")
	}
}

func TestSyncDirToleratesRealDirectoryAndReportsMissing(t *testing.T) {
	if err := storage.SyncDir(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if err := storage.SyncDir(filepath.Join(t.TempDir(), "nope")); err == nil {
		t.Fatal("expected an error for a missing directory")
	}
}

func TestNormalizeSHA256(t *testing.T) {
	good := sumOf([]byte("x"))
	if got, err := storage.NormalizeSHA256("  " + strings.ToUpper(good) + "\n"); err != nil || got != good {
		t.Fatalf("got %q, %v", got, err)
	}
	for _, bad := range []string{"", "abc", good[:63], good + "0", strings.Repeat("g", 64)} {
		if _, err := storage.NormalizeSHA256(bad); !errors.Is(err, storage.ErrInvalidChecksum) {
			t.Errorf("%q accepted (err %v)", bad, err)
		}
	}
}

func TestReprDigestFormat(t *testing.T) {
	// SHA-256 of the empty input, as in RFC 9530 examples.
	got := storage.ReprDigest("e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855")
	want := "sha-256=:47DEQpj8HBSa+/TImW+5JCeuQeRkm5NMpJWZG3hSuFU=:"
	if got != want {
		t.Fatalf("ReprDigest = %q, want %q", got, want)
	}
	if storage.ReprDigest("zz") != "" {
		t.Fatal("invalid hex must give no header value")
	}
}

func TestFileSHA256RecordsAndInvalidates(t *testing.T) {
	path := filepath.Join(t.TempDir(), "f.bin")
	first := []byte("first version")
	if err := os.WriteFile(path, first, 0644); err != nil {
		t.Fatal(err)
	}

	sum, cached, err := storage.FileSHA256(context.Background(), path, false)
	if err != nil || cached || sum != sumOf(first) {
		t.Fatalf("first call: %q cached=%v err=%v", sum, cached, err)
	}
	_, cached, _ = storage.FileSHA256(context.Background(), path, false)
	if !cached {
		t.Skip("filesystem keeps no extended attributes, so nothing can be recorded")
	}

	// Same size, different content, different mtime: the record must not apply.
	second := []byte("other version")
	if len(second) != len(first) {
		t.Fatal("test needs equal sizes")
	}
	if err := os.WriteFile(path, second, 0644); err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(path, later, later); err != nil {
		t.Fatal(err)
	}
	sum, cached, err = storage.FileSHA256(context.Background(), path, false)
	if err != nil || cached || sum != sumOf(second) {
		t.Fatalf("after change: %q cached=%v err=%v", sum, cached, err)
	}

	// refresh re-reads the file even though a record is valid.
	if _, cached, _ = storage.FileSHA256(context.Background(), path, true); cached {
		t.Fatal("refresh served the recorded value")
	}
}

func TestFileSHA256RejectsDirectoriesAndHonoursCancel(t *testing.T) {
	if _, _, err := storage.FileSHA256(context.Background(), t.TempDir(), false); !errors.Is(err, storage.ErrNotAFile) {
		t.Fatalf("directory: %v", err)
	}
	path := filepath.Join(t.TempDir(), "big.bin")
	if err := os.WriteFile(path, bytes.Repeat([]byte("x"), 1<<20), 0644); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := storage.FileSHA256(ctx, path, true); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled hash returned %v", err)
	}
}

func TestVerifySpool(t *testing.T) {
	path := filepath.Join(t.TempDir(), "spool")
	data := []byte("ten bytes!")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	if sum, err := storage.VerifySpool(ctx, path, 0, ""); err != nil || sum != "" {
		t.Fatalf("nothing declared: %q, %v", sum, err)
	}
	if sum, err := storage.VerifySpool(ctx, path, int64(len(data)), sumOf(data)); err != nil || sum != sumOf(data) {
		t.Fatalf("matching: %q, %v", sum, err)
	}
	if _, err := storage.VerifySpool(ctx, path, 11, ""); !errors.Is(err, storage.ErrSizeMismatch) {
		t.Fatalf("wrong size: %v", err)
	}
	if _, err := storage.VerifySpool(ctx, path, 0, sumOf([]byte("other"))); !errors.Is(err, storage.ErrChecksumMismatch) {
		t.Fatalf("wrong checksum: %v", err)
	}
	// A size mismatch is reported before any hashing is done.
	if _, err := storage.VerifySpool(ctx, path, 99, sumOf([]byte("other"))); !errors.Is(err, storage.ErrSizeMismatch) {
		t.Fatalf("size must win over checksum: %v", err)
	}
	if _, err := storage.VerifySpool(ctx, filepath.Join(t.TempDir(), "gone"), 0, ""); err == nil {
		t.Fatal("missing spool must fail")
	}
}

func TestMoveUploadIntoPlacePublishesWholeFileWithMode(t *testing.T) {
	store, root := newTestStorage(t)
	spool, err := store.UploadSpoolDir()
	if err != nil {
		t.Fatal(err)
	}
	tmp := filepath.Join(spool, storage.UploadTempPrefix+"move")
	if err := os.WriteFile(tmp, []byte("payload"), 0600); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(root, "final.bin")
	if err := store.MoveUploadIntoPlace(tmp, dest, store.NewReserveGuard()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(tmp); !os.IsNotExist(err) {
		t.Fatalf("spool file still there (%v)", err)
	}
	got, _ := os.ReadFile(dest)
	if string(got) != "payload" {
		t.Fatalf("dest = %q", got)
	}
	if fi, _ := os.Stat(dest); fi.Mode().Perm() != 0644 {
		t.Fatalf("mode = %v, want 0644", fi.Mode().Perm())
	}
}

func TestWriteFileKeepsTempFilesOutOfListings(t *testing.T) {
	store, root := newTestStorage(t)
	if err := os.WriteFile(filepath.Join(root, ".cv-write-leftover"), []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := store.WriteFile("/a.txt", []byte("hello"), ""); err != nil {
		t.Fatal(err)
	}
	items, _, _, err := store.ListDir("/", false, "", 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range items {
		if strings.HasPrefix(it.Name, ".cv-") {
			t.Fatalf("listing shows temp file %s", it.Name)
		}
	}
	if len(items) != 1 || items[0].Name != "a.txt" {
		t.Fatalf("listing = %v", fmt.Sprint(items))
	}
}
