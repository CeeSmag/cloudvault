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
	start := 0
	for i := 0; i <= len(p); i++ {
		if i == len(p) || p[i] == '/' || p[i] == '\\' {
			if i-start == 2 && p[start] == '.' && p[start+1] == '.' {
				return true
			}
			start = i + 1
		}
	}
	return false
}

// RootRelPath converts a storage-relative path or an absolute path inside
// rootDir into the slash-free relative path format expected by *os.Root ("."
// for the root directory itself).
func RootRelPath(rootDir, relOrFull string) (string, error) {
	if hasDotDotSegment(relOrFull) || strings.IndexByte(relOrFull, 0) >= 0 {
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
	if target == cleanRoot {
		return ".", nil
	}
	rel := target[len(cleanRoot)+1:]
	if rel == "" {
		return ".", nil
	}
	if hasDotDotSegment(rel) {
		return "", fmt.Errorf("%w: path escapes root directory", ErrInvalidPath)
	}
	return rel, nil
}

// SafePath resolves relPath against rootDir, guarding against directory traversal and symlink escapes.
func SafePath(rootDir, relPath string) (string, error) {
	return safePathWithRoot(nil, rootDir, "", relPath)
}

func safePathWithRoot(root *os.Root, rootDir, cachedRealRoot, relPath string) (string, error) {
	if hasDotDotSegment(relPath) || strings.IndexByte(relPath, 0) >= 0 {
		return "", ErrInvalidPath
	}
	cleanRoot := filepath.Clean(rootDir)
	clean := filepath.Clean("/" + relPath)
	if clean == "/" || clean == "." {
		return cleanRoot, nil
	}
	rel := filepath.FromSlash(clean[1:])
	target := cleanRoot + string(filepath.Separator) + rel
	if !IsWithin(target, cleanRoot) {
		return "", fmt.Errorf("%w: path escapes root directory", ErrInvalidPath)
	}
	if root != nil && fastRootContainment(root, rel) {
		return target, nil
	}
	if err := verifySymlinkContainment(root, cleanRoot, cachedRealRoot, target); err != nil {
		return "", err
	}
	return target, nil
}

// fastRootContainment uses os.Root.Lstat (RESOLVE_BENEATH) to prove every path
// component stays inside rootDir without userspace EvalSymlinks traversal.
func fastRootContainment(root *os.Root, rel string) bool {
	fi, err := root.Lstat(rel)
	if err == nil && fi.Mode()&os.ModeSymlink == 0 {
		return true
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return false
	}
	parentRel := filepath.Dir(rel)
	if parentRel == "." {
		return true
	}
	pfi, perr := root.Lstat(parentRel)
	return perr == nil && pfi.Mode()&os.ModeSymlink == 0 && pfi.IsDir()
}

func verifySymlinkContainment(root *os.Root, cleanRoot, cachedRealRoot, target string) error {
	realRoot := cachedRealRoot
	if realRoot == "" {
		if r, err := filepath.EvalSymlinks(cleanRoot); err == nil {
			realRoot = r
		} else {
			realRoot = cleanRoot
		}
	}
	for existing := target; ; {
		if real, err := filepath.EvalSymlinks(existing); err == nil {
			if !IsWithin(filepath.Clean(real), realRoot) {
				return fmt.Errorf("%w: symbolic link escapes root directory", ErrInvalidPath)
			}
			return verifyRootStat(root, cleanRoot, realRoot, existing)
		}
		parent := filepath.Dir(existing)
		if parent == existing || !IsWithin(parent, cleanRoot) {
			return nil
		}
		existing = parent
	}
}

func verifyRootStat(root *os.Root, cleanRoot, realRoot, existing string) error {
	if root == nil {
		return nil
	}
	relExisting, err := filepath.Rel(cleanRoot, existing)
	if err != nil || relExisting == "." {
		return nil
	}
	_, statErr := rootRetry(root, cleanRoot, realRoot, existing, relExisting, root.Stat)
	if statErr != nil && !errors.Is(statErr, fs.ErrNotExist) && !errors.Is(statErr, fs.ErrPermission) {
		return fmt.Errorf("%w: symbolic link escapes root directory", ErrInvalidPath)
	}
	return nil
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
	f, err := rootRetry(s.root, s.rootDir, s.realRoot, fullPath, rel, s.root.Open)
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
	fi, err := rootRetry(s.root, s.rootDir, s.realRoot, fullPath, rel, s.root.Stat)
	if err != nil {
		return nil, mapRootErr(fullPath, err)
	}
	if name := filepath.Base(fullPath); fi.Name() != name {
		// reached through a resolved link: report the link's own name, as os.Stat does
		fi = namedFileInfo{fi, name}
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
	if err != nil && !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, fs.ErrPermission) {
		// an absolute symlink among the parent folders: resolve the parent
		// only, so the item itself is still not followed
		if relDir, ok := resolvedRootRel(s.rootDir, s.realRoot, filepath.Dir(fullPath)); ok {
			fi, err = s.root.Lstat(filepath.Join(relDir, filepath.Base(fullPath)))
		}
	}
	if err != nil {
		return nil, mapRootErr(fullPath, err)
	}
	return fi, nil
}

// namedFileInfo is a FileInfo under another name.
type namedFileInfo struct {
	os.FileInfo
	name string
}

func (n namedFileInfo) Name() string { return n.name }

// rootRetry runs op (a method of root) on rel. *os.Root refuses every
// absolute symbolic link, even one that points inside the storage folder (a
// link made with "ln -s /full/path"), which the storage has always allowed.
// When op fails that way, it runs again on the path with its links resolved,
// if that path is inside the storage folder. The retry still goes through
// root, so a link swapped in meanwhile cannot lead outside it.
func rootRetry[T any](root *os.Root, rootDir, cachedRealRoot, fullPath, rel string, op func(string) (T, error)) (T, error) {
	v, err := op(rel)
	if err == nil || errors.Is(err, fs.ErrNotExist) || errors.Is(err, fs.ErrPermission) {
		return v, err
	}
	if resolved, ok := resolvedRootRel(rootDir, cachedRealRoot, fullPath); ok && resolved != rel {
		if v2, err2 := op(resolved); err2 == nil {
			return v2, nil
		}
	}
	return v, err
}

// resolvedRootRel resolves every symbolic link in fullPath and returns the
// result relative to the storage folder (itself resolved), or false when it
// lies outside it or cannot be resolved.
func resolvedRootRel(rootDir, cachedRealRoot, fullPath string) (string, bool) {
	realRoot := cachedRealRoot
	if realRoot == "" {
		r, err := filepath.EvalSymlinks(filepath.Clean(rootDir))
		if err != nil {
			return "", false
		}
		realRoot = r
	}
	real, err := filepath.EvalSymlinks(fullPath)
	if err != nil || !IsWithin(filepath.Clean(real), realRoot) {
		return "", false
	}
	rel, err := filepath.Rel(realRoot, real)
	if err != nil || hasDotDotSegment(rel) {
		return "", false
	}
	return rel, true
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
