package storage

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"cloudvault/internal/fsatomic"
	"cloudvault/internal/storage/itemindex"
)

// ErrFolderGone means that a folder which was served before is missing, or that
// an empty one is in its place: as a rule its disk is not connected.
var ErrFolderGone = errors.New("the folder with your files is not there")

// Served is the note of the folders a server has served, each with its vault ID.
// It is a file outside of them, so that it is there when their disk is not. The
// zero value knows no folder. The note holds no secret.
type Served struct {
	Path   string
	Chosen string // a folder that was made when it was chosen, also when the note does not know it
}

// Check returns ErrFolderGone when dir was served or chosen before and is missing
// now, or was served and is an empty one in its place. Any other folder passes.
func (s Served) Check(dir string) error {
	dir = filepath.Clean(dir)
	vault, known := s.read()[dir]
	names, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) && (known || dir == s.Chosen) {
		return ErrFolderGone
	}
	if err != nil || !known {
		return nil // what else is wrong with it shows when it is opened
	}
	marked := false
	for _, e := range names {
		switch e.Name() {
		case "lost+found": // every new ext4 disk has one
		case ".cache", ".trash":
			marked = true
		default:
			return nil // files: also those that were copied here by hand
		}
	}
	if deleted, err := os.ReadDir(filepath.Join(dir, ".trash")); err == nil && len(deleted) > 0 {
		return nil
	}
	if marked && (vault == "" || itemindex.VaultOf(dir) == vault) {
		return nil // a cloud with nothing in it
	}
	return ErrFolderGone
}

// Remember notes dir, as it is now, as a folder that is served.
func (s Served) Remember(dir string) error {
	folders, vault := s.read(), itemindex.VaultOf(dir)
	dir = filepath.Clean(dir)
	if noted, known := folders[dir]; known && noted == vault {
		return nil
	}
	if folders == nil {
		folders = map[string]string{}
	}
	folders[dir] = vault
	data, err := json.MarshalIndent(folders, "", "  ")
	if err == nil {
		err = fsatomic.WriteFileAtomicMkdir(s.Path, data, 0o600, 0o700)
	}
	if err != nil {
		return fmt.Errorf("noting the storage folder: %w", err)
	}
	return nil
}

// read returns the vault ID ("" when it had none) by folder.
func (s Served) read() map[string]string {
	var folders map[string]string
	if data, err := os.ReadFile(s.Path); err != nil || json.Unmarshal(data, &folders) != nil {
		return nil
	}
	return folders
}
