package config

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

// isolatedHome points the config file at a fresh temporary home.
func isolatedHome(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("SUDO_USER", "")
	if !strings.HasPrefix(ConfigFilePath(), home) {
		t.Fatalf("config file %s is outside the test home %s", ConfigFilePath(), home)
	}
}

// librarySpacing has the dashboard library's field names, as the library
// hands its spacing to the store.
type librarySpacing struct {
	TerminalPage, PageSection, Section, SectionOption int
}

func TestDashboardStoreMissingKeys(t *testing.T) {
	isolatedHome(t)
	var s DashboardStore
	for _, key := range []string{DashboardKeySpacing, DashboardKeyPalette, DashboardKeyInterval, "dashygotui.glyphs", "dashygotui.background", "other"} {
		var dst any
		if found, err := s.Get(key, &dst); found || err != nil {
			t.Errorf("Get(%q) on a fresh config = %v, %v; want not found", key, found, err)
		}
	}
}

func TestDashboardStoreRoundTrips(t *testing.T) {
	isolatedHome(t)
	var s DashboardStore

	if err := s.Set(DashboardKeySpacing, librarySpacing{TerminalPage: 2, PageSection: 1, Section: 99, SectionOption: 3}); err != nil {
		t.Fatal(err)
	}
	var sp librarySpacing
	if found, err := s.Get(DashboardKeySpacing, &sp); !found || err != nil {
		t.Fatalf("spacing: %v %v", found, err)
	}
	if sp != (librarySpacing{TerminalPage: 2, PageSection: 1, Section: MaxSectionGap, SectionOption: 3}) {
		t.Fatalf("spacing = %+v (the section gap is clamped)", sp)
	}
	if cfg := LoadConfig(); *cfg.TerminalPageGap != 2 || *cfg.SectionOptionGap != 3 {
		t.Fatalf("the spacing is saved in the config fields: %+v", cfg)
	}

	if err := s.Set(DashboardKeyPalette, "Dracula"); err != nil {
		t.Fatal(err)
	}
	var palette string
	if found, _ := s.Get(DashboardKeyPalette, &palette); !found || palette != "dracula" || LoadConfig().ColorPalette != "dracula" {
		t.Fatalf("palette = %q", palette)
	}

	if err := s.Set(DashboardKeyInterval, int64(2500)); err != nil {
		t.Fatal(err)
	}
	var ms int
	if found, _ := s.Get(DashboardKeyInterval, &ms); !found || ms != 2500 || LoadConfig().DashboardIntervalMS != 2500 {
		t.Fatalf("interval = %d", ms)
	}

	if err := s.Set(DashboardKeyTrashDays, 14); err != nil {
		t.Fatal(err)
	}
	var days int
	if found, _ := s.Get(DashboardKeyTrashDays, &days); !found || days != 14 || LoadConfig().TrashTTLDays != 14 {
		t.Fatalf("trash days = %d", days)
	}
}

func TestDashboardStoreRefuses(t *testing.T) {
	isolatedHome(t)
	var s DashboardStore
	for key, v := range map[string]any{
		"dashygotui.glyphs":     "tty",
		"dashygotui.background": "paint",
		"unknown":               1,
	} {
		if err := s.Set(key, v); !errors.Is(err, ErrNotStored) {
			t.Errorf("Set(%q) = %v, want ErrNotStored", key, err)
		}
	}
	for key, v := range map[string]any{DashboardKeyInterval: 0, DashboardKeyTrashDays: -1, DashboardKeySpacing: "x"} {
		if err := s.Set(key, v); err == nil {
			t.Errorf("Set(%q, %v) must be refused", key, v)
		}
	}
}
