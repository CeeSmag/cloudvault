package storage_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"testing"

	"cloudvault/internal/storage"
)

func BenchmarkSafePath(b *testing.B) {
	root := b.TempDir()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		if _, err := storage.SafePath(root, "/Documents/2026/report.pdf"); err != nil {
			b.Fatalf("SafePath failed: %v", err)
		}
	}
}

func BenchmarkListDir100(b *testing.B) {
	dir := b.TempDir()
	st, err := storage.New(storage.Options{
		RootDir:  filepath.Join(dir, "vault"),
		TrashDir: filepath.Join(dir, "trash"),
	})
	if err != nil {
		b.Fatalf("storage.New: %v", err)
	}
	b.Cleanup(func() { _ = st.Close() })

	ctx := context.Background()
	for i := range 100 {
		if err := st.CreateFile(ctx, fmt.Sprintf("/item-%03d.txt", i), []byte("hello world")); err != nil {
			b.Fatalf("seed file: %v", err)
		}
	}

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		items, _, _, err := st.ListDir("/", false, "", 0)
		if err != nil || len(items) != 100 {
			b.Fatalf("ListDir = %d, err = %v", len(items), err)
		}
	}
}

func BenchmarkWalkTree(b *testing.B) {
	dir := b.TempDir()
	st, err := storage.New(storage.Options{
		RootDir:  filepath.Join(dir, "vault"),
		TrashDir: filepath.Join(dir, "trash"),
	})
	if err != nil {
		b.Fatalf("storage.New: %v", err)
	}
	b.Cleanup(func() { _ = st.Close() })

	ctx := context.Background()
	for d := range 5 {
		for f := range 20 {
			p := fmt.Sprintf("/dir-%d/file-%02d.txt", d, f)
			if err := st.CreateFile(ctx, p, []byte("tree bench")); err != nil {
				b.Fatalf("seed tree file: %v", err)
			}
		}
	}

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		items, _, err := st.WalkTree("/", "", 500)
		if err != nil || len(items) == 0 {
			b.Fatalf("WalkTree = %d, err = %v", len(items), err)
		}
	}
}

func BenchmarkNormalizeAndReprDigest(b *testing.B) {
	sum := sha256.Sum256([]byte("cloudvault-benchmark-payload"))
	hexSum := hex.EncodeToString(sum[:])
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		norm, err := storage.NormalizeSHA256(hexSum)
		if err != nil {
			b.Fatalf("NormalizeSHA256: %v", err)
		}
		if d := storage.ReprDigest(norm); d == "" {
			b.Fatalf("empty ReprDigest")
		}
	}
}
