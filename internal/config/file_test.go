package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// settingsFile is the settings file of a home of its own, with this text in it.
func settingsFile(t *testing.T, text string) (path string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	path = ConfigFilePath()
	if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o700), os.WriteFile(path, []byte(text), 0o600)); err != nil {
		t.Fatal(err)
	}
	return path
}

// A settings file that is there and cannot be understood never means the default
// settings: it is an error that says where, and nobody writes over the file.
func TestADamagedSettingsFileIsAnErrorAndStaysAsItIs(t *testing.T) {
	const good = "{\n  \"listen_addr\": \"127.0.0.1:1\",\n  \"trash_ttl_days\": 365\n}\n"
	for name, tt := range map[string]struct{ text, says string }{
		"a comma missing":            {strings.Replace(good, ",", "", 1), "line 3, or the one before it,"},
		"a comma too many":           {strings.Replace(good, "365", "365,", 1), "line 4, or the one before it,"},
		"cut off":                    {good[:20], "line 2, or the one before it,"},
		"empty":                      {"", "it is empty"},
		"only spaces":                {" \n\n", "it is empty"},
		"a number in quotes":         {strings.Replace(good, "365", `"365"`, 1), "line 3: trash_ttl_days has a text in quotes where a whole number belongs"},
		"half a number":              {strings.Replace(good, "365", "1.5", 1), "line 3: trash_ttl_days has a number 1.5 where a whole number belongs"},
		"a switch as a text":         {`{"webapp_enabled": "no"}`, "line 1: webapp_enabled has a text in quotes where true or false belongs"},
		"a text as a number":         {`{"storage_dir": 5}`, "line 1: storage_dir has a number where a text in quotes belongs"},
		"behind a size as a text":    {"{\"storage_limit_mb\": \"20GB\",\n\"trash_ttl_days\": \"365\"}", "line 2: trash_ttl_days has a text in quotes"},
		"a size that is none":        {"{\n\"storage_limit_mb\": \"lots\"}", `line 2: storage_limit_mb has "lots", which is not a size`},
		"a size that is a switch":    {`{"disk_reserve_mb": true}`, "line 1: disk_reserve_mb has true, which is not a size"},
		"nothing that has settings":  {"null", "it does not begin with a {"},
		"a list":                     {"[]", "it does not begin with a {"},
		"something behind the end":   {good + "}", "line 5, or the one before it,"},
		"the settings of a web page": {"<html>", "line 1, or the one before it,"},
	} {
		t.Run(name, func(t *testing.T) {
			path := settingsFile(t, tt.text)
			_, loadErr := Load()
			for what, err := range map[string]error{
				"Load": loadErr, "Update": Update(func(c *Config) { c.Debug = true }), "SaveConfig": SaveConfig(DefaultConfig()),
			} {
				if err == nil || !strings.Contains(err.Error(), path) || !strings.Contains(err.Error(), tt.says) || !strings.Contains(err.Error(), "correct the file") {
					t.Errorf("%s = %v, want the file, %q and what to do", what, err, tt.says)
				}
			}
			if left, err := os.ReadFile(path); err != nil || string(left) != tt.text {
				t.Errorf("the file is now %q, %v", left, err)
			}
		})
	}
}

func TestASettingsFileThatCannotBeRead(t *testing.T) {
	path := settingsFile(t, "{}")
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := os.ReadFile(path); err == nil {
		t.Skip("this user may read every file")
	}
	if _, err := Load(); !errors.Is(err, os.ErrPermission) || !strings.Contains(err.Error(), path) {
		t.Errorf("Load of a file nobody may read = %v", err)
	}
	if err := errors.Join(os.Remove(path), os.Symlink(filepath.Join(t.TempDir(), "gone.json"), path)); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("Load of a link that leads nowhere = %v: it is no new machine", err)
	}
}

// What is understood is used, as before: few settings, a value out of its range,
// a setting of another version, a size as a text. No file at all is a new machine.
func TestASettingsFileThatIsUnderstood(t *testing.T) {
	settingsFile(t, `{"trash_ttl_days": 99999, "storage_limit_mb": "20GB", "disk_reserve_mb": 1, "rescan_minutes": null, "retired": [1]}`)
	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.TrashTTLDays != 99999 || cfg.StorageLimitMB != 20480 || cfg.DiskReserveMB != MinStorageMB || cfg.RescanMinutes != DefaultRescanMinutes || !cfg.WebappEnabled {
		t.Errorf("Load = %+v", cfg)
	}

	if err := os.Remove(settingsFile(t, "{}")); err != nil {
		t.Fatal(err)
	}
	if cfg, err := Load(); err != nil || cfg.TrashTTLDays != DefaultTrashDays {
		t.Fatalf("Load without a file = %+v, %v", cfg, err)
	}
	if _, err := os.Stat(ConfigFilePath()); err != nil {
		t.Errorf("the first start makes the file: %v", err)
	}
}

// A program that is running goes on with what it has read last, and with nothing
// of another file.
func TestARunningProgramKeepsItsSettingsWhenTheFileIsDamaged(t *testing.T) {
	path := settingsFile(t, `{"trash_ttl_days": 365, "storage_dir": "/srv/files"}`)
	if _, err := Load(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"trash_ttl_days": 365,,`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := LoadConfig()
	if cfg.TrashTTLDays != 365 || cfg.StorageDir != "/srv/files" {
		t.Errorf("it goes on with %d days and %s", cfg.TrashTTLDays, cfg.StorageDir)
	}
	cfg.TrashTTLDays = 1
	if got := LoadConfig().TrashTTLDays; got != 365 {
		t.Errorf("a caller changed what was read: %d", got)
	}
	settingsFile(t, "{,")
	if got := LoadConfig().StorageDir; got == "/srv/files" {
		t.Error("the settings of another file are used")
	}
}

// usedBefore notes, as a server does, that it has served a folder.
func usedBefore(t *testing.T) (note string) {
	t.Helper()
	note = ServedFoldersPath()
	if err := errors.Join(os.MkdirAll(filepath.Dir(note), 0o700), os.WriteFile(note, []byte(`{"/srv/files":"1"}`), 0o600)); err != nil {
		t.Fatal(err)
	}
	return note
}

// Without a settings file only a computer that never had CloudVault is a new
// one. On any other the file has gone, and a first setup would serve an empty
// folder under a new password.
func TestASettingsFileThatHasGone(t *testing.T) {
	path := settingsFile(t, `{"storage_dir": "/srv/files"}`)
	t.Setenv("XDG_STATE_HOME", filepath.Join(filepath.Dir(filepath.Dir(path)), "state"))
	note := usedBefore(t)
	if _, err := Load(); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	_, loadErr := Load()
	_, runningErr := Reload()
	for what, err := range map[string]error{"Load": loadErr, "Reload": runningErr, "Update": Update(func(*Config) {})} {
		if err == nil || !strings.Contains(err.Error(), path+" has gone") || !strings.Contains(err.Error(), note) {
			t.Errorf("%s = %v, want that the file has gone, and how to begin anew", what, err)
		}
	}
	if got := LoadConfig().StorageDir; got != "/srv/files" {
		t.Errorf("a running program goes on with %s", got)
	}
	if _, err := os.Lstat(path); err == nil {
		t.Error("a settings file was made")
	}

	// After an uninstall and a reset the note has gone as well, and so it is
	// when somebody does what the message says.
	if err := os.Remove(note); err != nil {
		t.Fatal(err)
	}
	if _, err := Reload(); err == nil {
		t.Error("a running server takes a missing file for a new computer")
	}
	if cfg, err := Load(); err != nil || cfg.StorageDir == "/srv/files" {
		t.Errorf("a new computer: %+v, %v", cfg, err)
	}
}
