package main

import (
	"bytes"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestUseLegacyDashboard(t *testing.T) {
	cases := []struct {
		name   string
		flag   bool
		cfg    *Config
		legacy bool
	}{
		{name: "the Bubble Tea dashboard is the default", cfg: &Config{}},
		{name: "--legacy-tui asks for the old one", flag: true, cfg: &Config{}, legacy: true},
		{name: "legacy_tui in the config sticks", cfg: &Config{LegacyTUI: true}, legacy: true},
		{name: "both agree", flag: true, cfg: &Config{LegacyTUI: true}, legacy: true},
		{name: "no config at all still opens the new one"},
	}
	for _, c := range cases {
		if got := useLegacyDashboard(c.flag, c.cfg); got != c.legacy {
			t.Errorf("%s: got legacy=%v, want %v", c.name, got, c.legacy)
		}
	}
}

// TestBTModelSurvivesTheRealConstructor checks the model the runner builds is
// usable before any message arrives: a zero size must render nothing rather
// than panic, because the first frame can be asked for before the terminal
// has reported its size.
func TestBTModelSurvivesTheRealConstructor(t *testing.T) {
	cfg := Config{ListenAddr: "127.0.0.1:1", StorageDir: t.TempDir(), TrashTTLDays: 30}
	m := newBTModel(newRealBackend(&cfg))
	if got := m.render(0, 0); got != "" {
		t.Errorf("a zero-size frame rendered %q", got)
	}
	if view := m.View(); !view.AltScreen || view.MouseMode != tea.MouseModeNone {
		t.Errorf("the view is not set up as a full-screen, selectable UI: %+v", view)
	}
	frame := m.render(100, 30)
	if frame == "" {
		t.Error("the dashboard rendered nothing on a real backend")
	}
}

// The dashboard asks the terminal to turn wheel notches into arrow keys
// (DEC private mode 1007) instead of capturing the mouse, and puts the
// setting back on the way out. This is what lets text be selected by dragging
// while the wheel still scrolls the long pages.
func TestBTAltScrollIsEnabledAndRestored(t *testing.T) {
	var out bytes.Buffer
	restore := btEnableAltScroll(&out)
	if got := out.String(); got != "\x1b[?1007s\x1b[?1007h" {
		t.Fatalf("starting wrote %q", got)
	}
	out.Reset()
	restore()
	if got := out.String(); got != "\x1b[?1007r" {
		t.Errorf("restoring wrote %q", got)
	}
}
