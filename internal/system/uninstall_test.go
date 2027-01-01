package system

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"cloudvault/internal/config"
	"cloudvault/internal/tailscale"
)

func TestIsSafeToDeleteStorage(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		home = "/home/user"
	}

	// Unsafe paths
	unsafeCases := []struct {
		name string
		path string
	}{
		{"empty string", ""},
		{"whitespace only", "   "},
		{"root filesystem", "/"},
		{"current directory dot", "."},
		{"user home literal", home},
		{"tilde as user home", "~"},
	}

	for _, tc := range unsafeCases {
		t.Run(tc.name, func(t *testing.T) {
			_, safe := safeToDeleteStorage(tc.path, home)
			if safe {
				t.Errorf("path %q was marked safe to delete, expected false", tc.path)
			}
		})
	}

	// Safe paths inside temp directory
	tmp := t.TempDir()
	safeStorage := filepath.Join(tmp, "cloudvault_storage_pool")
	if err := os.MkdirAll(safeStorage, 0755); err != nil {
		t.Fatalf("failed to create safe test dir: %v", err)
	}

	resolved, safe := safeToDeleteStorage(safeStorage, home)
	if !safe {
		t.Errorf("temp path %q was marked unsafe to delete", safeStorage)
	}
	if resolved != safeStorage {
		t.Errorf("resolved path = %q, want %q", resolved, safeStorage)
	}
}

func TestUninstallRemovesEmbeddedTailscaleOnly(t *testing.T) {
	storageDir := filepath.Join(t.TempDir(), "storage")
	if err := os.MkdirAll(storageDir, 0o700); err != nil {
		t.Fatal(err)
	}
	tsDir := tailscale.DefaultStateDir()
	if err := os.MkdirAll(tsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	cfgPath := config.ConfigFilePath()
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfgPath, []byte(`{"storage_dir":"`+storageDir+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	var cmds [][]string
	prev := runPrivileged
	runPrivileged = func(args ...string) error {
		cmds = append(cmds, append([]string(nil), args...))
		return nil
	}
	t.Cleanup(func() { runPrivileged = prev })

	var out bytes.Buffer
	Uninstall(config.Config{StorageDir: storageDir}, "", []string{tsDir}, &out)

	for _, args := range cmds {
		joined := strings.Join(args, " ")
		if strings.Contains(joined, "tailscaled") || strings.Contains(joined, "tailscale") {
			t.Fatalf("uninstall must not touch system Tailscale: %v", args)
		}
	}
	if _, err := os.Stat(tsDir); !os.IsNotExist(err) {
		t.Fatal("embedded Tailscale state must be removed")
	}
	if _, err := os.Stat(storageDir); err != nil {
		t.Fatal("storage must be kept when deleteStorage is false")
	}
	if !strings.Contains(out.String(), "CloudVault was uninstalled") {
		t.Fatalf("missing success line: %s", out.String())
	}
	if !strings.Contains(out.String(), "FFmpeg") || !strings.Contains(out.String(), "not removed") {
		t.Errorf("nothing is said of the video tools: %s", out.String())
	}
}

// Without the password nothing of root's can go, so nothing goes: a service that runs on
// without its program and settings is worse than one that is still there.
func TestUninstallWithARefusedPasswordRemovesNothing(t *testing.T) {
	cfg := savedConfig(t)
	noUnit(t)
	commands(t)
	photo := filepath.Join(cfg.StorageDir, "photo.jpg")
	if err := errors.Join(os.WriteFile(photo, []byte("x"), 0o600), os.MkdirAll(filepath.Dir(serviceUnitPath), 0o755), os.WriteFile(serviceUnitPath, []byte("[Service]\n"), 0o600)); err != nil {
		t.Fatal(err)
	}
	runPrivileged = func(...string) error { return errors.New("3 incorrect password attempts") }
	var out strings.Builder
	Uninstall(cfg, cfg.StorageDir, nil, &out)
	if said := strings.TrimSpace(out.String()); said != "Nothing was removed: sudo authentication failed, or this user is not in the sudoers list" {
		t.Errorf("it says: %s", said)
	}
	for _, path := range []string{photo, serviceUnitPath, config.ConfigFilePath()} {
		if !fileExists(path) {
			t.Errorf("removed: %s", path)
		}
	}
}

// firewallInTerminal has f do what the uninstall runs for the firewall, and ran note the rest.
func firewallInTerminal(ran *recorder, f *firewalldFake) {
	firewallBlock = FirewallBlockPort
	runPrivileged = func(args ...string) error {
		if args[0] != "firewall-cmd" {
			return ran.note(args...)
		}
		_, err := f.run(args...)
		return err
	}
}

// What CloudVault changed on this computer is taken back: sleep, and the firewall.
func TestUninstallTakesBackWhatTheSetupChanged(t *testing.T) {
	f := withFirewalld(t)
	if _, err := (Service{}).AllowPort(t.Context()); err != nil || len(f.saved["home"]) != 1 {
		t.Fatalf("%v, rules %v", err, f.saved)
	}
	ran := commands(t)
	firewallInTerminal(ran, f)
	Uninstall(loadConfig(), "", nil, io.Discard)
	if len(f.saved["home"]) > 0 || len(f.now["home"]) > 0 || fileExists(openedPath()) {
		t.Errorf("the port stays open: %v, noted %v", f.saved, readOpened())
	}
	if got := ran.take(); !slices.Contains(got, "rm -f "+systemCommandLink+" "+awakePath) {
		t.Errorf("the computer stays awake: %q", got)
	}
}

// A port that stays open is said, and what is noted of it stays, for the next try.
func TestUninstallSaysThatThePortStaysOpen(t *testing.T) {
	f := withFirewalld(t)
	if _, err := (Service{}).AllowPort(t.Context()); err != nil {
		t.Fatal(err)
	}
	firewallInTerminal(commands(t), f)
	runPrivilegedOutput = func(...string) (string, error) { return "", errors.New("sudo: a password is required") } // it has forgotten it
	var out strings.Builder
	f.fails = "--remove-rich-rule"
	Uninstall(loadConfig(), "", nil, &out)
	if !strings.Contains(out.String(), "The firewall may still allow the port: ") || !strings.Contains(out.String(), "not running") || len(readOpened()) == 0 {
		t.Errorf("noted %v, and it says\n%s", readOpened(), out.String())
	}
	f.fails = ""
	out.Reset()
	Uninstall(loadConfig(), "", nil, &out)
	if len(f.saved["home"]) > 0 || fileExists(openedPath()) || strings.Contains(out.String(), "may still allow the port") {
		t.Errorf("rules %v, noted %v, and it says\n%s", f.saved, readOpened(), out.String())
	}
}

// On a disk of root the user's files can go, and the empty folder only with sudo.
func TestUninstallDeletesAFolderOnADiskOfRoot(t *testing.T) {
	savedConfig(t)
	commands(t)
	disk := t.TempDir()
	t.Cleanup(func() { _ = os.Chmod(disk, 0o700) })
	folder := filepath.Join(disk, "CloudVault")
	for want, refused := range map[string]error{"✓ Storage directory deleted": nil, "The stored files are deleted. The empty directory could not be removed": errors.New("exit status 1")} {
		if err := errors.Join(os.Chmod(disk, 0o700), os.MkdirAll(folder, 0o755), os.WriteFile(filepath.Join(folder, "photo.jpg"), []byte("x"), 0o600), os.Chmod(disk, 0o500)); err != nil {
			t.Fatal(err)
		}
		runPrivileged = func(args ...string) error {
			if args[0] != "rmdir" || refused != nil {
				return refused
			}
			return errors.Join(os.Chmod(disk, 0o700), os.Remove(args[1]))
		}
		var out strings.Builder
		uninstall(config.Config{StorageDir: folder}, true, nil, runPrivileged, &out)
		if !strings.Contains(out.String(), want) || strings.Contains(out.String(), "Could not delete") || fileExists(folder) != (refused != nil) {
			t.Errorf("want %q:\n%s", want, out.String())
		}
	}
}

// sudo asks each time, and then nobody types the password any more. A service without its
// program and its settings helps nobody, so all of it stays.
func TestUninstallEndsWhereTheServiceStays(t *testing.T) {
	for refused, runs := range map[string]bool{"systemctl stop": true, "rm -f": false} {
		cfg := savedConfig(t)
		noUnit(t)
		ran := commands(t)
		writeExe(t, InstalledBinaryPath(), "program", time.Now())
		if err := errors.Join(os.MkdirAll(filepath.Dir(serviceUnitPath), 0o755), os.WriteFile(serviceUnitPath, []byte("[Service]\n"), 0o600)); err != nil {
			t.Fatal(err)
		}
		prevStatus := serviceStatus
		t.Cleanup(func() { serviceStatus = prevStatus })
		serviceStatus = func() ServiceStatus { return ServiceStatus{Active: runs} }
		runPrivileged = func(args ...string) error {
			_ = ran.note(args...)
			if strings.HasPrefix(strings.Join(args, " "), refused) {
				return errors.New("exit status 1")
			}
			return nil
		}
		var out strings.Builder
		Uninstall(cfg, "", nil, &out)
		if got := ran.take(); !strings.HasPrefix(got[len(got)-1], refused) {
			t.Errorf("%s is refused, and it goes on: %q", refused, got)
		}
		if !strings.Contains(out.String(), "Nothing was removed: ") || strings.Contains(out.String(), "disabled and removed") || !fileExists(InstalledBinaryPath()) || !fileExists(config.ConfigFilePath()) {
			t.Errorf("%s is refused: program %v, settings %v, and it says\n%s", refused, fileExists(InstalledBinaryPath()), fileExists(config.ConfigFilePath()), out.String())
		}
	}
}

// Files that cannot be deleted are not called deleted.
func TestUninstallThatCannotDeleteTheFiles(t *testing.T) {
	savedConfig(t)
	ran := commands(t)
	folder := filepath.Join(t.TempDir(), "CloudVault")
	locked := filepath.Join(folder, "photos")
	t.Cleanup(func() { _ = os.Chmod(locked, 0o700) })
	if err := errors.Join(os.MkdirAll(locked, 0o755), os.WriteFile(filepath.Join(locked, "photo.jpg"), []byte("x"), 0o600), os.Chmod(locked, 0o500)); err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	uninstall(config.Config{StorageDir: folder}, true, nil, runPrivileged, &out)
	if got := ran.take(); !strings.Contains(out.String(), "Could not delete") || strings.Contains(out.String(), "The stored files are deleted") || slices.Contains(got, "rmdir "+folder) {
		t.Errorf("ran %q, and it says\n%s", got, out.String())
	}
}

// The folder that was named in the question goes, and not the one that the settings have by
// the time the dashboard has closed.
func TestUninstallDeletesTheFolderThatWasAgreedTo(t *testing.T) {
	savedConfig(t)
	prev := runPrivileged
	runPrivileged = func(...string) error { return nil }
	t.Cleanup(func() { runPrivileged = prev })
	agreed, other := filepath.Join(t.TempDir(), "agreed"), filepath.Join(t.TempDir(), "other")
	if err := errors.Join(os.Mkdir(agreed, 0o755), os.Mkdir(other, 0o755)); err != nil {
		t.Fatal(err)
	}
	Uninstall(config.Config{StorageDir: other}, agreed, nil, io.Discard)
	if _, err := os.Stat(agreed); !os.IsNotExist(err) {
		t.Errorf("the folder that was agreed to is still there: %v", err)
	}
	if _, err := os.Stat(other); err != nil {
		t.Errorf("a folder that nobody spoke of is gone: %v", err)
	}
}
