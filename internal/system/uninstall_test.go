package system

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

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
	if said := strings.TrimSpace(out.String()); said != "Nothing was removed: 3 incorrect password attempts" {
		t.Errorf("it says: %s", said)
	}
	for _, path := range []string{photo, serviceUnitPath, config.ConfigFilePath()} {
		if !fileExists(path) {
			t.Errorf("removed: %s", path)
		}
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
