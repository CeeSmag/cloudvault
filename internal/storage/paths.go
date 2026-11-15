package storage

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// IsWithin reports whether p is dir or inside dir (both cleaned).
func IsWithin(p, dir string) bool {
	return p == dir || strings.HasPrefix(p, dir+string(filepath.Separator))
}

// hasDotDotSegment reports whether any slash- or backslash-separated part of p is "..".
func hasDotDotSegment(p string) bool {
	for _, seg := range strings.FieldsFunc(p, func(r rune) bool { return r == '/' || r == '\\' }) {
		if seg == ".." {
			return true
		}
	}
	return false
}

// RootRelPath converts a storage-relative path or an absolute path inside
// rootDir into the slash-free relative path format expected by *os.Root ("."
// for the root directory itself).
func RootRelPath(rootDir, relOrFull string) (string, error) {
	if hasDotDotSegment(relOrFull) || strings.Contains(relOrFull, "\x00") {
		return "", ErrInvalidPath
	}
	cleanRoot := filepath.Clean(rootDir)
	var target string
	if filepath.IsAbs(relOrFull) && IsWithin(filepath.Clean(relOrFull), cleanRoot) {
		target = filepath.Clean(relOrFull)
	} else {
		clean := filepath.Clean("/" + relOrFull)
		target = filepath.Join(cleanRoot, filepath.FromSlash(clean))
	}
	if !IsWithin(target, cleanRoot) {
		return "", fmt.Errorf("%w: path escapes root directory", ErrInvalidPath)
	}
	rel, err := filepath.Rel(cleanRoot, target)
	if err != nil || hasDotDotSegment(rel) {
		return "", fmt.Errorf("%w: path escapes root directory", ErrInvalidPath)
	}
	return rel, nil
}

// SafePath resolves relPath against rootDir, guarding against directory traversal and symlink escapes.
func SafePath(rootDir, relPath string) (string, error) {
	return safePathWithRoot(nil, rootDir, relPath)
}

func safePathWithRoot(root *os.Root, rootDir, relPath string) (string, error) {
	// Only a whole ".." segment climbs out of a folder. Two dots inside a name
	// ("Wait... what.mkv", "a..b") are ordinary file names.
	if hasDotDotSegment(relPath) || strings.Contains(relPath, "\x00") {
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
			if root != nil {
				if relExisting, relErr := filepath.Rel(cleanRoot, existing); relErr == nil && relExisting != "." {
					if _, statErr := root.Stat(relExisting); statErr != nil && !errors.Is(statErr, fs.ErrNotExist) && !errors.Is(statErr, fs.ErrPermission) {
						return "", fmt.Errorf("%w: symbolic link escapes root directory", ErrInvalidPath)
					}
				}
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

// Open resolves relPath and opens the file through the Storage's *os.Root
// handle so kernel-level RESOLVE_BENEATH prevents symlink TOCTOU escapes
// between path validation and file open.
func (s *Storage) Open(relPath string) (*os.File, string, error) {
	fullPath, err := s.SafePath(relPath)
	if err != nil {
		return nil, "", err
	}
	f, err := s.OpenFull(fullPath)
	if err != nil {
		return nil, "", err
	}
	return f, fullPath, nil
}

// OpenFull opens an absolute path inside the storage root using *os.Root.
func (s *Storage) OpenFull(fullPath string) (*os.File, error) {
	rel, err := RootRelPath(s.rootDir, fullPath)
	if err != nil {
		return nil, err
	}
	if s.root == nil {
		return os.Open(fullPath)
	}
	f, err := s.root.Open(rel)
	if err != nil {
		return nil, mapRootErr(fullPath, err)
	}
	return f, nil
}

// StatFull stats an absolute path inside the storage root using *os.Root.
func (s *Storage) StatFull(fullPath string) (os.FileInfo, error) {
	rel, err := RootRelPath(s.rootDir, fullPath)
	if err != nil {
		return nil, err
	}
	if s.root == nil {
		return os.Stat(fullPath)
	}
	fi, err := s.root.Stat(rel)
	if err != nil {
		return nil, mapRootErr(fullPath, err)
	}
	return fi, nil
}

// LstatFull lstats an absolute path inside the storage root using *os.Root.
func (s *Storage) LstatFull(fullPath string) (os.FileInfo, error) {
	rel, err := RootRelPath(s.rootDir, fullPath)
	if err != nil {
		return nil, err
	}
	if s.root == nil {
		return os.Lstat(fullPath)
	}
	fi, err := s.root.Lstat(rel)
	if err != nil {
		return nil, mapRootErr(fullPath, err)
	}
	return fi, nil
}

func mapRootErr(fullPath string, err error) error {
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, fs.ErrPermission) {
		return err
	}
	if _, lerr := os.Lstat(fullPath); lerr == nil {
		return fmt.Errorf("%w: symbolic link escapes root directory: %w", ErrInvalidPath, err)
	}
	return err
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
