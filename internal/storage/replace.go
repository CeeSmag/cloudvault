package storage

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/unix"
)

// TestHooks replace file system calls whose failure is hard to cause for real.
// They are for tests only (SetTestHooks); nil fields mean the real call.
type TestHooks struct {
	// Rename replaces os.Rename for the moves of cut, copy and trash.
	Rename func(oldpath, newpath string) error
	// SyncDir replaces SyncDir (the fsync of a folder after a change in it).
	SyncDir func(dir string) error
	// IndexWalkLock runs before the item index walk takes the namespace lock
	// for a batch (a test holds the walk here to keep the index not ready).
	IndexWalkLock func()
	// AfterEventNumbered runs in emitEvent between the numbering of an event and
	// the stamping of its row (a test holds the event here).
	AfterEventNumbered func(ev ChangeEvent)
}

// SetTestHooks installs hooks (nil removes them). Call it before the storage is
// used from several goroutines; it is safe to call at any time.
func (s *Storage) SetTestHooks(h *TestHooks) { s.hooks.Store(h) }

// rename is os.Rename, except in tests.
func (s *Storage) rename(oldpath, newpath string) error {
	if h := s.hooks.Load(); h != nil && h.Rename != nil {
		return h.Rename(oldpath, newpath)
	}
	return os.Rename(oldpath, newpath)
}

// renameNoReplace renames oldpath to newpath and fails with ErrDestinationExists
// instead of replacing something already at newpath. The kernel decides
// (renameat2 RENAME_NOREPLACE), so a file that appears between a caller's check
// and the rename is not overwritten. On a file system without the flag it falls
// back to check-then-rename.
func (s *Storage) renameNoReplace(oldpath, newpath string) error {
	if h := s.hooks.Load(); h != nil && h.Rename != nil {
		if _, err := os.Lstat(newpath); err == nil {
			return ErrDestinationExists
		}
		return h.Rename(oldpath, newpath)
	}
	err := unix.Renameat2(unix.AT_FDCWD, oldpath, unix.AT_FDCWD, newpath, unix.RENAME_NOREPLACE)
	switch {
	case err == nil:
		return nil
	case errors.Is(err, syscall.EEXIST):
		return ErrDestinationExists
	case errors.Is(err, syscall.ENOSYS), errors.Is(err, syscall.EINVAL), errors.Is(err, syscall.ENOTSUP):
		if _, statErr := os.Lstat(newpath); statErr == nil {
			return ErrDestinationExists
		}
		return os.Rename(oldpath, newpath)
	}
	return &os.LinkError{Op: "rename", Old: oldpath, New: newpath, Err: err}
}

// moveNew moves src to dest, where nothing exists at dest. A move between file
// systems (EXDEV) copies and then removes the source; a copy that did not
// finish is removed again, so nothing half-made is left at dest. Any other
// failure of the rename is the answer.
func (s *Storage) moveNew(srcPath, destPath string) error {
	err := s.renameNoReplace(srcPath, destPath)
	if err == nil || !errors.Is(err, syscall.EXDEV) {
		return err
	}
	if copyErr := s.copyThenRemove(srcPath, destPath); copyErr != nil {
		s.noteChurn(destPath)
		return copyErr
	}
	return nil
}

// moveReplacing moves srcPath to finalDest, which may already hold an item.
//
// Without overwrite, an existing destination is ErrDestinationExists and
// nothing changes. With overwrite the old destination is never deleted: it goes
// to the trash (with a manifest, so it can be restored for the usual retention),
// and replaced says which trash item it is. The sequence is the safest one the
// two items allow:
//
//   - file over file: the old file is hard-linked into the trash first, then
//     the source is renamed over the destination. rename(2) replaces
//     atomically, so the destination always exists, as the old file or as the
//     new one. If the rename fails the link is removed again.
//   - anything else (a folder, a different kind, or a trash on another file
//     system where no link can be made): the old destination is moved into the
//     trash, then the source is moved to the destination. If that second step
//     fails the old destination is moved back from the trash and the error is
//     returned.
//
// srcID is the ID of the item being moved (it keeps it; a published copy has a
// new one). The replaced item goes to the trash with its own ID, and the item
// that is now at the name has srcID.
//
// moveReplacing records no journal events; the caller records the removal of
// the replaced item (old is what it looked like) and the move.
func (s *Storage) moveReplacing(srcPath, finalDest string, overwrite bool, srcID string) (replaced *TrashItem, old os.FileInfo, err error) {
	cleanSrc, cleanDest := filepath.Clean(srcPath), filepath.Clean(finalDest)
	if cleanSrc == cleanDest {
		return nil, nil, nil // already there
	}
	if IsWithin(cleanDest, cleanSrc) {
		return nil, nil, ErrCopyIntoSelf
	}
	srcInfo, err := os.Lstat(cleanSrc)
	if err != nil {
		return nil, nil, err
	}
	old, err = os.Lstat(cleanDest)
	switch {
	case err == nil:
		if !overwrite || os.SameFile(srcInfo, old) {
			return nil, nil, ErrDestinationExists
		}
	case errors.Is(err, fs.ErrNotExist):
		if err := s.moveNew(cleanSrc, cleanDest); err != nil {
			return nil, nil, err
		}
		s.idxPlaceAs(cleanDest, srcID)
		return nil, nil, nil
	default:
		return nil, nil, err
	}

	rel := s.ToRelPath(cleanDest)
	oldID := s.idBefore(cleanDest)
	if old.Mode().IsRegular() && srcInfo.Mode().IsRegular() {
		if item, done, err := s.tryAtomicReplaceRegular(cleanSrc, cleanDest, rel, old, oldID, srcID); done {
			return item, old, err
		}
	}

	item, err := s.putInTrash(cleanDest, rel, old, treeBytes(cleanDest, old), false, oldID)
	if err != nil {
		return nil, nil, err
	}
	if err := s.moveNew(cleanSrc, cleanDest); err != nil {
		if backErr := s.restoreReplaced(item, cleanDest); backErr != nil {
			return nil, nil, fmt.Errorf("%w (the previous item could not be put back and is in the trash as %s: %v)", err, item.ID, backErr)
		}
		return nil, nil, err
	}
	s.idxTrashed(oldID, item.ID, old.Name(), old.IsDir())
	s.idxPlaceAs(cleanDest, srcID)
	return item, old, nil
}

func (s *Storage) tryAtomicReplaceRegular(cleanSrc, cleanDest, rel string, old os.FileInfo, oldID, srcID string) (*TrashItem, bool, error) {
	item, linkErr := s.putInTrash(cleanDest, rel, old, treeBytes(cleanDest, old), true, oldID)
	if linkErr != nil {
		return nil, false, nil
	}
	if err := s.syncDir(s.trashDir); err != nil {
		s.discardTrashItem(item)
		return nil, true, err
	}
	if renameErr := s.rename(cleanSrc, cleanDest); renameErr == nil {
		s.idxTrashed(oldID, item.ID, old.Name(), false)
		s.idxPlaceAs(cleanDest, srcID)
		return item, true, nil
	}
	s.discardTrashItem(item) // the destination was never touched
	return nil, false, nil
}

// restoreReplaced puts an item that putInTrash moved away back at dest.
func (s *Storage) restoreReplaced(item *TrashItem, dest string) error {
	s.trashMu.Lock()
	defer s.trashMu.Unlock()
	trashPath := filepath.Join(s.trashDir, item.ID)
	if err := s.rename(trashPath, dest); err != nil {
		if copyErr := s.copyThenRemove(trashPath, dest); copyErr != nil {
			s.emitWarn("could not put %s back from the trash: %v", item.ID, copyErr)
			return copyErr
		}
	}
	_ = os.Remove(s.getTrashManifestPath(item.ID))
	s.noteChurn(dest)
	return nil
}

// randomHex returns 2n random hex characters, for temp names.
func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
