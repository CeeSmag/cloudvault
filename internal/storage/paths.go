package storage

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// IsWithin reports whether p is dir or inside dir (both cleaned).
func IsWithin(p, dir string) bool {
	return p == dir || strings.HasPrefix(p, dir+string(filepath.Separator))
}

// SafePath resolves relPath against rootDir, guarding against directory traversal and symlink escapes.
func SafePath(rootDir, relPath string) (string, error) {
	if strings.Contains(relPath, "..") || strings.Contains(relPath, "\x00") {
		return "", ErrInvalidPath
	}
	clean := filepath.Clean("/" + relPath)
	target := filepath.Join(rootDir, filepath.FromSlash(clean))
	cleanRoot := filepath.Clean(rootDir)
	if !IsWithin(target, cleanRoot) {
		return "", fmt.Errorf("%w: path escapes root directory", ErrInvalidPath)
	}

	// Symlink containment: resolve deepest existing ancestor and ensure it stays inside root.
	realRoot, err := filepath.EvalSymlinks(cleanRoot)
	if err != nil {
		realRoot = cleanRoot
	}
	existing := target
	for {
		if real, err := filepath.EvalSymlinks(existing); err == nil {
			if !IsWithin(filepath.Clean(real), realRoot) {
				return "", fmt.Errorf("%w: symbolic link escapes root directory", ErrInvalidPath)
			}
			break
		}
		parent := filepath.Dir(existing)
		if parent == existing || !IsWithin(parent, cleanRoot) {
			break
		}
		existing = parent
	}

	return target, nil
}

// ItemExists reports whether relPath names an existing item inside rootDir.
func ItemExists(rootDir, relPath string) bool {
	full, err := SafePath(rootDir, relPath)
	if err != nil {
		return false
	}
	_, err = os.Stat(full)
	return err == nil
}

// ToRelPath turns an absolute path inside rootDir into a normalized relative slash path starting with "/".
func ToRelPath(rootDir, fullPath string) string {
	rel, err := filepath.Rel(rootDir, fullPath)
	if err != nil || rel == "." {
		return "/"
	}
	return "/" + filepath.ToSlash(rel)
}
