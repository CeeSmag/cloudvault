package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestXDGConfigDirAndStateDir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("XDG_STATE_HOME", "")

	if got, want := ConfigDir(), filepath.Join(home, ".config"); got != want {
		t.Fatalf("ConfigDir default = %q, want %q", got, want)
	}
	if got, want := StateDir(), filepath.Join(home, ".local", "state", "cloudvault"); got != want {
		t.Fatalf("StateDir default = %q, want %q", got, want)
	}
	if got, want := ConfigFilePath(), filepath.Join(home, ".config", "couldvault-config.json"); got != want {
		t.Fatalf("ConfigFilePath default = %q, want %q", got, want)
	}

	// Relative XDG_* values must be ignored per XDG Base Directory Specification.
	t.Setenv("XDG_CONFIG_HOME", "relative/config")
	t.Setenv("XDG_STATE_HOME", "relative/state")
	if got, want := ConfigDir(), filepath.Join(home, ".config"); got != want {
		t.Fatalf("ConfigDir relative = %q, want %q", got, want)
	}
	if got, want := StateDir(), filepath.Join(home, ".local", "state", "cloudvault"); got != want {
		t.Fatalf("StateDir relative = %q, want %q", got, want)
	}

	// Absolute XDG_* values must be honored.
	customCfg := filepath.Join(home, "custom-cfg")
	customState := filepath.Join(home, "custom-state")
	t.Setenv("XDG_CONFIG_HOME", customCfg)
	t.Setenv("XDG_STATE_HOME", customState)
	if got := ConfigDir(); got != customCfg {
		t.Fatalf("ConfigDir custom = %q, want %q", got, customCfg)
	}
	if got, want := StateDir(), filepath.Join(customState, "cloudvault"); got != want {
		t.Fatalf("StateDir custom = %q, want %q", got, want)
	}
	if got, want := ConfigFilePath(), filepath.Join(customCfg, "couldvault-config.json"); got != want {
		t.Fatalf("ConfigFilePath custom = %q, want %q", got, want)
	}
}

func TestXDGDataCacheRuntimeAndAssetPaths(t *testing.T) {
	home := t.TempDir()
	dataHome := filepath.Join(home, "data")
	cacheHome := filepath.Join(home, "cache")
	runtimeHome := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "cfg"))
	t.Setenv("XDG_DATA_HOME", dataHome)
	t.Setenv("XDG_CACHE_HOME", cacheHome)
	t.Setenv("XDG_RUNTIME_DIR", runtimeHome)

	if got, want := DataDir(), filepath.Join(dataHome, "cloudvault"); got != want {
		t.Fatalf("DataDir = %q, want %q", got, want)
	}
	if got, want := CacheDir(), filepath.Join(cacheHome, "cloudvault"); got != want {
		t.Fatalf("CacheDir = %q, want %q", got, want)
	}
	if got, want := RuntimeDir(), filepath.Join(runtimeHome, "cloudvault"); got != want {
		t.Fatalf("RuntimeDir = %q, want %q", got, want)
	}
	if got, want := ControlSocketPath(), filepath.Join(runtimeHome, "cloudvault", "control.sock"); got != want {
		t.Fatalf("ControlSocketPath = %q, want %q", got, want)
	}
	if got, want := ManDir(false), filepath.Join(dataHome, "man", "man1"); got != want {
		t.Fatalf("ManDir(user) = %q, want %q", got, want)
	}
	if got := ManDir(true); got != "/usr/local/share/man/man1" {
		t.Fatalf("ManDir(system) = %q", got)
	}
	if got, want := DesktopDir(false), filepath.Join(dataHome, "applications"); got != want {
		t.Fatalf("DesktopDir(user) = %q, want %q", got, want)
	}
	if got, want := IconDir(false), filepath.Join(dataHome, "icons", "hicolor", "scalable", "apps"); got != want {
		t.Fatalf("IconDir(user) = %q, want %q", got, want)
	}
	if got := CompletionPath("bash", false); !filepath.IsAbs(got) {
		t.Fatalf("CompletionPath(bash) = %q", got)
	}
	if got := CompletionPath("zsh", true); got != "/usr/local/share/zsh/site-functions/_cloudvault" {
		t.Fatalf("CompletionPath(zsh, system) = %q", got)
	}
	if got := CompletionPath("fish", false); got != filepath.Join(home, "cfg", "fish", "completions", "cloudvault.fish") {
		t.Fatalf("CompletionPath(fish, user) = %q", got)
	}
	if got := CompletionPath("unknown", false); got != "" {
		t.Fatalf("CompletionPath(unknown) = %q, want empty", got)
	}

	// Relative or nonexistent XDG_RUNTIME_DIR must return "".
	t.Setenv("XDG_RUNTIME_DIR", "relative/run")
	if got := RuntimeDir(); got != "" || ControlSocketPath() != "" {
		t.Fatalf("relative XDG_RUNTIME_DIR must be ignored, got %q", got)
	}
	t.Setenv("XDG_RUNTIME_DIR", filepath.Join(home, "does-not-exist"))
	if got := RuntimeDir(); got != "" {
		t.Fatalf("missing XDG_RUNTIME_DIR must be ignored, got %q", got)
	}
}

func TestWriteFileAtomicCreatesPermissionsAndReplaces(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "nested", "secret.dat")

	if err := WriteFileAtomic(target, []byte("first"), 0o600); err != nil {
		t.Fatalf("first write: %v", err)
	}
	info, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %o, want 0600", info.Mode().Perm())
	}
	if err := WriteFileAtomic(target, []byte("second"), 0o600); err != nil {
		t.Fatalf("second write: %v", err)
	}
	got, err := os.ReadFile(target)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "second" {
		t.Fatalf("content = %q, want second", string(got))
	}
	// Ensure no leftover temp files remain in the directory.
	entries, err := os.ReadDir(filepath.Dir(target))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("expected 1 file in dir, got %d", len(entries))
	}

	// Rename failure (target is an existing directory) returns error and cleans up temp file.
	dirTarget := filepath.Join(dir, "existing-dir")
	if err := os.MkdirAll(dirTarget, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := WriteFileAtomic(dirTarget, []byte("fail"), 0o600); err == nil {
		t.Fatal("expected WriteFileAtomic to fail when target is a directory")
	}
	leftovers, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range leftovers {
		if filepath.Ext(e.Name()) == ".tmp" || len(e.Name()) > 0 && e.Name()[0] == '.' {
			t.Fatalf("leftover temp file after failed rename: %s", e.Name())
		}
	}
}
