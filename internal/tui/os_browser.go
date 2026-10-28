package tui

import (
	"os"
	"os/exec"
	"runtime"
)

// DesktopBrowserCheck contains the outcome of probing the host desktop session and browser launcher.
type DesktopBrowserCheck struct {
	Available bool
	Opener    string
	Args      []string
	Reason    string
}

// checkDesktopEnvironmentWithBrowser inspects the current session to verify if a graphical
// desktop environment is active and if a supported browser or opener utility is installed.
func checkDesktopEnvironmentWithBrowser() DesktopBrowserCheck {
	switch runtime.GOOS {
	case "darwin":
		if p, err := exec.LookPath("open"); err == nil {
			return DesktopBrowserCheck{Available: true, Opener: p}
		}
		return DesktopBrowserCheck{
			Available: false,
			Reason:    "The 'open' command is not available in PATH on macOS.",
		}

	case "windows":
		return DesktopBrowserCheck{
			Available: true,
			Opener:    "rundll32",
			Args:      []string{"url.dll,FileProtocolHandler"},
		}

	default: // linux, freebsd, openbsd, etc.
		wayland := os.Getenv("WAYLAND_DISPLAY")
		display := os.Getenv("DISPLAY")
		if wayland == "" && display == "" {
			return DesktopBrowserCheck{
				Available: false,
				Reason:    "No graphical display detected ($DISPLAY and $WAYLAND_DISPLAY are unset).\nThe dashboard is running in a headless server or an SSH session without GUI forwarding.",
			}
		}

		// Check for standard desktop openers
		if p, err := exec.LookPath("xdg-open"); err == nil {
			return DesktopBrowserCheck{Available: true, Opener: p}
		}
		if p, err := exec.LookPath("gio"); err == nil {
			return DesktopBrowserCheck{Available: true, Opener: p, Args: []string{"open"}}
		}

		// Fallback check for known graphical web browser binaries
		browsers := []string{
			"firefox", "chromium", "google-chrome", "google-chrome-stable",
			"brave", "brave-browser", "zen-browser", "epiphany", "microsoft-edge", "opera",
		}
		for _, b := range browsers {
			if p, err := exec.LookPath(b); err == nil {
				return DesktopBrowserCheck{Available: true, Opener: p}
			}
		}

		return DesktopBrowserCheck{
			Available: false,
			Reason:    "A display session was detected, but no default browser opener ('xdg-open', 'gio') or graphical web browser executable was found in PATH.",
		}
	}
}
