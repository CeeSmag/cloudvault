package tray_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cloudvault/internal/tray"
)

func TestTerminalCommandPrefersDesktopTerminal(t *testing.T) {
	bin := t.TempDir()
	for _, name := range []string{"konsole", "kgx", "xterm"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"), 0755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin)

	cases := map[string][]string{
		"KDE":          {"konsole", "-e", "/x/cloudvault", "--dashboard"},
		"ubuntu:GNOME": {"kgx", "--", "/x/cloudvault", "--dashboard"},
		"XFCE":         {"konsole", "-e", "/x/cloudvault", "--dashboard"},
	}
	for desktop, want := range cases {
		t.Setenv("XDG_CURRENT_DESKTOP", desktop)
		cmd, err := tray.TerminalCommand([]string{"/x/cloudvault", "--dashboard"})
		if err != nil {
			t.Fatalf("%s: %v", desktop, err)
		}
		got := append([]string{filepath.Base(cmd.Path)}, cmd.Args[1:]...)
		if strings.Join(got, " ") != strings.Join(want, " ") {
			t.Errorf("%s: got %q, want %q", desktop, got, want)
		}
	}

	t.Setenv("PATH", t.TempDir())
	if _, err := tray.TerminalCommand([]string{"x"}); err == nil {
		t.Error("expected an error when no terminal is installed")
	}
}

func TestTrayAutostartEntry(t *testing.T) {
	home := t.TempDir()
	exe := "/opt/Cloud Vault/cloudvault"
	if err := tray.InstallAutostart(home, exe, -1, -1); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(tray.AutostartPath(home))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `Exec="/opt/Cloud Vault/cloudvault" --tray`) {
		t.Fatalf("Exec line not quoted correctly:\n%s", data)
	}

	tray.RemoveAutostart(home)
	if _, err := os.Stat(tray.AutostartPath(home)); !os.IsNotExist(err) {
		t.Fatal("autostart entry was not removed")
	}
}

func TestHasGraphicalSessionAndDesktopExecQuote(t *testing.T) {
	t.Setenv("DISPLAY", "")
	t.Setenv("WAYLAND_DISPLAY", "")
	if tray.HasGraphicalSession() {
		t.Errorf("expected false when neither DISPLAY nor WAYLAND_DISPLAY is set")
	}
	// StartTrayNow must be a safe no-op with no graphical session.
	tray.StartTrayNow("/nonexistent/cloudvault")

	t.Setenv("WAYLAND_DISPLAY", "wayland-0")
	if !tray.HasGraphicalSession() {
		t.Errorf("expected true when WAYLAND_DISPLAY is set")
	}

	if got := tray.DesktopExecQuote("/usr/bin/cloudvault"); got != "/usr/bin/cloudvault" {
		t.Errorf("plain path was modified: %q", got)
	}
	if got := tray.DesktopExecQuote(`/opt/my "vault"/$bin`); got != `"/opt/my \"vault\"/\$bin"` {
		t.Errorf("quoted path = %q", got)
	}
}

func TestTrayDisabledWithoutDesktop(t *testing.T) {
	t.Setenv("DISPLAY", "")
	t.Setenv("WAYLAND_DISPLAY", "")
	if tray.HasGraphicalSession() {
		t.Fatal("expected no graphical session")
	}
}
