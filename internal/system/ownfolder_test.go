package system

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cloudvault/internal/config"
)

// The files are not kept where CloudVault has its own settings and data: who logs in could read
// them, and an update or an uninstall works there.
func TestTheFilesAreNotKeptAmongCloudVaultsOwn(t *testing.T) {
	savedConfig(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	for name, dir := range map[string]string{"XDG_CONFIG_HOME": ".config", "XDG_DATA_HOME": ".local/share", "XDG_STATE_HOME": ".local/state"} {
		t.Setenv(name, filepath.Join(home, dir))
	}
	if err := os.MkdirAll(config.DataDir(), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(config.DataDir(), filepath.Join(home, "link")); err != nil {
		t.Fatal(err)
	}
	for dir, refused := range map[string]bool{
		"~": true, "/": true, "~/.config": true, "~/.config/cloud": true, "~/.local": true, "~/.local/share": true, "~/.local/share/cloudvault": true,
		"~/.local/share/cloudvault/web": true, "~/.local/state/cloudvault/files": true, "~/.local/lib/cloudvault": true, "~/link": true, "~/link/new/one": true,
		"~/Cloud": false, "~/.local/share/cloudvault-files": false, "~/.local/share/photos": false, "~/.configs": false,
	} {
		err := CheckFolder(dir)
		if refused != (err != nil) || err != nil && !strings.Contains(err.Error(), " is reserved for the configuration and data of CloudVault") {
			t.Errorf("%s: %v", dir, err)
		}
		before := config.LoadConfig().StorageDir
		if _, err := (Settings{}).SetStorageFolder(t.Context(), dir); refused != (err != nil) || refused != (config.LoadConfig().StorageDir == before) {
			t.Errorf("%s: saved is %s, and it says %v", dir, config.LoadConfig().StorageDir, err)
		}
	}
	if fileExists(filepath.Join(home, ".trash")) || fileExists(filepath.Join(config.DataDir(), "web")) {
		t.Error("a folder that is refused was made or changed")
	}
	if err := CheckFolder(""); err != nil {
		t.Errorf("no folder is none that could be wrong: %v", err)
	}
}
