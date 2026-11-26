package storage

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func FuzzSafePathAndRootRelPath(f *testing.F) {
	seeds := []string{
		"",
		"/",
		"/Documents/file.txt",
		"..",
		"/../etc/passwd",
		"/a/../../etc/passwd",
		"/a\\..\\..\\secret",
		"/file\x00.txt",
		"/Wait... what.mkv",
		"/a..b/c..d",
		"/././nested/./item",
		"//double//slashes//",
		"/%2e%2e/etc/passwd",
		"/escape-link/passwd",
	}
	for _, s := range seeds {
		f.Add(s)
	}

	rootDir := f.TempDir()
	outsideDir := f.TempDir()
	_ = os.WriteFile(filepath.Join(outsideDir, "secret.txt"), []byte("nope"), 0600)
	_ = os.Symlink(outsideDir, filepath.Join(rootDir, "escape-link"))

	realRoot, err := filepath.EvalSymlinks(rootDir)
	if err != nil {
		f.Fatalf("eval symlinks on temp root: %v", err)
	}

	f.Fuzz(func(t *testing.T, rel string) {
		got, err := SafePath(rootDir, rel)
		if err == nil {
			if !IsWithin(filepath.Clean(got), filepath.Clean(rootDir)) {
				t.Fatalf("SafePath(%q) = %q escaped root %q", rel, got, rootDir)
			}
			if strings.Contains(got, "\x00") {
				t.Fatalf("SafePath(%q) returned NUL byte", rel)
			}
			if eval, eerr := filepath.EvalSymlinks(got); eerr == nil {
				if !IsWithin(filepath.Clean(eval), filepath.Clean(realRoot)) {
					t.Fatalf("SafePath(%q) resolved symlink %q outside realRoot %q", rel, eval, realRoot)
				}
			}
		}

		rootRel, rerr := RootRelPath(rootDir, rel)
		if rerr == nil {
			if hasDotDotSegment(rootRel) || strings.Contains(rootRel, "\x00") {
				t.Fatalf("RootRelPath(%q) returned unsafe rel %q", rel, rootRel)
			}
			joined := filepath.Join(rootDir, rootRel)
			if !IsWithin(filepath.Clean(joined), filepath.Clean(rootDir)) {
				t.Fatalf("RootRelPath(%q) joined %q escaped root %q", rel, joined, rootDir)
			}
		}
	})
}
