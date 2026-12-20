package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestConfig_WarnLoggerAndHelpers(t *testing.T) {
	var warnings []string
	orig := WarnLogger
	t.Cleanup(func() { WarnLogger = orig })
	WarnLogger = func(format string, args ...any) {
		warnings = append(warnings, format)
	}
	logWarn("test warning %d", 1)
	if len(warnings) != 1 {
		t.Fatalf("WarnLogger calls = %d, want 1", len(warnings))
	}

	home := t.TempDir()
	t.Setenv("HOME", home)
	if got := ResolveStorageDir("~"); got != home {
		t.Fatalf("ResolveStorageDir(~) = %q, want %q", got, home)
	}
	if got := ResolveStorageDir("~/files"); got != filepath.Join(home, "files") {
		t.Fatalf("ResolveStorageDir(~/files) = %q", got)
	}
	if got := ResolveStorageDir("rel/path"); !filepath.IsAbs(got) {
		t.Fatalf("ResolveStorageDir(rel/path) = %q, want absolute", got)
	}

	// Gap pointer and clamping helpers
	var c Config
	if c.EffectiveTerminalPageGap() != DefaultTerminalPageGap ||
		c.EffectivePageSectionGap() != DefaultPageSectionGap ||
		c.EffectiveSectionGap() != DefaultSectionGap ||
		c.EffectiveSectionOptionGap() != DefaultSectionOptionGap {
		t.Fatal("default effective gaps mismatch")
	}
	c.TerminalPageGap = IntPtr(-5)
	c.PageSectionGap = IntPtr(99)
	c.SectionGap = IntPtr(99)
	c.SectionOptionGap = IntPtr(-1)
	if c.EffectiveTerminalPageGap() != MinTerminalPageGap ||
		c.EffectivePageSectionGap() != MaxPageSectionGap ||
		c.EffectiveSectionGap() != MaxSectionGap ||
		c.EffectiveSectionOptionGap() != MinSectionOptionGap {
		t.Fatal("clamped effective gaps mismatch")
	}
	c.TerminalPageGap = IntPtr(3)
	c.PageSectionGap = IntPtr(4)
	c.SectionOptionGap = IntPtr(2)
	if c.EffectiveTerminalPageGap() != 3 || c.EffectivePageSectionGap() != 4 || c.EffectiveSectionOptionGap() != 2 {
		t.Fatal("in-range effective gaps mismatch")
	}

	if NormalizeUploadWorkersMode("MANUAL") != UploadWorkersModeManual {
		t.Fatal("expected manual")
	}
	if NormalizeUploadWorkersMode("other") != UploadWorkersModeAuto {
		t.Fatal("expected auto")
	}
	if _, err := ValidateUploadWorkers(0, 0); err == nil {
		t.Fatal("expected error for workers < 1")
	}
	if got, err := ValidateUploadWorkers(1, 0); err != nil || got != 1 {
		t.Fatalf("ValidateUploadWorkers(1, 0) = (%d, %v)", got, err)
	}
	if _, err := ValidateUploadWorkers(5, 2); err == nil {
		t.Fatal("expected error for workers > ceiling")
	}
}

func TestConfig_HostnameAndListenAddrEdges(t *testing.T) {
	if _, err := NormalizeHostname(strings.Repeat("a", MaxHostnameLen)); err == nil {
		t.Fatal("expected error for overlong hostname")
	}
	if got, err := NormalizeHostname("my---nas--01"); err != nil || got != "cloudvault-my-nas-01" {
		t.Fatalf("NormalizeHostname = (%q, %v)", got, err)
	}
	if got, changed := MigrateHostname(""); got != TailscaleHostnamePrefix || !changed {
		t.Fatalf("MigrateHostname('') = (%q, %v)", got, changed)
	}
	if got, changed := MigrateHostname("!!!"); got != TailscaleHostnamePrefix || !changed {
		t.Fatalf("MigrateHostname('!!!') = (%q, %v)", got, changed)
	}
	if got, changed := MigrateHostname("mybox"); got != "cloudvault-mybox" || !changed {
		t.Fatalf("MigrateHostname('mybox') = (%q, %v)", got, changed)
	}

	if got := DialListenAddr(":8080:bad"); got != "127.0.0.1:8080:bad" {
		t.Fatalf("DialListenAddr(:8080:bad) = %q", got)
	}
	if got := LocalWebURL(":8080:bad"); got != "http://127.0.0.1:8080:bad" {
		t.Fatalf("LocalWebURL(:8080:bad) = %q", got)
	}
}

func TestConfig_LoadSaveMigrationAndAltPath(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	cfgDir := filepath.Join(home, ".config")
	if err := os.MkdirAll(cfgDir, 0700); err != nil {
		t.Fatal(err)
	}

	// Alternate filename cloudvault-config.json is picked up when primary doesn't exist.
	alt := filepath.Join(cfgDir, "cloudvault-config.json")
	raw := `{"storage_dir":"./storage","tailscale_hostname":"myserver","storage_limit_mb":"2GB","disk_reserve_mb":"bad"}`
	if err := os.WriteFile(alt, []byte(raw), 0600); err != nil {
		t.Fatal(err)
	}
	if got := ConfigFilePath(); got != alt {
		t.Fatalf("ConfigFilePath() = %q, want %q", got, alt)
	}
	loaded := LoadConfig()
	if loaded.StorageDir != filepath.Join(home, "VaultStorage") {
		t.Fatalf("StorageDir = %q", loaded.StorageDir)
	}
	if loaded.TailscaleHostname != "cloudvault-myserver" {
		t.Fatalf("migrated TailscaleHostname = %q", loaded.TailscaleHostname)
	}
	if loaded.StorageLimitMB != 2048 {
		t.Fatalf("StorageLimitMB = %d, want 2048", loaded.StorageLimitMB)
	}
	if loaded.DiskReserveMB != DefaultDiskReserveMB {
		t.Fatalf("DiskReserveMB = %d, want %d", loaded.DiskReserveMB, DefaultDiskReserveMB)
	}

	// Bad JSON returns nil warnings from decodeStorageSizes.
	if w := decodeStorageSizes([]byte("{invalid"), &Config{}); w != nil {
		t.Fatalf("decodeStorageSizes invalid = %v, want nil", w)
	}

	// Untrusted CWD config.json must NOT be auto-imported (prevents CWD hijack).
	home2 := t.TempDir()
	t.Setenv("HOME", home2)
	t.Setenv("XDG_CONFIG_HOME", "")
	wd := t.TempDir()
	t.Chdir(wd)
	if err := os.WriteFile(filepath.Join(wd, "config.json"), []byte(`{"listen_addr":"127.0.0.1:9191"}`), 0600); err != nil {
		t.Fatal(err)
	}
	c2 := LoadConfig()
	if c2.ListenAddr != DefaultListenAddr {
		t.Fatalf("CWD config.json was imported: ListenAddr = %q, want %q", c2.ListenAddr, DefaultListenAddr)
	}

	// SaveConfig error when ~/.config is a regular file (cannot MkdirAll).
	home3 := t.TempDir()
	t.Setenv("HOME", home3)
	t.Setenv("XDG_CONFIG_HOME", "")
	if err := os.WriteFile(filepath.Join(home3, ".config"), []byte("blocker"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := SaveConfig(DefaultConfig()); err == nil {
		t.Fatal("expected SaveConfig error when .config is a file")
	}
	// LoadConfig handles save error gracefully on first creation.
	_ = LoadConfig()
}

func TestConfig_PasswordEdges(t *testing.T) {
	if got, err := HashPassword(""); err != nil || got != "" {
		t.Fatalf("HashPassword('') = (%q, %v)", got, err)
	}
	hashed, err := HashPassword("secret-pass")
	if err != nil {
		t.Fatal(err)
	}
	if again, err := HashPassword(hashed); err != nil || again != hashed {
		t.Fatalf("re-hashing already hashed password changed it: (%q, %v)", again, err)
	}
	if VerifyPassword("", hashed) || VerifyPassword("secret-pass", "") {
		t.Fatal("empty candidate or stored should fail")
	}
	if !VerifyPassword("plain", "plain") || VerifyPassword("wrong", "plain") {
		t.Fatal("legacy plaintext verify failed")
	}
	// Malformed argon2 hashes
	if VerifyPassword("x", argon2Prefix+"nodollar") {
		t.Fatal("expected false for missing $")
	}
	if VerifyPassword("x", argon2Prefix+"!!!$!!!") {
		t.Fatal("expected false for invalid base64")
	}
	if VerifyPassword("x", argon2Prefix+"$") {
		t.Fatal("expected false for empty salt/key")
	}
}

func TestConfig_SizeAndStorageLimitBoundaries(t *testing.T) {
	// FormatMB exact boundaries (MB, GB, fractional GB, TB, fractional TB)
	cases := []struct {
		mb   int64
		want string
	}{
		{0, "0 MB"},
		{500, "500 MB"},
		{1023, "1023 MB"},
		{1024, "1 GB"},
		{1536, "1.5 GB"},
		{1024 * 1024, "1 TB"},
		{1024*1024 + 512*1024, "1.5 TB"},
		{2 * 1024 * 1024, "2 TB"},
	}
	for _, tc := range cases {
		if got := FormatMB(tc.mb); got != tc.want {
			t.Errorf("FormatMB(%d) = %q, want %q", tc.mb, got, tc.want)
		}
	}

	// NormalizeStorage exact boundary coverage (kills gremlins mutants)
	c := Config{StorageLimitMB: -1, DiskReserveMB: MinStorageMB - 1}
	w := c.NormalizeStorage()
	if len(w) != 2 || c.StorageLimitMB != 0 || c.DiskReserveMB != MinStorageMB {
		t.Fatalf("NormalizeStorage negative/low = (%+v, %v)", c, w)
	}

	c2 := Config{StorageLimitMB: 1, DiskReserveMB: MinStorageMB}
	w2 := c2.NormalizeStorage()
	if len(w2) != 1 || c2.StorageLimitMB != MinStorageMB || c2.DiskReserveMB != MinStorageMB {
		t.Fatalf("NormalizeStorage below-min limit = (%+v, %v)", c2, w2)
	}

	c3 := Config{StorageLimitMB: MinStorageMB, DiskReserveMB: MaxSizeMB}
	if w3 := c3.NormalizeStorage(); len(w3) != 0 || c3.StorageLimitMB != MinStorageMB || c3.DiskReserveMB != MaxSizeMB {
		t.Fatalf("NormalizeStorage exact bounds = (%+v, %v)", c3, w3)
	}

	c4 := Config{StorageLimitMB: MaxSizeMB + 10, DiskReserveMB: MaxSizeMB + 10}
	if w4 := c4.NormalizeStorage(); len(w4) != 0 || c4.StorageLimitMB != MaxSizeMB || c4.DiskReserveMB != MaxSizeMB {
		t.Fatalf("NormalizeStorage above max = (%+v, %v)", c4, w4)
	}
}
