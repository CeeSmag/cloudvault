package main

import (
	"bytes"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"cloudvault/internal/cli"
	"cloudvault/internal/config"
	"cloudvault/internal/storage/itemindex"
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

// serveAndStore is a server that gets a file while it runs.
func serveAndStore(t *testing.T, cfg *config.Config, name string) {
	t.Helper()
	store, _, err := initServerStorage(cfg)
	if err != nil {
		t.Fatal(err)
	}
	addFile(t, filepath.Join(cfg.StorageDir, name))
	teardownServerResources(store, nil, nil, make(chan struct{}), &sync.WaitGroup{})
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
			for _, want := range []string{"storage directory not found", "Mount its disk", "select a directory (Storage Path in the dashboard)", "not lost", cfg.StorageDir} {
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
	t.Run("after Reset Configuration", func(t *testing.T) {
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
	if err := serveOnce(t, cfg); err == nil || !strings.Contains(err.Error(), "If it is on another disk, mount that disk") {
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

// A version before this one, started without the disk, made a cloud of its own in
// the empty mount point, and a phone put a photo into it. The note knows the vault
// ID of the real cloud, and the folder in its place has another one.
func TestMissingDisk_AnotherCloudInItsPlaceIsRefused(t *testing.T) {
	cfg, disk := diskCloud(t)
	// The start without the disk, by a version that noted nothing.
	mustServe(t, cfg)
	addFile(t, filepath.Join(cfg.StorageDir, "one-photo.jpg"))
	other := itemindex.VaultOf(cfg.StorageDir)
	rename(t, disk, disk+".under")
	if err := os.RemoveAll(config.StateDir()); err != nil {
		t.Fatal(err)
	}

	// The disk is mounted over it, and this version serves it.
	if err := os.MkdirAll(cfg.StorageDir, 0o755); err != nil {
		t.Fatal(err)
	}
	mustServe(t, cfg)
	addFile(t, filepath.Join(cfg.StorageDir, "all-my-photos.jpg"))
	mustServe(t, cfg)
	if real := itemindex.VaultOf(cfg.StorageDir); real == "" || other == "" || real == other {
		t.Skipf("vault IDs %q %q: this file system cannot show it", real, other)
	}

	// The disk is not connected: what is under the mount point shows again.
	rename(t, disk, disk+".unplugged")
	rename(t, disk+".under", disk)
	if err := serveOnce(t, cfg); err == nil {
		t.Errorf("the server started on another cloud in the place of the missing disk")
	}
	if err := system.CheckStorageFolder(*cfg); err == nil {
		t.Errorf("status, doctor and Start CloudVault say that nothing is wrong")
	}
}

// The same with a disk that cannot hold a vault ID (exFAT, NTFS, a network share):
// the note says "" for it, and then every empty cloud passes for it.
func TestMissingDisk_EmptyCloudIsNoFolderWithoutVaultID(t *testing.T) {
	cfg, disk := diskCloud(t)
	mustServe(t, cfg) // an earlier start without the disk; it leaves an empty cloud
	if itemindex.VaultOf(cfg.StorageDir) == "" {
		t.Skip("no vault IDs on this file system")
	}
	rename(t, disk, disk+".under")

	addFile(t, filepath.Join(cfg.StorageDir, "all-my-photos.jpg"))
	served := system.ServedFolders(*cfg)
	if err := errors.Join(os.RemoveAll(config.StateDir()), served.Remember(cfg.StorageDir)); err != nil {
		t.Fatal(err) // as the server notes it: a folder without a vault ID
	}

	rename(t, disk, disk+".unplugged")
	rename(t, disk+".under", disk)
	if err := system.CheckStorageFolder(*cfg); err == nil {
		t.Errorf("an empty cloud with a vault ID passes for a folder that has none")
	}
}

// The storage folder is a symbolic link to the disk. A link holds no vault ID, so
// the note has none, and the empty cloud that an earlier version left in the mount
// point passes for the real one.
func TestMissingDisk_BehindASymbolicLink(t *testing.T) {
	cfg, disk := diskCloud(t)
	link := filepath.Join(filepath.Dir(disk), "link")
	if err := os.Symlink(cfg.StorageDir, link); err != nil {
		t.Fatal(err)
	}
	useFolder(cfg, link)
	if err := config.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	mustServe(t, cfg) // an earlier version, without the disk
	rename(t, disk, disk+".under")
	if err := errors.Join(os.RemoveAll(config.StateDir()), os.MkdirAll(filepath.Join(disk, "vault"), 0o755)); err != nil {
		t.Fatal(err)
	}
	mustServe(t, cfg) // this version, with the disk
	addFile(t, filepath.Join(link, "all-my-photos.jpg"))
	mustServe(t, cfg)

	rename(t, disk, disk+".unplugged")
	rename(t, disk+".under", disk)
	if err := serveOnce(t, cfg); err == nil {
		t.Errorf("the disk is not connected, and the server serves an empty cloud: %v", names(t, link))
	}
}

// Somebody moves to a new disk with the command line, as a server without a
// screen has no other way, and takes the old one away.
func TestNewFolder_FromTheCommandLineTakesItsTrashAlong(t *testing.T) {
	cfg, disk := diskCloud(t)
	mustServe(t, cfg)
	next := filepath.Join(filepath.Dir(disk), "new-disk", "vault")
	addFile(t, filepath.Join(next, "photo.jpg"))
	if code := cli.Run(t.Context(), []string{"config", "set", "storage_dir", next}, cli.DefaultDeps()); code != 0 {
		t.Fatalf("config set = %d", code)
	}
	// The old disk is gone, and its place belongs to the system (/run/media/...).
	saved := config.LoadConfig()
	if saved.StorageDir != next {
		t.Fatalf("saved %q", saved.StorageDir)
	}
	if err := errors.Join(os.RemoveAll(disk), os.Mkdir(disk, 0o555)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(disk, 0o755) })
	if err := serveOnce(t, saved); err != nil {
		t.Errorf("the files are there, and the server does not start: %v\n(status and doctor say of the storage folder: %v)", err, system.CheckStorageFolder(*saved))
	}
}

// README: storage_dir can be set in the file. The folder never was there, and nobody
// knows whether it is on a disk: the server asks, and says nothing of files.
func TestNewFolder_InTheConfigFileIsNotSaidToHoldFiles(t *testing.T) {
	cfg, disk := diskCloud(t)
	if err := os.RemoveAll(disk); err != nil {
		t.Fatal(err)
	}
	err := serveOnce(t, cfg)
	if err == nil || strings.Contains(err.Error(), "not lost") || !strings.Contains(err.Error(), "If it is new, create it") {
		t.Errorf("a new machine, no file was ever stored, and it says: %v", err)
	}
	if err := os.MkdirAll(cfg.StorageDir, 0o755); err != nil { // as it says
		t.Fatal(err)
	}
	mustServe(t, cfg)
}

// Whoever wants the other folder gets it by choosing it, also under the same path, and
// it is the right one from then on.
func TestMissingDisk_ChoosingTheFolderInItsPlace(t *testing.T) {
	choose := map[string]func(t *testing.T, dir string) error{
		"in the dashboard": func(t *testing.T, dir string) error {
			_, err := (system.Settings{}).SetStorageFolder(t.Context(), dir)
			return err
		},
		"with the command line": func(t *testing.T, dir string) error {
			if code := cli.Run(t.Context(), []string{"config", "set", "storage_dir", dir}, cli.DefaultDeps()); code != 0 {
				return fmt.Errorf("config set = %d", code)
			}
			return nil
		},
	}
	for name, choose := range choose {
		t.Run(name, func(t *testing.T) {
			cfg, disk := diskCloud(t)
			serveAndStore(t, cfg, "photo.jpg")
			rename(t, disk, disk+".first")
			if err := errors.Join(os.RemoveAll(config.StateDir()), os.MkdirAll(cfg.StorageDir, 0o755)); err != nil {
				t.Fatal(err)
			}
			serveAndStore(t, cfg, "photo.jpg")
			rename(t, disk, disk+".second")
			rename(t, disk+".first", disk)
			err := serveOnce(t, cfg)
			if err == nil {
				t.Fatal("another cloud is in the place of the one that was served")
			}
			if !strings.Contains(err.Error(), "the storage directory belongs to another CloudVault") || !strings.Contains(err.Error(), "select its directory ({row:folder})") {
				t.Errorf("both hold files, and it says: %v", err)
			}
			if err := choose(t, cfg.StorageDir); err != nil {
				t.Fatal(err)
			}
			mustServe(t, cfg)
			mustServe(t, cfg)
			rename(t, disk, disk+".first")
			rename(t, disk+".second", disk)
			if err := serveOnce(t, cfg); err == nil {
				t.Fatal("now the other one is the wrong one")
			}
		})
	}
}

// The disk was away at the first start, and the server began an empty cloud in its mount
// point: without a note, or because the same folder was chosen. A cloud that never held a
// file shuts out none that does.
func TestMissingDisk_AnUnusedCloudInItsPlaceGivesWay(t *testing.T) {
	for name, begin := range map[string]func(t *testing.T, cfg *config.Config){
		"the first start after the update was without it": func(t *testing.T, _ *config.Config) {
			if err := os.RemoveAll(config.StateDir()); err != nil { // the version before noted nothing
				t.Fatal(err)
			}
		},
		"the same folder was chosen while it was away": func(t *testing.T, cfg *config.Config) {
			if code := cli.Run(t.Context(), []string{"config", "set", "storage_dir", cfg.StorageDir}, cli.DefaultDeps()); code != 0 {
				t.Fatalf("config set = %d", code)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			cfg, disk := diskCloud(t)
			serveAndStore(t, cfg, "all-my-photos.jpg")
			rename(t, disk, disk+".unplugged")
			if err := os.MkdirAll(cfg.StorageDir, 0o755); err != nil { // the mount point
				t.Fatal(err)
			}
			begin(t, cfg)
			mustServe(t, cfg) // an empty cloud, nothing is put into it

			rename(t, disk, disk+".under")
			rename(t, disk+".unplugged", disk)
			if err := serveOnce(t, cfg); err != nil {
				t.Errorf("the disk is connected and holds %v, and the server says: %v", names(t, cfg.StorageDir), err)
			}
		})
	}
}

// The trash is on a disk of its own (trash_dir, --trash-dir).
func TestMissingDisk_OfTheTrash(t *testing.T) {
	cfg, disk := diskCloud(t)
	cfg.TrashDir = filepath.Join(disk+"-trash", "trash")
	if err := config.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	mustServe(t, cfg) // the first time it is made
	addFile(t, filepath.Join(cfg.TrashDir, "1"))
	addFile(t, filepath.Join(cfg.TrashDir, "1.meta.json"))
	rename(t, disk+"-trash", disk+"-trash.unplugged")
	if err := serveOnce(t, cfg); err == nil || !strings.Contains(err.Error(), "trash directory not found. If it is on another disk, mount that disk") || !strings.Contains(err.Error(), cfg.TrashDir) {
		t.Errorf("the deleted files are on a disk that is away: %v, served %v", err, names(t, cfg.TrashDir))
	}
	rename(t, disk+"-trash.unplugged", disk+"-trash")
	mustServe(t, cfg)
}

// --dir without --trash-dir: the trash is in the folder, as the manual says, and what
// is in the saved one is not forgotten without a word.
func TestNewFolder_WithDirTakesItsTrashAlong(t *testing.T) {
	cfg, disk := diskCloud(t)
	mustServe(t, cfg)
	addFile(t, filepath.Join(cfg.TrashDir, "1"))
	addFile(t, filepath.Join(cfg.TrashDir, "1.meta.json"))
	flags := func(opts cliOptions) (*config.Config, string) {
		var out bytes.Buffer
		log.SetOutput(&out)
		defer log.SetOutput(os.Stderr)
		given := *cfg
		if _, err := applyFlagOverrides(&given, opts); err != nil {
			t.Fatal(err)
		}
		return &given, out.String()
	}
	other := filepath.Join(disk+"2", "vault")
	given, said := flags(cliOptions{rootDir: other})
	if given.TrashDir != filepath.Join(other, ".trash") || !strings.Contains(said, "1 deleted file(s) remain") || !strings.Contains(said, cfg.TrashDir) || !strings.Contains(said, "--trash-dir") {
		t.Fatalf("trash %q, said %q", given.TrashDir, said)
	}
	// A trash folder of the user's own choice stays with the saved folder.
	cfg.TrashDir = filepath.Join(disk+"2", "trash")
	addFile(t, filepath.Join(cfg.TrashDir, "1.meta.json"))
	for name, opts := range map[string]cliOptions{
		"no flag": {}, "the saved folder": {rootDir: cfg.StorageDir + "/"}, "the trash is given": {rootDir: other, trashDirPath: cfg.TrashDir},
	} {
		if given, said := flags(opts); given.TrashDir != cfg.TrashDir || said != "" {
			t.Errorf("%s: trash %q, said %q", name, given.TrashDir, said)
		}
	}
}
