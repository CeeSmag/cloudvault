package system

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"time"
)

// browserCheck is the outcome of probing the desktop session for a way to
// open a web page.
type browserCheck struct {
	Available bool
	Opener    string
	Args      []string
	Reason    string
}

// OpenBrowser opens an http:// or https:// url using the desktop's configured browser opener.
func OpenBrowser(url string) error {
	trimmed := strings.TrimSpace(url)
	if !strings.HasPrefix(trimmed, "http://") && !strings.HasPrefix(trimmed, "https://") {
		return errors.New("refusing to open non-HTTP(S) URL")
	}
	if strings.ContainsAny(trimmed, "\r\n\x00") {
		return errors.New("invalid characters in URL")
	}
	return openURL(trimmed)
}

// openURL opens url with the desktop's opener and reports failure (it waits
// for xdg-open, which exits non-zero when nothing could open it). It is a
// variable so tests never open a real browser.
var openURL = func(url string) error {
	check := checkBrowser()
	if !check.Available {
		return errors.New(strings.SplitN(check.Reason, "\n", 2)[0])
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, check.Opener, append(append([]string{}, check.Args...), url)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = err.Error()
		}
		return errors.New(msg)
	}
	return nil
}

// checkBrowser inspects the current Linux session to verify if a graphical
// desktop environment is active and if a supported browser or opener utility is installed.
func checkBrowser() browserCheck {
	wayland := os.Getenv("WAYLAND_DISPLAY")
	display := os.Getenv("DISPLAY")
	if wayland == "" && display == "" {
		return browserCheck{
			Available: false,
			Reason:    "No graphical display detected ($DISPLAY and $WAYLAND_DISPLAY are unset).\nThe dashboard is running in a headless server or an SSH session without GUI forwarding.",
		}
	}

	// Check for standard desktop openers
	if p, err := exec.LookPath("xdg-open"); err == nil {
		return browserCheck{Available: true, Opener: p}
	}
	if p, err := exec.LookPath("gio"); err == nil {
		return browserCheck{Available: true, Opener: p, Args: []string{"open"}}
	}

	// Fallback check for known graphical web browser binaries
	browsers := []string{
		"firefox", "chromium", "google-chrome", "google-chrome-stable",
		"brave", "brave-browser", "zen-browser", "epiphany", "microsoft-edge", "opera",
	}
	for _, b := range browsers {
		if p, err := exec.LookPath(b); err == nil {
			return browserCheck{Available: true, Opener: p}
		}
	}

	return browserCheck{
		Available: false,
		Reason:    "A display session was detected, but no default browser opener ('xdg-open', 'gio') or graphical web browser executable was found in PATH.",
	}
}
