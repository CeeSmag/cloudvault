package main

import (
	"bytes"
	"errors"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cloudvault/internal/config"
	"cloudvault/internal/system"
)

// diskCloud is a config whose files are on a "disk" that a test can take away.
func diskCloud(t *testing.T) (cfg *config.Config, disk string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, ".local", "state"))
	t.Setenv("XDG_RUNTIME_DIR", home)
	disk = filepath.Join(home, "disk")
	cfg = config.DefaultConfig()
	cfg.MasterPassword = "test-password"
	cfg.ListenAddr = "256.256.256.256:0" // no address: a server that does not refuse ends here, and never listens
	useFolder(cfg, filepath.Join(disk, "vault"))
	// As when it was chosen in the dashboard: the folder is there, and saved.
	if err := errors.Join(os.MkdirAll(cfg.StorageDir, 0o755), config.SaveConfig(cfg)); err != nil {
		t.Fatal(err)
	}
	return cfg, disk
}

func useFolder(cfg *config.Config, dir string) {
	cfg.StorageDir, cfg.TrashDir = dir, filepath.Join(dir, ".trash")
}

// serveOnce opens the storage folder as the server does at its start, and
// closes it again.
func serveOnce(t *testing.T, cfg *config.Config) error {
	t.Helper()
	store, _, err := initServerStorage(cfg)
	if err != nil {
		return err
	}
	return errors.Join(store.WaitIndex(), store.CloseIndex(), store.CloseJournal(), store.Close())
}

func mustServe(t *testing.T, cfg *config.Config) {
	t.Helper()
	if err := serveOnce(t, cfg); err != nil {
		t.Fatalf("the server must start on %s: %v", cfg.StorageDir, err)
	}
}

func addFile(t *testing.T, path string) {
	t.Helper()
	if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o755), os.WriteFile(path, []byte("photo"), 0o600)); err != nil {
		t.Fatal(err)
	}
}

func rename(t *testing.T, from, to string) {
	t.Helper()
	if err := os.Rename(from, to); err != nil {
		t.Fatal(err)
	}
}

func names(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	out := []string{}
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

func TestMissingDisk_ServerDoesNotStart(t *testing.T) {
	tests := map[string]func(t *testing.T, dir string){
		"the folder is missing": func(*testing.T, string) {},
		"the mount point is there and empty": func(t *testing.T, dir string) {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
		},
		"an earlier version made an empty cloud there": func(t *testing.T, dir string) {
			for _, sub := range []string{".trash", ".cache/index"} {
				if err := os.MkdirAll(filepath.Join(dir, sub), 0o755); err != nil {
					t.Fatal(err)
				}
			}
		},
	}
	for name, without := range tests {
		t.Run(name, func(t *testing.T) {
			cfg, disk := diskCloud(t)
			mustServe(t, cfg)
			addFile(t, filepath.Join(cfg.StorageDir, "photo.jpg"))

			rename(t, disk, disk+".unplugged")
			without(t, cfg.StorageDir)
			before := names(t, cfg.StorageDir)
			var out bytes.Buffer
			log.SetOutput(&out)
			t.Cleanup(func() { log.SetOutput(os.Stderr) })
			if code := runServer(cfg); code != 1 {
				t.Fatalf("exit code %d, want 1", code)
			}
			lines := strings.Split(strings.TrimSpace(out.String()), "\n")
			for _, want := range []string{"files is not there", "Connect its disk", "choose a folder", "not lost", cfg.StorageDir} {
				if !strings.Contains(lines[len(lines)-1], want) {
					t.Errorf("the last line of the log does not say %q:\n%s", want, out.String())
				}
			}
			if after := names(t, cfg.StorageDir); strings.Join(after, " ") != strings.Join(before, " ") {
				t.Fatalf("something was made in the empty place: %v, before %v", after, before)
			}

			if err := os.RemoveAll(disk); err != nil {
				t.Fatal(err)
			}
			rename(t, disk+".unplugged", disk)
			mustServe(t, cfg)
		})
	}
}

func TestMissingDisk_WhatIsNotRefused(t *testing.T) {
	t.Run("a cloud whose files were all deleted", func(t *testing.T) {
		cfg, _ := diskCloud(t)
		mustServe(t, cfg)
		mustServe(t, cfg)
	})
	t.Run("only the trash holds something", func(t *testing.T) {
		cfg, disk := diskCloud(t)
		mustServe(t, cfg)
		if err := os.RemoveAll(disk); err != nil {
			t.Fatal(err)
		}
		addFile(t, filepath.Join(cfg.StorageDir, ".trash", "1", "photo.jpg"))
		mustServe(t, cfg)
	})
	t.Run("the files were copied to a new disk by hand", func(t *testing.T) {
		cfg, disk := diskCloud(t)
		mustServe(t, cfg)
		if err := os.RemoveAll(disk); err != nil {
			t.Fatal(err)
		}
		addFile(t, filepath.Join(cfg.StorageDir, "photo.jpg"))
		mustServe(t, cfg)
	})
	t.Run("moved with everything in it", func(t *testing.T) {
		cfg, disk := diskCloud(t)
		mustServe(t, cfg)
		rename(t, disk, disk+"2")
		useFolder(cfg, filepath.Join(disk+"2", "vault"))
		mustServe(t, cfg)
	})
	t.Run("another folder with --dir", func(t *testing.T) {
		cfg, disk := diskCloud(t)
		mustServe(t, cfg)
		rename(t, disk, disk+".unplugged")
		if _, err := applyFlagOverrides(cfg, cliOptions{rootDir: filepath.Join(disk+"2", "new"), trashDirPath: filepath.Join(disk+"2", "new", ".trash")}); err != nil {
			t.Fatal(err)
		}
		mustServe(t, cfg)
	})
	t.Run("the same folder, chosen again in the dashboard", func(t *testing.T) {
		cfg, disk := diskCloud(t)
		mustServe(t, cfg)
		rename(t, disk, disk+".unplugged")
		if _, err := (system.Settings{}).SetStorageFolder(t.Context(), cfg.StorageDir); err != nil {
			t.Fatal(err)
		}
		mustServe(t, cfg)
	})
	t.Run("after Reset All Settings", func(t *testing.T) {
		cfg, disk := diskCloud(t)
		mustServe(t, cfg)
		if err := errors.Join(system.RemoveSettingsFiles(), os.RemoveAll(disk)); err != nil {
			t.Fatal(err)
		}
		mustServe(t, cfg)
	})
}

// An installation from before this check has no note of its folder: its first
// start takes the folder as it is, and from then on it is known.
func TestMissingDisk_OldInstallationLearnsItsFolder(t *testing.T) {
	cfg, disk := diskCloud(t)
	mustServe(t, cfg)
	addFile(t, filepath.Join(cfg.StorageDir, "photo.jpg"))
	if err := os.RemoveAll(config.StateDir()); err != nil {
		t.Fatal(err)
	}
	mustServe(t, cfg)
	rename(t, disk, disk+".unplugged")
	if err := serveOnce(t, cfg); err == nil {
		t.Fatal("the folder was served before: the server must not start without it")
	}
}

// The first start after the update finds the disk missing: there is no note yet,
// but a saved folder of the user's own was made when it was chosen.
func TestMissingDisk_FirstStartAfterTheUpdate(t *testing.T) {
	cfg, disk := diskCloud(t)
	rename(t, disk, disk+".unplugged")
	if err := serveOnce(t, cfg); err == nil || !strings.Contains(err.Error(), "Connect its disk") {
		t.Fatalf("the chosen folder is gone, but: %v", err)
	}
	if _, err := os.Stat(disk); !os.IsNotExist(err) {
		t.Fatalf("something was made: %v", err)
	}

	useFolder(cfg, config.DefaultStorageDir(os.Getenv("HOME")))
	if err := config.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	mustServe(t, cfg) // the standard folder is made at the first start
	useFolder(cfg, filepath.Join(disk+"2", "vault"))
	mustServe(t, cfg) // and so is one that is given with --dir
}

// A folder chosen in the dashboard is known from that moment, not only after
// the restart that uses it.
func TestMissingDisk_ChosenFolderIsKnownAtOnce(t *testing.T) {
	cfg, disk := diskCloud(t)
	if _, err := (system.Settings{}).SetStorageFolder(t.Context(), cfg.StorageDir); err != nil {
		t.Fatal(err)
	}
	rename(t, disk, disk+".unplugged")
	if err := serveOnce(t, cfg); err == nil {
		t.Fatal("the server must not start without the chosen folder")
	}
}

// Without a note that can be read there is nothing to go by: the server starts.
func TestMissingDisk_DamagedNoteStopsNobody(t *testing.T) {
	cfg, _ := diskCloud(t)
	mustServe(t, cfg)
	notes, err := filepath.Glob(filepath.Join(config.StateDir(), "*.json"))
	if err != nil || len(notes) != 1 {
		t.Fatalf("notes in the state folder: %v %v", notes, err)
	}
	data, err := os.ReadFile(notes[0])
	if err != nil || strings.Contains(string(data), "test-password") {
		t.Fatalf("the note: %s %v", data, err)
	}
	if info, err := os.Stat(notes[0]); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("the note's mode: %v %v", info, err)
	}
	if err := os.WriteFile(notes[0], []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	mustServe(t, cfg)
}
