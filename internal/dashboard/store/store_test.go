package store

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"cloudvault/internal/config"
)

func isolatedHome(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("SUDO_USER", "")
	if !strings.HasPrefix(config.ConfigFilePath(), home) {
		t.Fatalf("config file %s is outside the test home %s", config.ConfigFilePath(), home)
	}
}

type librarySpacing struct {
	TerminalPage, PageSection, Section, SectionOption int
}

func TestStoreMissingKeys(t *testing.T) {
	isolatedHome(t)
	var s Store
	for _, key := range []string{KeySpacing, KeyPalette, KeyInterval, KeyGlyphs, KeyBG, KeyBGBefore, "other"} {
		var dst any
		if found, err := s.Get(key, &dst); found || err != nil {
			t.Errorf("Get(%q) on a fresh config = %v, %v; want not found", key, found, err)
		}
	}
}

func TestStoreRoundTrips(t *testing.T) {
	isolatedHome(t)
	var s Store

	if err := s.Set(KeySpacing, librarySpacing{TerminalPage: 2, PageSection: 1, Section: 99, SectionOption: 3}); err != nil {
		t.Fatal(err)
	}
	var sp librarySpacing
	if found, err := s.Get(KeySpacing, &sp); !found || err != nil {
		t.Fatalf("spacing: %v %v", found, err)
	}
	if sp != (librarySpacing{TerminalPage: 2, PageSection: 1, Section: config.MaxSectionGap, SectionOption: 3}) {
		t.Fatalf("spacing = %+v (the section gap is clamped)", sp)
	}
	if cfg := config.LoadConfig(); *cfg.TerminalPageGap != 2 || *cfg.SectionOptionGap != 3 {
		t.Fatalf("the spacing is saved in the config fields: %+v", cfg)
	}

	if err := s.Set(KeyPalette, "Dracula"); err != nil {
		t.Fatal(err)
	}
	var palette string
	if found, _ := s.Get(KeyPalette, &palette); !found || palette != "dracula" || config.LoadConfig().ColorPalette != "dracula" {
		t.Fatalf("palette = %q", palette)
	}

	if err := s.Set(KeyInterval, int64(2500)); err != nil {
		t.Fatal(err)
	}
	var ms int
	if found, _ := s.Get(KeyInterval, &ms); !found || ms != 2500 || config.LoadConfig().DashboardIntervalMS != 2500 {
		t.Fatalf("interval = %d", ms)
	}

	if err := s.Set(KeyTrashDays, 14); err != nil {
		t.Fatal(err)
	}
	var days int
	if found, _ := s.Get(KeyTrashDays, &days); !found || days != 14 || config.LoadConfig().TrashTTLDays != 14 {
		t.Fatalf("trash days = %d", days)
	}
}

func TestStoreModes(t *testing.T) {
	isolatedHome(t)
	var s Store
	for key, mode := range map[string]string{KeyGlyphs: "tty", KeyBG: "off", KeyBGBefore: "paint"} {
		if err := s.Set(key, mode); err != nil {
			t.Fatalf("Set(%q, %q): %v", key, mode, err)
		}
		var got string
		if found, err := s.Get(key, &got); !found || err != nil || got != mode {
			t.Fatalf("Get(%q) = %q, %v, %v", key, got, found, err)
		}
	}
	cfg := config.LoadConfig()
	if cfg.DashboardGlyphs != "tty" || cfg.DashboardBackground != "off" || cfg.DashboardBackgroundBeforeTransparent != "paint" {
		t.Fatalf("saved %+v", cfg)
	}
}

func TestStorePreservesUnrelatedSettingsAtomically(t *testing.T) {
	isolatedHome(t)
	if err := config.Update(func(c *config.Config) {
		c.ListenAddr = "127.0.0.1:9123"
		c.WebappEnabled = false
	}); err != nil {
		t.Fatal(err)
	}
	var s Store
	if err := s.Set(KeyPalette, "nord"); err != nil {
		t.Fatal(err)
	}
	cfg := config.LoadConfig()
	if cfg.ListenAddr != "127.0.0.1:9123" || cfg.WebappEnabled || cfg.ColorPalette != "nord" {
		t.Fatalf("unrelated settings overwritten: %+v", cfg)
	}
}

func TestStoreRefusesInvalidValues(t *testing.T) {
	isolatedHome(t)
	var s Store
	if err := s.Set("unknown", 1); !errors.Is(err, ErrNotStored) {
		t.Errorf("Set(unknown) = %v, want ErrNotStored", err)
	}
	for key, v := range map[string]any{
		KeyInterval:  0,
		KeyTrashDays: -1,
		KeySpacing:   "x",
		KeyGlyphs:    "fancy",
		KeyBG:        3,
		KeyPalette:   123,
	} {
		if err := s.Set(key, v); err == nil {
			t.Errorf("Set(%q, %v) must be refused", key, v)
		}
	}
}
