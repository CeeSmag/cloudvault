package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

func xdgBaseDir(envVar, fallbackSubdir string) string {
	if xdg := strings.TrimSpace(os.Getenv(envVar)); xdg != "" && filepath.IsAbs(xdg) {
		return filepath.Clean(xdg)
	}
	if home := GetUserHome(); home != "" && home != "/home" {
		return filepath.Join(home, fallbackSubdir)
	}
	return ""
}

// XDGDataHome returns $XDG_DATA_HOME when set to an absolute path, or
// $HOME/.local/share otherwise.
func XDGDataHome() string {
	return xdgBaseDir("XDG_DATA_HOME", filepath.Join(".local", "share"))
}

// XDGStateHome returns $XDG_STATE_HOME when set to an absolute path, or
// $HOME/.local/state otherwise.
func XDGStateHome() string {
	return xdgBaseDir("XDG_STATE_HOME", filepath.Join(".local", "state"))
}

// XDGCacheHome returns $XDG_CACHE_HOME when set to an absolute path, or
// $HOME/.cache otherwise.
func XDGCacheHome() string {
	return xdgBaseDir("XDG_CACHE_HOME", ".cache")
}

// DataDir returns CloudVault's XDG data directory ($XDG_DATA_HOME/cloudvault).
func DataDir() string {
	if base := XDGDataHome(); base != "" {
		return filepath.Join(base, "cloudvault")
	}
	return filepath.Join(os.TempDir(), fmt.Sprintf("cloudvault-data-%d", os.Getuid()))
}

// CacheDir returns CloudVault's XDG cache directory ($XDG_CACHE_HOME/cloudvault).
func CacheDir() string {
	if base := XDGCacheHome(); base != "" {
		return filepath.Join(base, "cloudvault")
	}
	return filepath.Join(os.TempDir(), fmt.Sprintf("cloudvault-cache-%d", os.Getuid()))
}

// RuntimeDir returns $XDG_RUNTIME_DIR/cloudvault when $XDG_RUNTIME_DIR is an
// absolute existing directory owned by the current effective user (per XDG Base
// Directory Specification). Returns "" when unset or invalid.
func RuntimeDir() string {
	raw := strings.TrimSpace(os.Getenv("XDG_RUNTIME_DIR"))
	if raw == "" || !filepath.IsAbs(raw) {
		return ""
	}
	clean := filepath.Clean(raw)
	fi, err := os.Stat(clean)
	if err != nil || !fi.IsDir() {
		return ""
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok && int(st.Uid) != os.Geteuid() {
		return ""
	}
	return filepath.Join(clean, "cloudvault")
}

// ControlSocketPath returns the local Unix domain control socket path under
// $XDG_RUNTIME_DIR/cloudvault/control.sock, or "" if no valid runtime dir exists.
func ControlSocketPath() string {
	dir := RuntimeDir()
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, "control.sock")
}

// ManDir returns the man1 directory for user or system-wide installs.
func ManDir(systemWide bool) string {
	if systemWide {
		return "/usr/local/share/man/man1"
	}
	if base := XDGDataHome(); base != "" {
		return filepath.Join(base, "man", "man1")
	}
	return ""
}

// DesktopDir returns the Freedesktop applications directory for .desktop entries.
func DesktopDir(systemWide bool) string {
	if systemWide {
		return "/usr/local/share/applications"
	}
	if base := XDGDataHome(); base != "" {
		return filepath.Join(base, "applications")
	}
	return ""
}

// IconDir returns the hicolor scalable icon directory for app icons.
func IconDir(systemWide bool) string {
	if systemWide {
		return "/usr/local/share/icons/hicolor/scalable/apps"
	}
	if base := XDGDataHome(); base != "" {
		return filepath.Join(base, "icons", "hicolor", "scalable", "apps")
	}
	return ""
}

// CompletionPath returns the standard shell completion file path for bash, zsh, or fish.
func CompletionPath(shell string, systemWide bool) string {
	switch strings.ToLower(strings.TrimSpace(shell)) {
	case "bash":
		if systemWide {
			return "/usr/local/share/bash-completion/completions/cloudvault"
		}
		if base := XDGDataHome(); base != "" {
			return filepath.Join(base, "bash-completion", "completions", "cloudvault")
		}
	case "zsh":
		if systemWide {
			return "/usr/local/share/zsh/site-functions/_cloudvault"
		}
		if base := XDGDataHome(); base != "" {
			return filepath.Join(base, "zsh", "site-functions", "_cloudvault")
		}
	case "fish":
		if systemWide {
			return "/usr/local/share/fish/vendor_completions.d/cloudvault.fish"
		}
		if cfg := ConfigDir(); cfg != "" {
			return filepath.Join(cfg, "fish", "completions", "cloudvault.fish")
		}
	}
	return ""
}
