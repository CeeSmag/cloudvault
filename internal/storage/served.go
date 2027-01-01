package storage

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"cloudvault/internal/fsatomic"
	"cloudvault/internal/rows"
	"cloudvault/internal/storage/itemindex"
)

// unused follows the vault ID of a cloud that held no file when it was noted.
const unused = " unused"

// Served is the note of the folders a server has served, each with its vault ID.
// It is a file outside of them, so that it is there when their disk is not. The
// zero value knows no folder. The note holds no secret.
type Served struct {
	Path   string
	Chosen string // a folder that was made when it was chosen, also when the note does not know it
}

// Check says what is wrong and what to do when dir, which was served or chosen before, is
// missing, or another cloud or an empty folder is in its place, and when the trash is on a
// disk of its own that is missing. It speaks to the user, with the rows of the dashboard.
func (s Served) Check(dir, trash string) error {
	dir = filepath.Clean(dir)
	noted, known := s.read()[dir]
	vault, neverUsed := strings.CutSuffix(noted, unused)
	files, marked, missing := lookInto(dir)
	present := itemindex.VaultOf(dir)
	switch {
	case missing && !known && dir == s.Chosen:
		return fmt.Errorf("storage directory not found. If it is on another disk, mount that disk and start again, or reboot the host if the disk is connected. "+
			"If it is new, create it, or select a directory (%s): %s", rows.Folder, dir)
	case known && files && !neverUsed && vault != "" && present != "" && present != vault:
		return fmt.Errorf("the storage directory belongs to another CloudVault (different vault ID). If yours is on another disk, mount that disk and start again, or reboot the host if the disk is connected. "+
			"To use the one that is there, select its directory (%s): %s", rows.Folder, dir)
	case known && !files && (!marked || present != vault):
		return fmt.Errorf("storage directory not found. Mount its disk and start again, or reboot the host if the disk is connected, or select a directory (%s). "+
			"The files are not lost, they are on that disk: %s", rows.Folder, dir)
	}
	return s.checkTrash(dir, filepath.Clean(trash))
}

func (s Served) checkTrash(dir, trash string) error {
	_, known := s.read()[trash]
	if _, err := os.Stat(trash); known && errors.Is(err, os.ErrNotExist) && !strings.HasPrefix(trash, dir+"/") {
		return fmt.Errorf("trash directory not found. If it is on another disk, mount that disk and start again, or reboot the host if the disk is connected: the deleted files are still on it. "+
			"If it was removed, create it again, or select another one with cloudvault config set trash_dir: %s", trash)
	}
	return nil // what else is wrong shows when it is opened
}

// lookInto reports whether a folder holds files, also deleted ones or some that were
// copied there by hand, and whether a server has been there.
func lookInto(dir string) (files, marked, missing bool) {
	entries, err := os.ReadDir(dir)
	missing = errors.Is(err, os.ErrNotExist)
	files = err != nil && !missing // one that cannot be read is not known to be empty
	for _, e := range entries {
		switch e.Name() {
		case "lost+found": // every new ext4 disk has one
		case ".cache", ".trash":
			marked = true
		default:
			files = true
		}
	}
	deleted, _ := os.ReadDir(filepath.Join(dir, ".trash")) // none, or none that can be read
	return files || len(deleted) > 0, marked, missing
}

// Remember notes dir, as it is now, as a folder that is served.
func (s Served) Remember(dir string) error {
	folders, now := s.read(), itemindex.VaultOf(dir)
	if files, _, _ := lookInto(dir); !files {
		now += unused
	}
	dir = filepath.Clean(dir)
	if noted, known := folders[dir]; known && noted == now {
		return nil
	}
	if folders == nil {
		folders = map[string]string{}
	}
	folders[dir] = now
	data, err := json.MarshalIndent(folders, "", "  ")
	if err == nil {
		err = fsatomic.WriteFileAtomicMkdir(s.Path, data, 0o600, 0o700)
	}
	if err != nil {
		return fmt.Errorf("saving the record of the storage directory: %w", err)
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
