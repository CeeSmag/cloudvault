package config

import (
	"os"
	"path/filepath"
	"strings"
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
