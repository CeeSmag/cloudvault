package storage

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// Namespace changes (create, rename, move, copy, trash, restore, delete) are
// durable before they are answered: the folders whose entries changed are
// flushed with SyncDir, so a power cut cannot undo a change the client was
// told about. Only the folders a change touched are flushed.
//
// A SyncDir error makes the operation answer an error (500) although the
// change was made and is visible: it is not rolled back, because undoing it
// would need the same disk that just refused to sync, and the journal records
// what is really there. The client must look at the state again (the change
// feed, or a listing) before it retries.

// syncDir is SyncDir, except in tests.
func (s *Storage) syncDir(dir string) error {
	if h := s.hooks.Load(); h != nil && h.SyncDir != nil {
		return h.SyncDir(dir)
	}
	return SyncDir(dir)
}

// syncDirs flushes each distinct folder in dirs. Every folder is tried; the
// first error is returned.
func (s *Storage) syncDirs(dirs ...string) error {
	var first error
	seen := make(map[string]bool, len(dirs))
	for _, d := range dirs {
		d = filepath.Clean(d)
		if seen[d] {
			continue
		}
		seen[d] = true
		if err := s.syncDir(d); err != nil && first == nil {
			first = fmt.Errorf("syncing %s: %w", s.ToRelPath(d), err)
		}
	}
	return first
}

// syncTree flushes every folder in the tree at root (file data is flushed when
// it is written). A move that copies must do this before it deletes the source.
func (s *Storage) syncTree(root string) error {
	var dirs []string
	walkErr := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			dirs = append(dirs, path)
		}
		return nil
	})
	if walkErr != nil {
		return fmt.Errorf("reading the copied tree: %w", walkErr)
	}
	return s.syncDirs(dirs...)
}

// copyThenRemove moves src to dst by copying (the two are on different file
// systems), flushing the copy, and only then removing src. A copy that fails
// is removed again, so dst is not left half made. dst must not exist.
func (s *Storage) copyThenRemove(src, dst string) error {
	if err := s.CopyInternal(src, dst); err != nil {
		_ = os.RemoveAll(dst)
		return err
	}
	if err := s.syncTree(dst); err != nil {
		_ = os.RemoveAll(dst)
		return err
	}
	return os.RemoveAll(src)
}
