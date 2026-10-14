package tui

import (
	"bytes"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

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

func TestBTModelInitialViewLiveLogs(t *testing.T) {
	m, f := newBTTest(t, true)
	btSize(t, m, 120, 32)
	m.setInitialView(btViewLogs)

	if m.view != btViewLogs {
		t.Fatalf("expected view to be btViewLogs, got %v", m.view)
	}
	if !f.has("wantdiag:true,true") {
		t.Errorf("expected wantdiag:true,true to be recorded on fake backend, got calls: %v", f.calls)
	}

	frame := m.render(120, 32)
	if !strings.Contains(frame, "Live Activity") && !strings.Contains(frame, "STREAMING") {
		t.Errorf("rendered frame does not show Live Activity header: %q", frame)
	}

	// Pressing 'q' should go back to Diagnostics
	btPress(t, m, "q")
	if m.view != btViewDiag {
		t.Fatalf("expected view after first 'q' to be btViewDiag, got %v", m.view)
	}

	// Pressing 'q' again should go back to Dashboard
	btPress(t, m, "q")
	if m.view != btViewDash {
		t.Fatalf("expected view after second 'q' to be btViewDash, got %v", m.view)
	}

	// Pressing 'q' on Dashboard should quit
	btPress(t, m, "q")
	if !m.quitting {
		t.Fatalf("expected model to be quitting after 'q' on Dashboard")
	}
}

func TestWithLiveLogsOption(t *testing.T) {
	var opt dashboardOptions
	WithLiveLogs()(&opt)
	if opt.initialView != btViewLogs {
		t.Errorf("expected initialView to be btViewLogs, got %v", opt.initialView)
	}
}
