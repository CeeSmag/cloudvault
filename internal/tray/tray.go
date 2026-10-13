package tray

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

const AutostartFileName = "cloudvault-tray.desktop"

func HasGraphicalSession() bool {
	return os.Getenv("WAYLAND_DISPLAY") != "" || os.Getenv("DISPLAY") != ""
}

func TerminalCommand(argv []string) (*exec.Cmd, error) {
	type term struct {
		bin  string
		args []string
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

func OpenDashboardInTerminal() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cmd, err := TerminalCommand([]string{exe, "--dashboard", "--no-install"})
	if err != nil {
		return err
	}
	return StartDetached(cmd)
}

func StartDetached(cmd *exec.Cmd) error {
	cmd.Stdin, cmd.Stdout, cmd.Stderr = nil, nil, nil
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

func AutostartPath(home string) string {
	return filepath.Join(home, ".config", "autostart", AutostartFileName)
}

func InstallAutostart(home, exe string, uid, gid int) error {
	path := AutostartPath(home)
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
`, DesktopExecQuote(exe))
	if err := os.WriteFile(path, []byte(content), 0644); err != nil {
		return err
	}
	if uid >= 0 {
		_ = os.Chown(filepath.Dir(path), uid, gid)
		_ = os.Chown(path, uid, gid)
	}
	return nil
}

func DesktopExecQuote(s string) string {
	if !strings.ContainsAny(s, " \t\"'\\$`") {
		return s
	}
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "`", "\\`", `$`, `\$`)
	return `"` + r.Replace(s) + `"`
}

func StartTrayNow(exe string) {
	if !HasGraphicalSession() {
		return
	}
	_ = StartDetached(exec.Command(exe, "--tray"))
}

func StopTrayProcesses() {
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

func RemoveAutostart(home string) {
	StopTrayProcesses()
	_ = os.Remove(AutostartPath(home))
}
