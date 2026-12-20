package storage

import (
	"os"
	"strings"

	"cloudvault/internal/fsatomic"
)

// writeTempPrefix names the temporary files WriteFileAtomic leaves next to its
// target while it works. Listings hide them like upload temp files.
const writeTempPrefix = fsatomic.TempPrefix

func isTempName(name string) bool {
	return strings.HasPrefix(name, writeTempPrefix) || strings.HasPrefix(name, UploadTempPrefix)
}

// SyncDir flushes a directory so that a rename or create inside it survives a
// crash. Filesystems that cannot sync a directory are not an error.
func SyncDir(dir string) error {
	return fsatomic.SyncDir(dir)
}

// SyncFile flushes the file at path to stable storage.
func SyncFile(path string) error {
	return fsatomic.SyncFile(path)
}

// WriteFileAtomic replaces path with data so that a crash leaves either the
// old content or the new content, never a mix or an empty file.
func WriteFileAtomic(path string, data []byte, perm os.FileMode) error {
	return fsatomic.WriteFileAtomic(path, data, perm)
}

// writeTemp writes data to a new hidden temp file in dir, flushes it and sets
// its mode, and returns its path.
func writeTemp(dir string, data []byte, perm os.FileMode, tag func(path string)) (string, error) {
	return fsatomic.WriteTemp(dir, data, perm, tag)
}
