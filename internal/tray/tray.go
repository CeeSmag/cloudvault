package tray

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
)

const AutostartFileName = "cloudvault-tray.desktop"

// Process-inspection hooks (overridden in tests so `go test ./internal/tray`
// never scans real /proc or signals the user's live desktop tray).
var (
	procRoot    = "/proc"
	currentEUID = os.Geteuid
	selfPID     = os.Getpid
	killProcess = syscall.Kill
)

// HasGraphicalSession reports whether an X11 or Wayland display is active.
func HasGraphicalSession() bool {
	return os.Getenv("WAYLAND_DISPLAY") != "" || os.Getenv("DISPLAY") != ""
}

// TerminalCommand finds an available terminal emulator and builds the command
// to run argv inside it. Honors xdg-terminal-exec, $TERMINAL, the active
// desktop environment (colon-separated $XDG_CURRENT_DESKTOP), and common fallbacks.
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

	var candidates []term
	// 1. Standard Freedesktop xdg-terminal-exec takes priority if installed.
	candidates = append(candidates, term{"xdg-terminal-exec", nil})

	// 2. Respect explicit $TERMINAL user preference.
	if envTerm := strings.TrimSpace(os.Getenv("TERMINAL")); envTerm != "" {
		candidates = append(candidates, termForBinary(envTerm))
	}

	// 3. Desktop-specific preference (XDG_CURRENT_DESKTOP is colon-separated).
	for _, part := range strings.Split(os.Getenv("XDG_CURRENT_DESKTOP"), ":") {
		switch strings.ToUpper(strings.TrimSpace(part)) {
		case "KDE":
			candidates = append(candidates, term{"konsole", []string{"-e"}})
		case "GNOME":
			candidates = append(candidates,
				term{"kgx", []string{"--"}},
				term{"ptyxis", []string{"--"}},
				term{"gnome-terminal", []string{"--"}},
			)
		case "XFCE":
			candidates = append(candidates, term{"xfce4-terminal", []string{"-x"}})
		}
	}
	candidates = append(candidates, generic...)

	seen := make(map[string]struct{}, len(candidates))
	for _, t := range candidates {
		if _, dup := seen[t.bin]; dup {
			continue
		}
		seen[t.bin] = struct{}{}
		if p, err := exec.LookPath(t.bin); err == nil {
			return exec.Command(p, append(append([]string{}, t.args...), argv...)...), nil
		}
	}
	return nil, fmt.Errorf("no terminal emulator found")
}

func termForBinary(bin string) struct {
	bin  string
	args []string
} {
	switch filepath.Base(bin) {
	case "xdg-terminal-exec", "kitty", "foot":
		return struct {
			bin  string
			args []string
		}{bin, nil}
	case "kgx", "gnome-terminal", "ptyxis":
		return struct {
			bin  string
			args []string
		}{bin, []string{"--"}}
	case "xfce4-terminal":
		return struct {
			bin  string
			args []string
		}{bin, []string{"-x"}}
	case "wezterm":
		return struct {
			bin  string
			args []string
		}{bin, []string{"start", "--"}}
	default:
		return struct {
			bin  string
			args []string
		}{bin, []string{"-e"}}
	}
}

// OpenDashboardInTerminal launches the CloudVault terminal dashboard in a
// detached desktop terminal emulator.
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

// StartDetached starts cmd in a new session with stdio detached and reaps the
// child in a background goroutine so no zombie process is left behind.
func StartDetached(cmd *exec.Cmd) error {
	cmd.Stdin, cmd.Stdout, cmd.Stderr = nil, nil, nil
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() {
		// Reap detached child exit status; exit code belongs to the child UI.
		_ = cmd.Wait()
	}()
	return nil
}

// AutostartPath returns the XDG Autostart .desktop path for home.
// Honors absolute $XDG_CONFIG_HOME when home is empty or matches $HOME;
// otherwise uses <home>/.config/autostart (e.g. under sudo for SUDO_USER).
func AutostartPath(home string) string {
	if xdg := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); xdg != "" && filepath.IsAbs(xdg) {
		if home == "" || filepath.Clean(home) == filepath.Clean(os.Getenv("HOME")) {
			return filepath.Join(filepath.Clean(xdg), "autostart", AutostartFileName)
		}
	}
	return filepath.Join(home, ".config", "autostart", AutostartFileName)
}

// InstallAutostart atomically writes a Freedesktop-compliant XDG Autostart
// entry pointing at exe.
func InstallAutostart(home, exe string, uid, gid int) error {
	path := AutostartPath(home)
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	cleanExe := strings.NewReplacer("\r", "", "\n", "", "\x00", "").Replace(exe)
	content := fmt.Sprintf(`[Desktop Entry]
Type=Application
Version=1.0
Name=CloudVault Tray
Comment=Shows whether the CloudVault server is running
TryExec=%s
Exec=%s --tray
Icon=folder-cloud
Terminal=false
NoDisplay=true
X-GNOME-Autostart-enabled=true
X-KDE-autostart-after=panel
`, cleanExe, DesktopExecQuote(cleanExe))

	if err := writeDesktopFileAtomic(path, []byte(content), uid, gid); err != nil {
		return err
	}
	if uid >= 0 {
		// Best effort: ensure newly created autostart dir is owned by the target user.
		_ = os.Chown(dir, uid, gid)
	}
	return nil
}

func writeDesktopFileAtomic(path string, data []byte, uid, gid int) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, "."+AutostartFileName+".tmp-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()        // best-effort cleanup on write error
		_ = os.Remove(tmpPath) // remove partial temp file
	}
	if err := tmp.Chmod(0o644); err != nil {
		cleanup()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath) // remove unclosed temp file
		return err
	}
	if uid >= 0 {
		// Best effort: preserve target user ownership when invoked under sudo.
		_ = os.Chown(tmpPath, uid, gid)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		_ = os.Remove(tmpPath) // rename failed; remove temp file
		return err
	}
	// Best effort: sync parent directory so the rename is durable.
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	return nil
}

// DesktopExecQuote quotes an executable path for the Freedesktop Desktop Entry
// Exec key: escapes '%' as '%%' (preventing field-code expansion) and quotes
// paths containing any reserved Exec characters.
func DesktopExecQuote(s string) string {
	s = strings.NewReplacer("\r", "", "\n", "", "\x00", "").Replace(s)
	escaped := strings.ReplaceAll(s, "%", "%%")
	const reserved = " \t\n\"'\\><~|&;$*?#()`"
	if !strings.ContainsAny(escaped, reserved) {
		return escaped
	}
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "`", "\\`", `$`, `\$`)
	return `"` + r.Replace(escaped) + `"`
}

// StartTrayNow launches exe --tray in a detached session if a graphical
// session is active.
func StartTrayNow(exe string) {
	if !HasGraphicalSession() {
		return
	}
	// Best effort: desktop tray is optional; failures do not block the dashboard.
	_ = StartDetached(exec.Command(exe, "--tray"))
}

// StopTrayProcesses sends SIGTERM to any running `cloudvault ... --tray`
// process owned by the current effective UID.
func StopTrayProcesses() {
	entries, err := os.ReadDir(procRoot)
	if err != nil {
		return
	}
	self := selfPID()
	wantUID := uint32(currentEUID())
	for _, e := range entries {
		pid, err := strconv.Atoi(e.Name())
		if err != nil || pid <= 1 || pid == self {
			continue
		}
		procDir := filepath.Join(procRoot, e.Name())
		info, err := os.Stat(procDir)
		if err != nil {
			continue
		}
		if st, ok := info.Sys().(*syscall.Stat_t); ok && st.Uid != wantUID {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(procDir, "cmdline"))
		if err != nil {
			continue
		}
		args := strings.Split(strings.TrimRight(string(raw), "\x00"), "\x00")
		if len(args) >= 2 && filepath.Base(args[0]) == "cloudvault" && slices.Contains(args[1:], "--tray") {
			// Best effort: process may have exited between /proc read and kill.
			_ = killProcess(pid, syscall.SIGTERM)
		}
	}
}

// RemoveAutostart stops running tray instances owned by the current user and
// removes the XDG Autostart .desktop entry.
func RemoveAutostart(home string) {
	StopTrayProcesses()
	// Best effort: entry may already be absent during uninstall.
	_ = os.Remove(AutostartPath(home))
}
