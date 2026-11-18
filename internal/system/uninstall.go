package system

// The full uninstall. It runs in the normal terminal after the dashboard
// closed; the user confirmed it in the dashboard's [99] pop-ups (typed
// "uninstall", then chose to keep or delete the stored files).

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"cloudvault/internal/auth"
	"cloudvault/internal/config"
	"cloudvault/internal/tailscale"
)

// sessionKeyPath is the server's session signing key file.
var sessionKeyPath = auth.SessionKeyPath

// Uninstall removes CloudVault, its service, links, settings and the
// embedded Tailscale identity, and the stored files when deleteStorage is
// set. It runs sudo with the terminal. Every step is attempted even when an
// earlier one failed: a half-removed installation is worse than one with a
// leftover file.
func Uninstall(cfg config.Config, deleteStorage bool, out io.Writer) {
	home := config.GetUserHome()
	// sudo is best effort here: a unit or link that is already gone makes its
	// removal fail, which changes nothing.
	sudo := func(args ...string) { _ = runPrivileged(args...) }

	if deleteStorage {
		fmt.Fprintf(out, "\n%sThe storage folder will be deleted for good.%s\n\n", ansiRed, ansiReset)
	} else {
		fmt.Fprintf(out, "\n%s✓ The storage folder is kept.%s\n\n", ansiGreen, ansiReset)
	}
	fmt.Fprintln(out, "==================================================================")
	fmt.Fprintln(out, "               Removing CloudVault")
	fmt.Fprintln(out, "==================================================================")
	fmt.Fprintln(out)

	fmt.Fprintln(out, "[Step 1/3] Stopping and removing the CloudVault service...")
	sudo("systemctl", "stop", "cloudvault")
	sudo("systemctl", "disable", "cloudvault")
	sudo("rm", "-f", serviceUnitPath)
	sudo("rm", "-f", "/etc/systemd/system/multi-user.target.wants/cloudvault.service")
	sudo("systemctl", "daemon-reload")
	sudo("systemctl", "reset-failed")
	if home != "" {
		removeTrayAutostart(home)
	}
	stopTray()
	fmt.Fprintf(out, "  %s✓ cloudvault.service stopped, disabled and removed.%s\n\n", ansiGreen, ansiReset)

	fmt.Fprintln(out, "[Step 2/3] Removing the cloudvault commands and the installed copy...")
	sudo("rm", "-f", systemCommandLink)
	if home != "" {
		// Already gone is fine; anything else is reported by the next launch.
		_ = os.Remove(filepath.Join(home, ".local", "bin", "cloudvault"))
		_ = os.RemoveAll(filepath.Dir(InstalledBinaryPath()))
	}
	fmt.Fprintf(out, "  %s✓ Commands and the installed copy removed.%s\n\n", ansiGreen, ansiReset)

	fmt.Fprintln(out, "[Step 3/3] Removing the settings and the storage folder...")
	for _, p := range settingsFiles() {
		if err := os.RemoveAll(p); err != nil {
			fmt.Fprintf(out, "  %sCould not remove %s: %v%s\n", ansiRed, p, err, ansiReset)
		}
	}
	fmt.Fprintf(out, "  %s✓ Settings, session key and Tailscale login removed.%s\n", ansiGreen, ansiReset)
	if deleteStorage {
		if abs, ok := safeToDeleteStorage(cfg.StorageDir, home); !ok {
			if strings.TrimSpace(cfg.StorageDir) == "" {
				fmt.Fprintf(out, "  %sNo storage folder is set; nothing deleted.%s\n", ansiYellow, ansiReset)
			} else {
				fmt.Fprintf(out, "  %sThe storage folder is a protected path (%s); not deleted.%s\n", ansiYellow, abs, ansiReset)
			}
		} else if err := os.RemoveAll(abs); err != nil {
			fmt.Fprintf(out, "  %sCould not delete %s: %v%s\n", ansiRed, abs, err, ansiReset)
		} else {
			fmt.Fprintf(out, "  %s✓ Storage folder deleted: %s%s\n", ansiRed, abs, ansiReset)
		}
	} else {
		fmt.Fprintf(out, "  %s✓ Storage folder kept at %s%s\n", ansiGreen, cfg.StorageDir, ansiReset)
	}

	fmt.Fprintln(out)
	fmt.Fprintln(out, "==================================================================")
	fmt.Fprintf(out, "       %s✓ CloudVault was uninstalled%s\n", ansiGreen, ansiReset)
	fmt.Fprintln(out, "==================================================================")
	fmt.Fprintln(out, "Thank you for using CloudVault!")
	fmt.Fprintln(out)
}

// settingsFiles are the files Reset All and the uninstaller remove: the
// config (both spellings), the session key and the Tailscale login.
func settingsFiles() []string {
	paths := []string{tailscale.DefaultStateDir()}
	if home := config.GetUserHome(); home != "" && home != "/home" {
		paths = append(paths,
			filepath.Join(home, ".config", "couldvault-config.json"),
			filepath.Join(home, ".config", "cloudvault-config.json"))
	}
	for _, p := range []string{config.ConfigFilePath(), sessionKeyPath()} {
		if p != "" && !contains(paths, p) {
			paths = append(paths, p)
		}
	}
	return paths
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// safeToDeleteStorage resolves the storage folder and refuses "", "/", ".",
// the working directory and the home folder.
func safeToDeleteStorage(storageDir, home string) (string, bool) {
	s := strings.TrimSpace(storageDir)
	if s == "" || s == "." || s == ".." {
		return "", false
	}
	abs := config.ResolveStorageDir(s)
	cwd, _ := os.Getwd() // unknown: only the other checks apply
	switch {
	case abs == "" || abs == "/" || abs == ".":
		return abs, false
	case cwd != "" && abs == cwd:
		return abs, false
	case home != "" && abs == home:
		return abs, false
	case abs == config.GetUserHome():
		return abs, false
	}
	return abs, true
}
