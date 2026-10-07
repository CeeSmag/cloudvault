package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// Desktop tray integration that does not depend on the tray library:
// launching the terminal dashboard, the XDG autostart entry that starts the
// tray at login, and stopping running tray processes on uninstall. The tray
// itself lives in tray_linux.go.

const trayAutostartName = "cloudvault-tray.desktop"

// hasGraphicalSession reports whether this process runs inside a desktop
// session (X11 or Wayland). It is checked once when the tray starts.
func hasGraphicalSession() bool {
	return os.Getenv("WAYLAND_DISPLAY") != "" || os.Getenv("DISPLAY") != ""
}

// terminalCommand returns the command that opens a terminal window running
// argv, preferring the desktop's own terminal (Konsole on KDE, Console or
// GNOME Terminal on GNOME) and falling back to common terminals.
func terminalCommand(argv []string) (*exec.Cmd, error) {
	type term struct {
		bin  string
		args []string // placed before argv
	}
	generic := []term{
		{"xdg-terminal-exec", nil},
		{"konsole", []string{"-e"}},
		{"kgx", []string{"--"}},
		{"gnome-terminal", []string{"--"}},
		{"ptyxis", []string{"--"}},
		{"xfce4-terminal", []string{"-x"}},
		{"kitty", nil},
		{"alacritty", []string{"-e"}},
		{"foot", nil},
		{"wezterm", []string{"start", "--"}},
		{"xterm", []string{"-e"}},
	}
	desktop := strings.ToUpper(os.Getenv("XDG_CURRENT_DESKTOP"))
	var preferred []term
	switch {
	case strings.Contains(desktop, "KDE"):
		preferred = []term{{"konsole", []string{"-e"}}}
	case strings.Contains(desktop, "GNOME"):
		preferred = []term{{"kgx", []string{"--"}}, {"ptyxis", []string{"--"}}, {"gnome-terminal", []string{"--"}}}
	}
	for _, t := range append(preferred, generic...) {
		if p, err := exec.LookPath(t.bin); err == nil {
			return exec.Command(p, append(append([]string{}, t.args...), argv...)...), nil
		}
	}
	return nil, fmt.Errorf("no terminal emulator found")
}

// openDashboardInTerminal opens the interactive terminal dashboard in a new
// terminal window.
func openDashboardInTerminal() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cmd, err := terminalCommand([]string{exe, "--dashboard", "--no-install"})
	if err != nil {
		return err
	}
	return startDetached(cmd)
}

// openWebAppInBrowser opens the local web app in the default browser.
func openWebAppInBrowser() error {
	check := checkDesktopEnvironmentWithBrowser()
	if !check.Available {
		return fmt.Errorf("%s", check.Reason)
	}
	url := getLocalWebURL(loadConfig().ListenAddr)
	return startDetached(exec.Command(check.Opener, append(append([]string{}, check.Args...), url)...))
}

// startDetached starts cmd in its own session so it outlives the tray, and
// reaps it when it exits.
func startDetached(cmd *exec.Cmd) error {
	cmd.Stdin, cmd.Stdout, cmd.Stderr = nil, nil, nil
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

func trayAutostartPath(home string) string {
	return filepath.Join(home, ".config", "autostart", trayAutostartName)
}

// installTrayAutostart makes the desktop start the tray at login (KDE Plasma,
// GNOME and other XDG desktops all read ~/.config/autostart). uid/gid own the
// file when this runs as root on the user's behalf; pass -1 to skip.
func installTrayAutostart(home, exe string, uid, gid int) error {
	path := trayAutostartPath(home)
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	content := fmt.Sprintf(`[Desktop Entry]
Type=Application
Name=CloudVault Tray
Comment=Shows whether the CloudVault server is running
Exec=%s --tray
Icon=folder-cloud
Terminal=false
NoDisplay=true
X-GNOME-Autostart-enabled=true
X-KDE-autostart-after=panel
`, desktopExecQuote(exe))
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		return err
	}
	if uid >= 0 {
		_ = os.Chown(filepath.Dir(path), uid, gid)
		_ = os.Chown(path, uid, gid)
	}
	return nil
}

// desktopExecQuote quotes a path for the Exec key of a .desktop file.
func desktopExecQuote(s string) string {
	if !strings.ContainsAny(s, " \t\"'\\$`") {
		return s
	}
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "`", "\\`", `$`, `\$`)
	return `"` + r.Replace(s) + `"`
}

// startTrayNow launches the tray right away (instead of at the next login)
// when this process runs inside a desktop session.
func startTrayNow(exe string) {
	if !hasGraphicalSession() {
		return
	}
	_ = startDetached(exec.Command(exe, "--tray"))
}

// stopTrayProcesses ends running "cloudvault --tray" processes of this user.
func stopTrayProcesses() {
	entries, _ := os.ReadDir("/proc")
	self := os.Getpid()
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid == self {
			continue
		}
		raw, err := os.ReadFile(filepath.Join("/proc", e.Name(), "cmdline"))
		if err != nil {
			continue
		}
		args := strings.Split(strings.TrimRight(string(raw), "\x00"), "\x00")
		if len(args) >= 2 && filepath.Base(args[0]) == "cloudvault" && args[1] == "--tray" {
			_ = syscall.Kill(pid, syscall.SIGTERM)
		}
	}
}

// removeTrayAutostart stops the tray and removes its login entry.
func removeTrayAutostart(home string) {
	stopTrayProcesses()
	removeTrayAutostartFile(home)
}

func removeTrayAutostartFile(home string) {
	_ = os.Remove(trayAutostartPath(home))
}
