// Package fsatomic provides crash-safe atomic file replacement and directory
// synchronization primitives shared across CloudVault's inner and outer packages.
package fsatomic

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// TempPrefix is the filename prefix used for hidden temporary files created
// alongside targets during atomic writes. Storage directory listings hide files
// carrying this prefix.
const TempPrefix = ".cv-write-"

// SyncDir flushes a directory so that a rename, create, or unlink inside it
// survives a crash. Filesystems that do not support directory fsync (EINVAL /
// ENOTSUP) are treated as a no-op.
func SyncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return fmt.Errorf("failed to open directory for sync: %w", err)
	}
	syncErr := d.Sync()
	closeErr := d.Close()
	if syncErr != nil && !errors.Is(syncErr, syscall.EINVAL) && !errors.Is(syncErr, syscall.ENOTSUP) {
		return fmt.Errorf("failed to sync directory: %w", syncErr)
	}
	return closeErr
}

// SyncFile flushes the file at path to stable storage.
func SyncFile(path string) error {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return fmt.Errorf("failed to open file for sync: %w", err)
	}
	syncErr := f.Sync()
	closeErr := f.Close()
	if syncErr != nil {
		return fmt.Errorf("failed to sync file: %w", syncErr)
	}
	return closeErr
}

// WriteTemp writes data to a uniquely named hidden temporary file inside dir,
// invokes beforeSync (if non-nil) before fsyncing, sets perm, and returns the
// temp file path. On error the temp file is removed.
func WriteTemp(dir string, data []byte, perm os.FileMode, beforeSync func(tmpPath string)) (string, error) {
	tmp, err := os.CreateTemp(dir, TempPrefix+"*")
	if err != nil {
		return "", fmt.Errorf("failed to create temp file: %w", err)
	}
	tmpName := tmp.Name()
	fail := func(err error) (string, error) {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return "", err
	}
	if err := tmp.Chmod(perm); err != nil {
		return fail(fmt.Errorf("failed to set file mode: %w", err))
	}
	if _, err := tmp.Write(data); err != nil {
		return fail(fmt.Errorf("failed to write temp file: %w", err))
	}
	if beforeSync != nil {
		beforeSync(tmpName)
	}
	if err := tmp.Sync(); err != nil {
		return fail(fmt.Errorf("failed to sync temp file: %w", err))
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return "", fmt.Errorf("failed to close temp file: %w", err)
	}
	return tmpName, nil
}

// WriteFileAtomic replaces path with data via WriteTemp + os.Rename + SyncDir.
// The parent directory must already exist.
func WriteFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	tmpName, err := WriteTemp(dir, data, perm, nil)
	if err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("failed to move file into place: %w", err)
	}
	return SyncDir(dir)
}

// WriteFileAtomicMkdir ensures path's parent directory exists (created with
// dirPerm) and then atomically writes data to path with perm.
func WriteFileAtomicMkdir(path string, data []byte, perm, dirPerm os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), dirPerm); err != nil {
		return err
	}
	return WriteFileAtomic(path, data, perm)
}
