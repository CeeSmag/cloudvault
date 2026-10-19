package storage

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// The scrub reads the file that was verified longest ago first, and a file
// that was never verified before any that was. Every file here is damaged, so
// the order the damage is reported in is the order the files were read in.
func TestScrubReadsOldestVerificationFirst(t *testing.T) {
	dir := t.TempDir()
	st, err := New(Options{RootDir: filepath.Join(dir, "v"), TrashDir: filepath.Join(dir, "v", ".trash")})
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	mk := func(name string, verifiedDaysAgo int) {
		p := filepath.Join(st.RootDir(), name)
		if err := os.WriteFile(p, []byte("content of "+name), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := CheckFile(context.Background(), p, CheckOptions{}); err != nil {
			t.Fatal(err)
		}
		info, _ := os.Stat(p)
		if RecordedChecksum(p, info).SHA256 == "" {
			t.Skip("filesystem keeps no extended attributes")
		}
		if verifiedDaysAgo > 0 {
			val := checksumRecord(info, "") + strconv.FormatInt(now.Add(-time.Duration(verifiedDaysAgo)*24*time.Hour).Unix(), 10)
			if err := unix.Setxattr(p, verifiedAttr, []byte(val), 0); err != nil {
				t.Skip("filesystem keeps no extended attributes")
			}
		}
		// flip a byte in place and keep the mtime: silent damage
		data, _ := os.ReadFile(p)
		data[0] ^= 0xff
		_ = os.WriteFile(p, data, 0o644)
		_ = os.Chtimes(p, info.ModTime(), info.ModTime())
	}
	mk("recent.bin", 10)
	mk("oldest.bin", 40)
	mk("never.bin", 0)
	mk("fresh.bin", 1) // verified yesterday: not due yet

	var found []string
	st.ScrubOnce(make(chan struct{}), ScrubOptions{
		Sleep:     func(time.Duration, <-chan struct{}) bool { return true },
		OnDamaged: func(rel string, _ ChecksumResult) { found = append(found, rel) },
	})
	want := []string{"/never.bin", "/oldest.bin", "/recent.bin"}
	if !slices.Equal(found, want) {
		t.Fatalf("files were read in the order %v, want %v (and not /fresh.bin)", found, want)
	}
}
