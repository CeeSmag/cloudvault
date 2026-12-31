package config

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func TestDefaultStorageDir(t *testing.T) {
	home := t.TempDir()
	if got, want := DefaultStorageDir(home), filepath.Join(home, "VaultStorage"); got != want {
		t.Fatalf("new install: got %q, want %q", got, want)
	}

	// A plain ~/cloudvault folder (e.g. a git clone) is not mistaken for storage.
	legacy := filepath.Join(home, "cloudvault")
	if err := os.MkdirAll(legacy, 0o755); err != nil {
		t.Fatal(err)
	}
	if got, want := DefaultStorageDir(home), filepath.Join(home, "VaultStorage"); got != want {
		t.Fatalf("plain cloudvault folder: got %q, want %q", got, want)
	}

	// Storage left by an older version (it has .trash) keeps being used.
	if err := os.MkdirAll(filepath.Join(legacy, ".trash"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := DefaultStorageDir(home); got != legacy {
		t.Fatalf("legacy storage: got %q, want %q", got, legacy)
	}
}

func TestNormalizeHostname(t *testing.T) {
	cases := []struct {
		input   string
		want    string
		wantErr bool
	}{
		{"", "cloudvault", false},
		{"-", "cloudvault", false},
		{"office", "cloudvault-office", false},
		{"Office PC", "cloudvault-office-pc", false},
		{"cloudvault-office", "cloudvault-office", false},
		{"cloudvault", "cloudvault", false},
		{"@#$%", "", true},
	}

	for _, tc := range cases {
		got, err := NormalizeHostname(tc.input)
		if tc.wantErr {
			if err == nil {
				t.Errorf("NormalizeHostname(%q) expected error, got %q", tc.input, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("NormalizeHostname(%q) unexpected error: %v", tc.input, err)
		}
		if got != tc.want {
			t.Errorf("NormalizeHostname(%q) = %q, want %q", tc.input, got, tc.want)
		}
	}
}

func TestNormalizeHardwareAccel(t *testing.T) {
	cases := []struct {
		input string
		want  string
	}{
		{"", HWAccelAuto},
		{"auto", HWAccelAuto},
		{"AUTO", HWAccelAuto},
		{"cpu", HWAccelCPU},
		{"CPU", HWAccelCPU},
		{"nvenc", HWAccelNVENC},
		{"vaapi", HWAccelVAAPI},
		{"qsv", HWAccelQSV},
		{"invalid", HWAccelAuto},
	}
	for _, tc := range cases {
		if got := NormalizeHardwareAccel(tc.input); got != tc.want {
			t.Errorf("NormalizeHardwareAccel(%q) = %q, want %q", tc.input, got, tc.want)
		}
	}
}

func TestIgnoreOSJunkDefaultsToOn(t *testing.T) {
	if !DefaultConfig().IgnoreOSJunk {
		t.Fatal("the junk file filter must be ON in a new configuration")
	}
}

// A configuration saved without the key (older versions) gets the default; one
// that says false keeps it.
func TestIgnoreOSJunkInSavedConfigurations(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	path := filepath.Join(home, ".config", "couldvault-config.json")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	// Never read or write the real configuration.
	if got := ConfigFilePath(); !strings.HasPrefix(got, home) {
		t.Fatalf("the configuration path %q is outside the temporary home %q", got, home)
	}

	if err := os.WriteFile(path, []byte(`{"listen_addr":"127.0.0.1:1"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if !LoadConfig().IgnoreOSJunk {
		t.Error("a configuration without the key must get the default (ON)")
	}
	if err := os.WriteFile(path, []byte(`{"listen_addr":"127.0.0.1:1","ignore_os_junk":false}`), 0600); err != nil {
		t.Fatal(err)
	}
	if LoadConfig().IgnoreOSJunk {
		t.Error("an explicit false must stay false")
	}
	if err := os.WriteFile(path, []byte(`{"listen_addr":"127.0.0.1:1","ignore_os_junk":true}`), 0600); err != nil {
		t.Fatal(err)
	}
	if !LoadConfig().IgnoreOSJunk {
		t.Error("an explicit true must stay true")
	}
}

func TestUploadWorkersValidationAndDefault(t *testing.T) {
	def := DefaultUploadWorkers()
	if def < 1 {
		t.Fatalf("DefaultUploadWorkers must be >= 1, got %d", def)
	}

	cfg := DefaultConfig()
	if cfg.UploadWorkers != def {
		t.Fatalf("DefaultConfig().UploadWorkers = %d, want %d", cfg.UploadWorkers, def)
	}

	// Validate boundaries
	cores := 8
	if _, err := ValidateUploadWorkers(0, cores); err == nil {
		t.Error("expected error for 0 workers")
	}
	if _, err := ValidateUploadWorkers(-1, cores); err == nil {
		t.Error("expected error for negative workers")
	}
	if _, err := ValidateUploadWorkers(9, cores); err == nil {
		t.Error("expected error for workers > threads")
	}
	if val, err := ValidateUploadWorkers(4, cores); err != nil || val != 4 {
		t.Errorf("ValidateUploadWorkers(4, 8) = (%d, %v), want (4, nil)", val, err)
	}
	if val, err := ValidateUploadWorkers(cores, cores); err != nil || val != cores {
		t.Errorf("ValidateUploadWorkers(8, 8) = (%d, %v), want (8, nil)", val, err)
	}

	// Normalize boundaries
	if NormalizeUploadWorkers(0) != def {
		t.Errorf("NormalizeUploadWorkers(0) = %d, want %d", NormalizeUploadWorkers(0), def)
	}
	if NormalizeUploadWorkers(-5) != def {
		t.Errorf("NormalizeUploadWorkers(-5) = %d, want %d", NormalizeUploadWorkers(-5), def)
	}
	maxThreads := max(runtime.NumCPU(), 1)
	if got := NormalizeUploadWorkers(maxThreads + 9999); got != maxThreads {
		t.Errorf("NormalizeUploadWorkers(%d) = %d, want %d", maxThreads+9999, got, maxThreads)
	}
}

func TestUploadWorkersInSavedConfigurations(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	path := filepath.Join(home, ".config", "couldvault-config.json")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}

	// Configuration without upload_workers gets default
	if err := os.WriteFile(path, []byte(`{"listen_addr":"127.0.0.1:1"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if got := LoadConfig().UploadWorkers; got < 1 {
		t.Errorf("expected positive default upload_workers, got %d", got)
	}

	// Explicit valid upload_workers is kept
	if err := os.WriteFile(path, []byte(`{"listen_addr":"127.0.0.1:1","upload_workers":2}`), 0600); err != nil {
		t.Fatal(err)
	}
	if got := LoadConfig().UploadWorkers; got != 2 {
		t.Errorf("expected upload_workers = 2, got %d", got)
	}
}

func TestRescanMinutesDefaultsToFiveAndZeroSwitchesItOff(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	if got := LoadConfig().RescanMinutes; got != 5 {
		t.Fatalf("default rescan_minutes = %d, want 5", got)
	}

	path := filepath.Join(home, ".config", "couldvault-config.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	// a file written before the setting existed keeps the default
	if err := os.WriteFile(path, []byte(`{"listen_addr":"127.0.0.1:1"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := LoadConfig().RescanMinutes; got != DefaultRescanMinutes {
		t.Fatalf("rescan_minutes of an older file = %d, want the default", got)
	}
	// an explicit 0 is "off", not "missing"
	if err := os.WriteFile(path, []byte(`{"listen_addr":"127.0.0.1:1","rescan_minutes":0}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := LoadConfig().RescanMinutes; got != 0 {
		t.Fatalf("rescan_minutes: 0 became %d", got)
	}
}

func TestSectionGapDefaultAndPersistence(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	if got := LoadConfig().EffectiveSectionGap(); got != DefaultSectionGap {
		t.Fatalf("default section_gap = %d, want %d", got, DefaultSectionGap)
	}

	path := filepath.Join(home, ".config", "couldvault-config.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{"listen_addr":"127.0.0.1:1","section_gap":0}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := LoadConfig().EffectiveSectionGap(); got != 0 {
		t.Fatalf("section_gap: 0 became %d", got)
	}

	if err := os.WriteFile(path, []byte(`{"listen_addr":"127.0.0.1:1","section_gap":99}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := LoadConfig().EffectiveSectionGap(); got != MaxSectionGap {
		t.Fatalf("section_gap: 99 clamped to %d, want %d", got, MaxSectionGap)
	}
}

func TestColorPaletteNormalizeAndEffective(t *testing.T) {
	cases := map[string]string{
		"":           DefaultColorPalette,
		"  ":         DefaultColorPalette,
		"catppuccin": "catppuccin",
		"Catppuccin": "catppuccin",
		"dracula":    "dracula",
		"DRACULA":    "dracula",
		"nord":       "nord",
		"tokyonight": "tokyonight",
		"custom":     "custom",
	}
	for in, want := range cases {
		if got := NormalizeColorPalette(in); got != want {
			t.Errorf("NormalizeColorPalette(%q) = %q, want %q", in, got, want)
		}
	}

	cfg := Config{ColorPalette: "Dracula"}
	if got := cfg.EffectiveColorPalette(); got != "dracula" {
		t.Errorf("EffectiveColorPalette() = %q, want %q", got, "dracula")
	}
}

func TestWebappEnabledDefaultAndPersistence(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	// Default config must have WebappEnabled = true
	if got := LoadConfig().WebappEnabled; !got {
		t.Fatalf("default WebappEnabled = false, want true")
	}

	path := filepath.Join(home, ".config", "couldvault-config.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	// An older config without webapp_enabled keeps the default true
	if err := os.WriteFile(path, []byte(`{"listen_addr":"127.0.0.1:1"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := LoadConfig().WebappEnabled; !got {
		t.Fatalf("older config file without webapp_enabled: got %v, want true", got)
	}

	// Explicit false is loaded as false
	if err := os.WriteFile(path, []byte(`{"listen_addr":"127.0.0.1:1","webapp_enabled":false}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := LoadConfig().WebappEnabled; got {
		t.Fatalf("explicit webapp_enabled:false became true")
	}
}

func TestMasterPasswordIsHashedOnSaveAndLoad(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	path := filepath.Join(home, ".config", "couldvault-config.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}

	// 1. Legacy plaintext in JSON is migrated to Argon2id hash on LoadConfig
	if err := os.WriteFile(path, []byte(`{"master_password":"test-password","listen_addr":"127.0.0.1:1"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := LoadConfig()
	if !IsPasswordHash(cfg.MasterPassword) {
		t.Fatalf("expected MasterPassword to be hashed on load, got %q", cfg.MasterPassword)
	}
	if !VerifyPassword("test-password", cfg.MasterPassword) {
		t.Fatalf("VerifyPassword failed against migrated hash")
	}
	if VerifyPassword("wrong-password", cfg.MasterPassword) {
		t.Fatalf("VerifyPassword accepted wrong password")
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), `"test-password"`) {
		t.Fatalf("plaintext password remained on disk after migration:\n%s", string(raw))
	}
}

func TestParallelPasswordChecksShareTheArgon2Slots(t *testing.T) {
	hash, err := HashPassword("test-password")
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	var bad atomic.Int32
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if !VerifyPassword("test-password", hash) {
				bad.Add(1)
			}
		}()
	}
	wg.Wait()
	if bad.Load() != 0 {
		t.Fatalf("%d of 8 parallel checks of the right password failed", bad.Load())
	}
	if cap(argon2Slots) != 2 || len(argon2Slots) != 0 {
		t.Fatalf("argon2 slots: %d held of %d, want 0 of 2", len(argon2Slots), cap(argon2Slots))
	}
}
