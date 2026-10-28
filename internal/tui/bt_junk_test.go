package tui

import (
	"strings"
	"testing"
)

func TestBTJunkFilterIsOnByDefaultAndShownInTheMenu(t *testing.T) {
	if !defaultConfig().IgnoreOSJunk {
		t.Fatal("the junk file filter must be ON by default")
	}
	m, _ := newBTTest(t, true)
	m.dashPage = btDashActions
	btSize(t, m, 120, 32)
	plain := strings.Join(btFrameOf(t, m, 120, 32), "\n")
	for _, want := range []string{"Junk File Filter", "[14]", "[ON]", "[5 tools]"} {
		if !strings.Contains(plain, want) {
			t.Errorf("the dashboard does not show %q", want)
		}
	}
}

func TestBTJunkFilterPopupExplainsAndSwitchesOff(t *testing.T) {
	m, f := newBTTest(t, true)
	btSize(t, m, 120, 32)
	btGoto(t, m, "14")
	btPress(t, m, "enter")
	if m.modal != btModalJunk || m.activeModal == nil {
		t.Fatalf("[14] did not open the pop-up on ON (modal %d)", m.modal)
	}
	text := btModalText(m, 120, 32)
	for _, want := range []string{
		"Junk File Filter", "Thumbs.db", ".DS_Store", "hides them from lists and search",
		"throws them away when they are uploaded", "stores and shows them like any other file",
		"never deleted", "ON (Recommended)", "OFF", "[✓ current]", "Esc",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the pop-up does not say %q: %q", want, text)
		}
	}

	btPress(t, m, "2", "enter")
	if !f.has("set:ignore_os_junk=off") {
		t.Fatalf("did not save OFF: %v", f.calls)
	}
	if !f.has("do:restart") {
		t.Fatalf("a running server was not restarted: %v", f.calls)
	}
	if m.modal != btModalNone {
		t.Error("the pop-up stayed open after saving")
	}
}

func TestBTJunkFilterSwitchesOnWhenItIsOff(t *testing.T) {
	m, f := newBTTest(t, true)
	f.cfg.IgnoreOSJunk = false
	m.sync()
	m.dashPage = btDashActions
	btSize(t, m, 120, 32)
	if plain := strings.Join(btFrameOf(t, m, 120, 32), "\n"); !strings.Contains(plain, "[OFF]") {
		t.Fatal("the menu does not show [OFF]")
	}
	btGoto(t, m, "14")
	btPress(t, m, "enter")
	if m.activeModal == nil || !strings.Contains(btModalText(m, 120, 32), "❯ [2] OFF") {
		t.Fatalf("the pop-up did not start on the current setting (OFF)")
	}
	btPress(t, m, "up", "enter")
	if !f.has("set:ignore_os_junk=on") {
		t.Fatalf("did not save ON: %v", f.calls)
	}
}

func TestBTJunkFilterChoosingTheCurrentValueChangesNothing(t *testing.T) {
	m, f := newBTTest(t, true)
	btSize(t, m, 120, 32)
	btGoto(t, m, "14")
	btPress(t, m, "enter", "enter")
	if f.has("set:ignore_os_junk=on") || f.has("set:ignore_os_junk=off") || f.has("do:restart") {
		t.Fatalf("an unchanged choice saved or restarted: %v", f.calls)
	}
	if !strings.Contains(m.flash, "already ON") {
		t.Errorf("flash = %q", m.flash)
	}
}

func TestBTJunkFilterEscapeCancels(t *testing.T) {
	m, f := newBTTest(t, true)
	btSize(t, m, 120, 32)
	btGoto(t, m, "14")
	btPress(t, m, "enter", "2", "esc")
	if m.modal != btModalNone || m.activeModal != nil {
		t.Fatal("Esc did not close the pop-up")
	}
	if f.has("set:ignore_os_junk=off") {
		t.Fatalf("Esc saved a change: %v", f.calls)
	}
	// the cursor keys move between the two answers and stay inside them
	btPress(t, m, "enter", "down", "down", "down", "k")
	if !strings.Contains(btModalText(m, 120, 32), "❯") {
		t.Fatalf("cursor missing in junk modal")
	}
}

func TestBTJunkFilterWhileServerStoppedDoesNotRestart(t *testing.T) {
	m, f := newBTTest(t, true)
	f.snap.CVOnline = false
	m.sync()
	btSize(t, m, 120, 32)
	btGoto(t, m, "14")
	btPress(t, m, "enter", "2", "enter")
	if !f.has("set:ignore_os_junk=off") {
		t.Fatalf("did not save OFF: %v", f.calls)
	}
	if f.has("do:restart") {
		t.Errorf("restarted a stopped server: %v", f.calls)
	}
	if !strings.Contains(m.flash, "when the server starts") {
		t.Errorf("flash = %q", m.flash)
	}
}

func TestBTJunkFilterPopupFitsSmallTerminals(t *testing.T) {
	for _, size := range [][2]int{{80, 24}, {60, 20}, {40, 16}} {
		m, _ := newBTTest(t, true)
		btSize(t, m, size[0], size[1])
		btGoto(t, m, "14")
		btPress(t, m, "enter")
		for _, line := range m.modalBox(size[0], size[1]) {
			if w := btWidth(line); w > size[0] {
				t.Errorf("%dx%d: a pop-up line is %d wide: %q", size[0], size[1], w, line)
			}
		}
	}
}
