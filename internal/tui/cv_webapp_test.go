package tui

import (
	"strings"
	"testing"
)

func TestBTWebappIsOnByDefaultAndShownInTheMenu(t *testing.T) {
	if !defaultConfig().WebappEnabled {
		t.Fatal("the web app must be ON by default")
	}
	m, _ := newBTTest(t, true)
	m.dashPage = btDashActions
	btSize(t, m, 120, 32)
	plain := strings.Join(btFrameOf(t, m, 120, 32), "\n")
	for _, want := range []string{"Web App", "[15]", "[ON]"} {
		if !strings.Contains(plain, want) {
			t.Errorf("the dashboard does not show %q", want)
		}
	}
}

func TestBTWebappPopupExplainsAndSwitchesOff(t *testing.T) {
	m, f := newBTTest(t, true)
	btSize(t, m, 120, 32)
	btGoto(t, m, "15")
	btPress(t, m, "enter")
	if m.modal != btModalWebapp || m.activeModal == nil {
		t.Fatalf("[15] did not open the pop-up on ON (modal %d)", m.modal)
	}
	text := btModalText(m, 120, 32)
	for _, want := range []string{
		"Web App", "browser-based file manager", "Vue 3",
		"ON (Recommended)", "OFF", "VaultDrive", "[✓ current]", "Esc",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the pop-up does not say %q: %q", want, text)
		}
	}

	btPress(t, m, "2", "enter")
	if !f.has("set:webapp_enabled=off") {
		t.Fatalf("did not save OFF: %v", f.calls)
	}
	if m.modal != btModalNone {
		t.Error("the pop-up stayed open after saving")
	}
}

func TestBTWebappSwitchesOnWhenItIsOff(t *testing.T) {
	m, f := newBTTest(t, true)
	f.cfg.WebappEnabled = false
	m.sync()
	m.dashPage = btDashActions
	btSize(t, m, 120, 32)
	if plain := strings.Join(btFrameOf(t, m, 120, 32), "\n"); !strings.Contains(plain, "[OFF]") {
		t.Fatal("the menu does not show [OFF]")
	}
	btGoto(t, m, "15")
	btPress(t, m, "enter")
	if m.activeModal == nil || !strings.Contains(btModalText(m, 120, 32), "❯ [2] OFF") {
		t.Fatalf("the pop-up did not start on the current setting (OFF)")
	}
	btPress(t, m, "up", "enter")
	if !f.has("set:webapp_enabled=on") {
		t.Fatalf("did not save ON: %v", f.calls)
	}
}

func TestBTWebappChoosingTheCurrentValueChangesNothing(t *testing.T) {
	m, f := newBTTest(t, true)
	btSize(t, m, 120, 32)
	btGoto(t, m, "15")
	btPress(t, m, "enter", "enter")
	if f.has("set:webapp_enabled=on") || f.has("set:webapp_enabled=off") {
		t.Fatalf("an unchanged choice saved: %v", f.calls)
	}
	if !strings.Contains(m.flash, "already ON") {
		t.Errorf("flash = %q", m.flash)
	}
}

func TestBTWebappEscapeCancels(t *testing.T) {
	m, f := newBTTest(t, true)
	btSize(t, m, 120, 32)
	btGoto(t, m, "15")
	btPress(t, m, "enter", "2", "esc")
	if m.modal != btModalNone || m.activeModal != nil {
		t.Fatal("Esc did not close the pop-up")
	}
	if f.has("set:webapp_enabled=off") {
		t.Fatalf("Esc saved a change: %v", f.calls)
	}
}

func TestBTOpenWebDisabledWhenWebappOff(t *testing.T) {
	m, f := newBTTest(t, true)
	f.cfg.WebappEnabled = false
	m.sync()
	m.dashPage = btDashActions
	btSize(t, m, 120, 32)

	// Item [7] badge should show [disabled]
	plain := strings.Join(btFrameOf(t, m, 120, 32), "\n")
	if !strings.Contains(plain, "[disabled]") {
		t.Fatalf("item [7] does not show [disabled] when webapp is off: %s", plain)
	}

	// Pressing [7] should display a flash message and NOT attempt to open browser
	btGoto(t, m, "7")
	btPress(t, m, "enter")
	if f.has("do:open_web") {
		t.Fatalf("do:open_web was dispatched when webapp was disabled")
	}
	if !strings.Contains(m.flash, "The web app is disabled") {
		t.Fatalf("flash did not inform user that webapp is disabled: %q", m.flash)
	}

	// Pressing shortcut 'o' should also be blocked
	m.flash = ""
	btPress(t, m, "o")
	if f.has("do:open_web") {
		t.Fatalf("pressing 'o' opened web app when disabled")
	}
	if !strings.Contains(m.flash, "The web app is disabled") {
		t.Fatalf("flash did not inform user on shortcut 'o': %q", m.flash)
	}
}

func TestBTWebappPopupFitsSmallTerminals(t *testing.T) {
	for _, size := range [][2]int{{80, 24}, {60, 20}, {40, 16}} {
		m, _ := newBTTest(t, true)
		btSize(t, m, size[0], size[1])
		btGoto(t, m, "15")
		btPress(t, m, "enter")
		for _, line := range m.modalBox(size[0], size[1]) {
			if w := btWidth(line); w > size[0] {
				t.Errorf("%dx%d: a pop-up line is %d wide: %q", size[0], size[1], w, line)
			}
		}
	}
}
