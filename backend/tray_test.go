package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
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
		"XFCE":         {"konsole", "-e", "/x/cloudvault", "--dashboard"}, // first generic match
	}
	for desktop, want := range cases {
		t.Setenv("XDG_CURRENT_DESKTOP", desktop)
		cmd, err := terminalCommand([]string{"/x/cloudvault", "--dashboard"})
		if err != nil {
			t.Fatalf("%s: %v", desktop, err)
		}
		got := append([]string{filepath.Base(cmd.Path)}, cmd.Args[1:]...)
		if strings.Join(got, " ") != strings.Join(want, " ") {
			t.Errorf("%s: got %q, want %q", desktop, got, want)
		}
	}

	t.Setenv("PATH", t.TempDir())
	if _, err := terminalCommand([]string{"x"}); err == nil {
		t.Error("expected an error when no terminal is installed")
	}
}

func TestTrayAutostartEntry(t *testing.T) {
	home := t.TempDir()
	exe := "/opt/Cloud Vault/cloudvault"
	if err := installTrayAutostart(home, exe, -1, -1); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(trayAutostartPath(home))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `Exec="/opt/Cloud Vault/cloudvault" --tray`) {
		t.Fatalf("Exec line not quoted correctly:\n%s", data)
	}

	removeTrayAutostartFile(home)
	if _, err := os.Stat(trayAutostartPath(home)); !os.IsNotExist(err) {
		t.Fatal("autostart entry was not removed")
	}
}

func TestTrayDisabledWithoutDesktop(t *testing.T) {
	t.Setenv("DISPLAY", "")
	t.Setenv("WAYLAND_DISPLAY", "")
	if hasGraphicalSession() {
		t.Fatal("expected no graphical session")
	}
}
