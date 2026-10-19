package storage_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"cloudvault/internal/storage"
)

// damageFile flips one byte in place and puts the modification time back, so
// size and mtime stay as they were: the shape of silent disk damage.
func damageFile(t *testing.T, path string) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	data[0] ^= 0xff
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
}

// recordedFile writes a file and lets the server record its checksum. It skips
// the test on a filesystem that keeps no extended attributes.
func recordedFile(t *testing.T, content []byte) (path, good string) {
	t.Helper()
	path = filepath.Join(t.TempDir(), "f.bin")
	if err := os.WriteFile(path, content, 0o644); err != nil {
		t.Fatal(err)
	}
	good = sumOf(content)
	res, err := storage.CheckFile(context.Background(), path, storage.CheckOptions{})
	if err != nil || res.SHA256 != good {
		t.Fatalf("first check: %+v %v", res, err)
	}
	if res, _ = storage.CheckFile(context.Background(), path, storage.CheckOptions{}); !res.Cached {
		t.Skip("filesystem keeps no extended attributes, so nothing can be recorded")
	}
	return path, good
}

func TestRefreshKeepsTheRecordWhenTheBytesChange(t *testing.T) {
	ctx := context.Background()
	content := []byte("some stored content")
	path, good := recordedFile(t, content)
	damageFile(t, path)
	bad := sumOf(append([]byte{content[0] ^ 0xff}, content[1:]...))

	// Without refresh the record answers, and nothing is known yet.
	res, _ := storage.CheckFile(ctx, path, storage.CheckOptions{})
	if !res.Cached || res.SHA256 != good || res.Damaged {
		t.Fatalf("before refresh: %+v", res)
	}

	res, err := storage.CheckFile(ctx, path, storage.CheckOptions{Refresh: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.SHA256 != bad || !res.Changed || !res.Damaged || res.Previous != good || !res.NewlyDamaged || res.DamagedSum != bad {
		t.Fatalf("refresh did not report the damage: %+v", res)
	}
	foundAt := res.DamagedAt

	// The record was NOT overwritten with the damaged hash.
	info, _ := os.Stat(path)
	rec := storage.RecordedChecksum(path, info)
	if rec.SHA256 != good || !rec.Damaged || rec.DamagedSum != bad || rec.DamagedAt != foundAt {
		t.Fatalf("record after the refresh: %+v", rec)
	}
	if res, _ = storage.CheckFile(ctx, path, storage.CheckOptions{}); !res.Cached || res.SHA256 != good || !res.Damaged || res.DamagedSum != bad {
		t.Fatalf("a plain call must still answer with the good hash and the damage: %+v", res)
	}

	// Refreshing again says the same and does not report a new finding.
	time.Sleep(1100 * time.Millisecond)
	res, _ = storage.CheckFile(ctx, path, storage.CheckOptions{Refresh: true})
	if !res.Damaged || res.NewlyDamaged || res.DamagedAt != foundAt || res.Previous != good {
		t.Fatalf("second refresh: %+v (first found at %d)", res, foundAt)
	}
}

func TestGoodBytesComingBackClearTheMark(t *testing.T) {
	ctx := context.Background()
	path, good := recordedFile(t, []byte("restorable"))
	damageFile(t, path)
	if res, _ := storage.CheckFile(ctx, path, storage.CheckOptions{Refresh: true}); !res.Damaged {
		t.Fatal("damage not found")
	}
	damageFile(t, path) // flipping the same byte again restores the original
	res, _ := storage.CheckFile(ctx, path, storage.CheckOptions{Refresh: true})
	if res.SHA256 != good || res.Changed || res.Damaged {
		t.Fatalf("after the restore: %+v", res)
	}
	info, _ := os.Stat(path)
	if rec := storage.RecordedChecksum(path, info); rec.Damaged || rec.SHA256 != good {
		t.Fatalf("mark not cleared: %+v", rec)
	}
}

func TestAcceptAdoptsTheBytesOnDisk(t *testing.T) {
	ctx := context.Background()
	content := []byte("keep whatever is on the server")
	path, good := recordedFile(t, content)
	damageFile(t, path)
	bad := sumOf(append([]byte{content[0] ^ 0xff}, content[1:]...))

	// Accepting a hash the file does not have changes nothing.
	_, err := storage.CheckFile(ctx, path, storage.CheckOptions{Refresh: true, Accept: true, Expect: sumOf([]byte("other"))})
	if !errors.Is(err, storage.ErrAcceptMismatch) {
		t.Fatalf("accept of a wrong hash: %v", err)
	}
	if res, _ := storage.CheckFile(ctx, path, storage.CheckOptions{}); res.SHA256 != good {
		t.Fatalf("a refused accept changed the record: %+v", res)
	}

	res, err := storage.CheckFile(ctx, path, storage.CheckOptions{Refresh: true, Accept: true, Expect: bad})
	if err != nil || !res.Accepted || res.SHA256 != bad || res.Previous != good || res.Damaged {
		t.Fatalf("accept: %+v %v", res, err)
	}
	res, _ = storage.CheckFile(ctx, path, storage.CheckOptions{})
	if !res.Cached || res.SHA256 != bad || res.Damaged {
		t.Fatalf("after accept the record must be the new hash: %+v", res)
	}
	// A later refresh finds nothing wrong.
	if res, _ = storage.CheckFile(ctx, path, storage.CheckOptions{Refresh: true}); res.Changed || res.Damaged {
		t.Fatalf("refresh after accept: %+v", res)
	}
}

func TestAcceptWithoutExpectedHashAndWithoutRecord(t *testing.T) {
	path := filepath.Join(t.TempDir(), "n.bin")
	if err := os.WriteFile(path, []byte("never hashed"), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := storage.CheckFile(context.Background(), path, storage.CheckOptions{Refresh: true, Accept: true})
	if err != nil || !res.Accepted || res.Changed || res.SHA256 != sumOf([]byte("never hashed")) {
		t.Fatalf("%+v %v", res, err)
	}
}

func TestAChangedFileIsNotDamage(t *testing.T) {
	ctx := context.Background()
	path, _ := recordedFile(t, []byte("first version"))
	// Another size (and time): the record no longer applies; this is a new file.
	if err := os.WriteFile(path, []byte("a different, longer version"), 0o644); err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(path, later, later); err != nil {
		t.Fatal(err)
	}
	res, err := storage.CheckFile(ctx, path, storage.CheckOptions{Refresh: true})
	if err != nil || res.Changed || res.Damaged || res.SHA256 != sumOf([]byte("a different, longer version")) {
		t.Fatalf("%+v %v", res, err)
	}
	if res, _ = storage.CheckFile(ctx, path, storage.CheckOptions{}); !res.Cached {
		t.Fatal("the new version was not recorded")
	}
}

func TestSetTimesKeepsTheRecordAndTheMark(t *testing.T) {
	root := t.TempDir()
	st, err := storage.New(storage.Options{RootDir: filepath.Join(root, "vault"), TrashDir: filepath.Join(root, "trash")})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(st.RootDir(), "t.bin")
	content := []byte("touch me")
	if err := os.WriteFile(path, content, 0o644); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	good := sumOf(content)
	if _, err := storage.CheckFile(ctx, path, storage.CheckOptions{}); err != nil {
		t.Fatal(err)
	}
	if res, _ := storage.CheckFile(ctx, path, storage.CheckOptions{}); !res.Cached {
		t.Skip("filesystem keeps no extended attributes")
	}
	damageFile(t, path)
	if res, _ := storage.CheckFile(ctx, path, storage.CheckOptions{Refresh: true}); !res.Damaged {
		t.Fatal("damage not found")
	}

	newTime := time.Now().Add(-48 * time.Hour).UnixMilli()
	if _, _, err := st.SetTimes("/t.bin", 0, newTime, ""); err != nil {
		t.Fatal(err)
	}
	res, _ := storage.CheckFile(ctx, path, storage.CheckOptions{})
	if !res.Cached || res.SHA256 != good || !res.Damaged {
		t.Fatalf("a touch must not hide the damage or drop the record: %+v", res)
	}
}

func TestConcurrentRefreshesOfADamagedFile(t *testing.T) {
	ctx := context.Background()
	path, good := recordedFile(t, []byte("raced over"))
	damageFile(t, path)
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if res, err := storage.CheckFile(ctx, path, storage.CheckOptions{Refresh: true}); err != nil || !res.Damaged || res.Previous != good {
				t.Errorf("%+v %v", res, err)
			}
		}()
	}
	wg.Wait()
}
