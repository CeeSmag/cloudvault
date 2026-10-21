package tui

import (
	"strings"
	"testing"
)

func TestBTIntegrityCheckIsOnByDefaultAndShownInTheMenu(t *testing.T) {
	if !defaultConfig().IntegrityScrub {
		t.Fatal("the integrity check must be ON by default")
	}
	m, f := newBTTest(t, true)
	f.cfg.IntegrityScrub = true
	m.sync()
	m.dashPage = btDashActions
	btSize(t, m, 120, 44)
	plain := btPlain(t, m, 120, 44)
	for _, want := range []string{"[15] Integrity Check", "[16] Diagnostics & Logs", "[17] Reset All Settings"} {
		if !strings.Contains(plain, want) {
			t.Errorf("the dashboard does not show %q", want)
		}
	}
}

func TestBTIntegrityCheckPopupExplainsAndSwitchesOff(t *testing.T) {
	m, f := newBTTest(t, true)
	f.cfg.IntegrityScrub = true
	f.snap.Integrity = integrityStatus{Known: true, Enabled: true, LastPass: 1_700_000_000, Recorded: 120}
	m.sync()
	btSize(t, m, 120, 44)
	btGoto(t, m, "15")
	btPress(t, m, "enter")
	if m.modal != btModalScrub || m.scrub == nil || m.scrub.cursor != 0 {
		t.Fatalf("[15] did not open the pop-up on ON (modal %d)", m.modal)
	}
	text := btModalText(m, 120, 44)
	for _, want := range []string{
		"Integrity Check", "bit rot", "SHA-256", "about once a week", "one file at a time",
		"never changes or deletes the content of a file", "No damage found among 120 checked files",
		"ON (Recommended)", "[✓ current]", "OFF", "Esc",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the pop-up does not say %q: %q", want, text)
		}
	}

	btPress(t, m, "2", "enter")
	if !f.has("set:integrity_scrub=off") {
		t.Fatalf("did not save OFF: %v", f.calls)
	}
	if !f.has("do:restart") {
		t.Fatalf("a running server was not restarted: %v", f.calls)
	}
	if m.modal != btModalNone {
		t.Error("the pop-up stayed open after saving")
	}
}

func TestBTIntegrityCheckChoosingTheCurrentValueChangesNothing(t *testing.T) {
	m, f := newBTTest(t, true)
	f.cfg.IntegrityScrub = true
	m.sync()
	m.dashPage = btDashActions
	btSize(t, m, 120, 44)
	btGoto(t, m, "15")
	btPress(t, m, "enter", "enter")
	if len(f.mutating()) != 0 {
		t.Fatalf("an unchanged choice saved or restarted: %v", f.calls)
	}
	if !strings.Contains(m.flash, "already ON") {
		t.Errorf("flash = %q", m.flash)
	}
	btGoto(t, m, "15")
	btPress(t, m, "enter", "esc")
	if len(f.mutating()) != 0 || m.modal != btModalNone {
		t.Fatalf("Esc changed something: %v (modal %d)", f.mutating(), m.modal)
	}
}

func TestBTIntegrityCheckShowsDamagedFiles(t *testing.T) {
	m, f := newBTTest(t, true)
	f.cfg.IntegrityScrub = true
	f.snap.Integrity = integrityStatus{Known: true, Enabled: true, Damaged: 2, Files: []string{"/photos/a.jpg", "/docs/b.pdf"}}
	m.sync()
	m.dashPage = btDashActions
	btSize(t, m, 120, 44)
	if plain := btPlain(t, m, 120, 44); !strings.Contains(plain, "[2 DAMAGED]") {
		t.Error("the menu does not warn about damaged files")
	}
	btGoto(t, m, "15")
	btPress(t, m, "enter")
	text := btModalText(m, 120, 44)
	for _, want := range []string{"2 DAMAGED", "Damaged files: 2", "/photos/a.jpg", "/docs/b.pdf"} {
		if !strings.Contains(text, want) {
			t.Errorf("the pop-up does not say %q: %q", want, text)
		}
	}
}

func TestBTIntegrityCheckWithTheServerStopped(t *testing.T) {
	m, f := newBTTest(t, true)
	f.snap.CVOnline = false
	f.cfg.IntegrityScrub = false
	m.sync()
	m.dashPage = btDashActions
	btSize(t, m, 120, 44)
	if plain := btPlain(t, m, 120, 44); !strings.Contains(plain, "[OFF]") {
		t.Error("the menu does not show [OFF]")
	}
	btGoto(t, m, "15")
	btPress(t, m, "enter", "up", "enter")
	if !f.has("set:integrity_scrub=on") {
		t.Fatalf("did not save ON: %v", f.calls)
	}
	if f.has("do:restart") {
		t.Errorf("a stopped server was restarted: %v", f.calls)
	}
}

func TestRealBackendSavesTheIntegritySetting(t *testing.T) {
	b := realTestBackend(t)
	if _, err := b.SetConfig(setIntegrity, "maybe"); err == nil {
		t.Fatal("a value that is not on or off must be refused")
	}
	if _, err := b.SetConfig(setIntegrity, "off"); err != nil || loadConfig().IntegrityScrub {
		t.Fatalf("off: %v saved=%v", err, loadConfig().IntegrityScrub)
	}
	if _, err := b.SetConfig(setIntegrity, "on"); err != nil || !loadConfig().IntegrityScrub {
		t.Fatalf("on: %v saved=%v", err, loadConfig().IntegrityScrub)
	}
}
