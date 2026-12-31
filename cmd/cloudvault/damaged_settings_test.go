package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cloudvault/internal/api"
	"cloudvault/internal/auth"
	"cloudvault/internal/cli"
	"cloudvault/internal/config"
	"cloudvault/internal/storage"
	"cloudvault/internal/system"
)

// damageSettings puts a slip into the settings file and returns its text.
func damageSettings(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(config.ConfigFilePath())
	if err != nil {
		t.Fatal(err)
	}
	slip := strings.Replace(string(data), "{", "{,", 1)
	if err := os.WriteFile(config.ConfigFilePath(), []byte(slip), 0o600); err != nil {
		t.Fatal(err)
	}
	return slip
}

// Whatever the program is to do, it does not begin with a damaged settings file.
func TestDamagedSettings_TheProgramDoesNotBegin(t *testing.T) {
	diskCloud(t)
	damageSettings(t)
	var said strings.Builder
	if code := run(cliOptions{forceServer: true}, &said); code != 1 || !strings.Contains(said.String(), "the settings file "+config.ConfigFilePath()+" cannot be used") {
		t.Errorf("run = %d, %q", code, said.String())
	}
}

// The dashboard and the command line are told of it, each by what it reads with.
func TestDamagedSettings_AreSaidEverywhere(t *testing.T) {
	diskCloud(t)
	damageSettings(t)
	if _, err := newDashboardDeps().Read(t.Context()); err == nil || !strings.Contains(err.Error(), "cannot be used") {
		t.Errorf("the dashboard reads: %v", err)
	}
	if err := cli.DefaultDeps().CheckConfig(); err == nil || !strings.Contains(err.Error(), "cannot be used") {
		t.Errorf("the command line checks: %v", err)
	}
}

// A settings file with a slip is no new machine: even a first setup would not
// write over it.
func TestDamagedSettings_AreNoNewMachine(t *testing.T) {
	cfg, _ := diskCloud(t)
	mustServe(t, cfg)
	addFile(t, filepath.Join(cfg.StorageDir, "photo.jpg"))
	slip := damageSettings(t)

	if err := ensureMasterPassword(config.DefaultConfig(), bufio.NewReader(strings.NewReader("test-password\ntest-password\n")), io.Discard); err == nil {
		t.Error("the first setup saved its password")
	}
	if left, err := os.ReadFile(config.ConfigFilePath()); err != nil || string(left) != slip {
		t.Errorf("the settings were overwritten: %s", left)
	}
}

// Where a server has run, a missing settings file is no new machine either. It
// is one after Reset All Settings and after an uninstall, which delete the note.
func TestMissingSettings_AreANewMachineOnlyAfterAReset(t *testing.T) {
	cfg, _ := diskCloud(t)
	mustServe(t, cfg)
	if err := os.Remove(config.ConfigFilePath()); err != nil {
		t.Fatal(err)
	}
	var said strings.Builder
	if code := run(cliOptions{forceServer: true}, &said); code != 1 || !strings.Contains(said.String(), config.ConfigFilePath()+" has gone") {
		t.Errorf("run = %d, %q", code, said.String())
	}

	if err := system.RemoveSettingsFiles(); err != nil {
		t.Fatal(err)
	}
	fresh, err := config.Load()
	if err != nil {
		t.Fatalf("nobody can begin anew: %v", err)
	}
	if err := ensureMasterPassword(fresh, bufio.NewReader(strings.NewReader("test-password\ntest-password\n")), io.Discard); err != nil {
		t.Errorf("the first setup: %v", err)
	}
}

// A reload with a damaged settings file changes nothing in the running server:
// with the default days the cleaner would delete what was to stay for a year.
func TestDamagedSettings_ReloadKeepsThoseOfTheServer(t *testing.T) {
	for name, file := range map[string]string{
		"a comma too many":         `{"trash_ttl_days": 7, "webapp_enabled": false,}`,
		"a number in quotes":       `{"trash_ttl_days": "365", "webapp_enabled": false}`,
		"the file is empty (nano)": ``,
	} {
		t.Run(name, func(t *testing.T) {
			cfg, _ := diskCloud(t)
			cfg.TrashTTLDays = 365
			st, err := storage.New(storage.Options{RootDir: cfg.StorageDir, TrashDir: cfg.TrashDir, TrashTTLDays: cfg.TrashTTLDays})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = st.Close() })
			srv, err := api.NewServer(api.ServerOptions{Storage: st, AuthManager: auth.NewManager(), Config: cfg})
			if err != nil {
				t.Fatal(err)
			}
			// Deleted 60 days ago, when 30 days were set; since then it was made 365.
			deleted := time.Now().Add(-60 * 24 * time.Hour).Unix()
			item := storage.TrashItem{ID: "1700000000_525761f3_old.txt", Name: "old.txt", OriginalPath: "/old.txt", DeletedAt: deleted, ExpiresAt: deleted + 30*24*3600}
			meta, err := json.Marshal(item)
			if err := errors.Join(err, os.WriteFile(filepath.Join(cfg.TrashDir, item.ID), []byte("data"), 0o600),
				os.WriteFile(filepath.Join(cfg.TrashDir, item.ID+".meta.json"), meta, 0o600), os.WriteFile(config.ConfigFilePath(), []byte(file), 0o600)); err != nil {
				t.Fatal(err)
			}

			reloadSettings(srv)
			if n := st.PurgeExpiredTrash(); n != 0 || st.TrashDays() != 365 {
				t.Errorf("%d file deleted for good after 60 of 365 days, and %d days are set", n, st.TrashDays())
			}

			if err := os.Remove(config.ConfigFilePath()); err != nil {
				t.Fatal(err)
			}
			reloadSettings(srv)
			if _, err := os.Stat(config.ConfigFilePath()); err == nil || st.TrashDays() != 365 {
				t.Errorf("without a settings file: %d days, and a new file: %v", st.TrashDays(), err == nil)
			}

			if err := os.WriteFile(config.ConfigFilePath(), []byte(`{"trash_ttl_days": 400}`), 0o600); err != nil {
				t.Fatal(err)
			}
			if reloadSettings(srv); st.TrashDays() != 400 {
				t.Errorf("the corrected file is not taken: %d days", st.TrashDays())
			}
		})
	}
}
