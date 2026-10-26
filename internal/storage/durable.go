package storage

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// writeTempPrefix names the temporary files WriteFileAtomic leaves next to its
// target while it works. Listings hide them like upload temp files.
const writeTempPrefix = ".cv-write-"

func isTempName(name string) bool {
	return strings.HasPrefix(name, writeTempPrefix) || strings.HasPrefix(name, UploadTempPrefix)
}

// SyncDir flushes a directory so that a rename or create inside it survives a
// crash. Filesystems that cannot sync a directory are not an error.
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

// WriteFileAtomic replaces path with data so that a crash leaves either the
// old content or the new content, never a mix or an empty file: the data goes
// to a uniquely named temp file, is flushed, renamed over the target, and the
// directory is flushed too.
func WriteFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	tmpName, err := writeTemp(dir, data, perm, nil)
	if err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("failed to move file into place: %w", err)
	}
	return SyncDir(dir)
}

// writeTemp writes data to a new hidden temp file in dir, flushes it and sets
// its mode, and returns its path. The caller renames it into place (or removes
// it); it is not visible in listings meanwhile. tag, if set, runs on the file
// before it is flushed, so that an attribute it sets is flushed with the data.
func writeTemp(dir string, data []byte, perm os.FileMode, tag func(path string)) (string, error) {
	tmp, err := os.CreateTemp(dir, writeTempPrefix+"*")
	if err != nil {
		return "", fmt.Errorf("failed to create temp file: %w", err)
	}
	tmpName := tmp.Name()
	fail := func(err error) (string, error) {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return "", err
	}
	if _, err := tmp.Write(data); err != nil {
		return fail(fmt.Errorf("failed to write temp file: %w", err))
	}
	if tag != nil {
		tag(tmpName)
	}
	if err := tmp.Sync(); err != nil {
		return fail(fmt.Errorf("failed to sync temp file: %w", err))
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return "", fmt.Errorf("failed to close temp file: %w", err)
	}
	if err := os.Chmod(tmpName, perm); err != nil {
		_ = os.Remove(tmpName)
		return "", fmt.Errorf("failed to set file mode: %w", err)
	}
	return tmpName, nil
}
