package storage

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSecurity_PurgeExpiredTrashRejectsPathTraversalID(t *testing.T) {
	outer := t.TempDir()
	victim := filepath.Join(outer, "victim.txt")
	if err := os.WriteFile(victim, []byte("precious"), 0o600); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(outer, "vault")
	st, err := New(Options{RootDir: root})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	badManifest := TrashItem{
		ID:           "../../victim.txt",
		Name:         "victim.txt",
		OriginalPath: "/victim.txt",
		DeletedAt:    time.Now().Add(-60 * 24 * time.Hour).Unix(),
		ExpiresAt:    time.Now().Add(-24 * time.Hour).Unix(),
	}
	data, _ := json.Marshal(badManifest)
	manifestPath := filepath.Join(st.TrashDir(), "1_deadbeef_ok.meta.json")
	if err := os.WriteFile(manifestPath, data, 0o600); err != nil {
		t.Fatal(err)
	}

	st.PurgeExpiredTrash()

	if _, err := os.Stat(victim); err != nil {
		t.Fatalf("tampered trash manifest deleted file outside trash: %v", err)
	}
}

func TestSecurity_RestoreTrashLongFilenameDoesNotDeadlockAndRejectsRoot(t *testing.T) {
	st, err := New(Options{RootDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	// 1. Long filename (245 bytes) trashed & restored over an existing collision.
	longName := strings.Repeat("a", 241) + ".txt"
	rel := "/" + longName
	if err := st.CreateFile(context.Background(), rel, []byte("v1")); err != nil {
		t.Fatal(err)
	}
	item, err := st.MoveToTrash(context.Background(), rel, "")
	if err != nil {
		t.Fatalf("MoveToTrash long filename failed: %v", err)
	}
	if err := st.CreateFile(context.Background(), rel, []byte("v2")); err != nil {
		t.Fatal(err)
	}
	res, err := st.RestoreTrash(context.Background(), item.ID)
	if err != nil {
		t.Fatalf("RestoreTrash long filename failed: %v", err)
	}
	if !res.Renamed || len(filepath.Base(res.Path)) > maxFilenameLen {
		t.Fatalf("unexpected restore result: %+v", res)
	}

	// 2. Tampered manifest targeting "/" must not restore outside rootDir.
	if err := os.WriteFile(filepath.Join(st.TrashDir(), "1_abcd1234_root"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	mData, _ := json.Marshal(TrashItem{ID: "1_abcd1234_root", Name: "root", OriginalPath: "/"})
	if err := os.WriteFile(filepath.Join(st.TrashDir(), "1_abcd1234_root.meta.json"), mData, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := st.RestoreTrash(context.Background(), "1_abcd1234_root"); err == nil {
		t.Fatal("RestoreTrash allowed restoring onto storage root")
	}
}

func TestSecurity_WriteZipArchiveExcludesInternalDirsAndSymlinkEscapes(t *testing.T) {
	outer := t.TempDir()
	secret := filepath.Join(outer, "host-secret.txt")
	if err := os.WriteFile(secret, []byte("SECRET"), 0o600); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(outer, "vault")
	st, err := New(Options{RootDir: root})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	if err := st.CreateFile(context.Background(), "/hello.txt", []byte("world")); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, ".cache", "index"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, ".cache", "index", "items.db"), []byte("db"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(st.TrashDir(), "secret.meta.json"), []byte("trash"), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = os.Symlink(secret, filepath.Join(root, "escape.txt"))

	var buf bytes.Buffer
	if err := st.WriteZipArchive(&buf, []string{"/"}); err != nil {
		t.Fatalf("WriteZipArchive failed: %v", err)
	}
	zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatalf("invalid zip: %v", err)
	}
	var names []string
	for _, f := range zr.File {
		names = append(names, f.Name)
		if strings.Contains(f.Name, ".cache") || strings.Contains(f.Name, ".trash") || strings.Contains(f.Name, "escape.txt") {
			t.Fatalf("zip leaked forbidden entry %q", f.Name)
		}
		if strings.HasPrefix(f.Name, "vault/") {
			t.Fatalf("zip leaked host rootDir basename in %q", f.Name)
		}
	}
	if len(names) != 1 || names[0] != "archive/hello.txt" {
		t.Fatalf("unexpected zip entries: %v", names)
	}
}

func TestSecurity_LoadUploadMetaRejectsOutsideSpoolTmpPath(t *testing.T) {
	outer := t.TempDir()
	victim := filepath.Join(outer, "victim.txt")
	if err := os.WriteFile(victim, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := New(Options{RootDir: filepath.Join(outer, "vault")})
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	spoolDir, err := st.UploadSpoolDir()
	if err != nil {
		t.Fatal(err)
	}
	bad := ActiveUpload{
		UploadID:     "upload_escape_1",
		TmpPath:      victim,
		BytesRcvd:    0,
		LastActivity: time.Now(),
	}
	data, _ := json.Marshal(&bad)
	if err := os.WriteFile(uploadMetaPath(spoolDir, bad.UploadID), data, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := st.LoadUploadMeta(bad.UploadID); err == nil {
		t.Fatal("LoadUploadMeta accepted TmpPath outside UploadSpoolDir")
	}
	if _, err := os.Stat(victim); err != nil {
		t.Fatalf("victim file disappeared: %v", err)
	}
}
