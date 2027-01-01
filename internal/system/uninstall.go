package system

// The full uninstall. It runs in the normal terminal after the dashboard
// closed; the user confirmed it in the dashboard's [99] pop-ups (typed
// "uninstall", then chose to keep or delete the stored files).

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"cloudvault/internal/config"
	"cloudvault/internal/release"
	"cloudvault/internal/termstyle"
	"cloudvault/internal/tray"
)

// Uninstall removes CloudVault, its service, links, settings and any extra
// state paths (such as session key and embedded Tailscale identity), plus the
// storage folder that the user has agreed to delete, "" for none. Every step is
// attempted even when an earlier one failed: a half-removed installation is worse
// than a leftover file. But a service that cannot be removed keeps all of it.
func Uninstall(cfg config.Config, deleteFolder string, extraPaths []string, out io.Writer) {
	err := Service{Wait: true}.withRights(func(run func(...string) error) error {
		if err := run("true"); err != nil && (fileExists(serviceUnitPath) || fileExists(systemCommandLink)) {
			return err
		}
		if systemService() { // it would run on, or try to, without its program and settings
			if err := removeSystemService(run); err != nil {
				return err
			}
		}
		if deleteFolder != "" {
			cfg.StorageDir = deleteFolder // whatever the settings say by now
		}
		uninstall(cfg, deleteFolder != "", extraPaths, run, out)
		return nil
	})
	if err != nil {
		fmt.Fprintln(out, termstyle.Paint(out, termstyle.Red, fmt.Sprintf("Nothing was removed: %v", err)))
	}
}

func uninstall(cfg config.Config, deleteStorage bool, extraPaths []string, run func(...string) error, out io.Writer) {
	home := config.GetUserHome()
	// sudo is best effort here: a unit or link that is already gone makes its
	// removal fail, which changes nothing.
	sudo := func(args ...string) { _ = run(args...) }
	paint := func(code, text string) string { return termstyle.Paint(out, code, text) }

	if deleteStorage && CheckStorageFolder(cfg) != nil {
		fmt.Fprintf(out, "\n%s\n", paint(termstyle.Yellow, "The storage directory or the trash was not found in its expected state, so no files are deleted. If a disk is not mounted, its files are not affected."))
		deleteStorage = false
	}
	if deleteStorage {
		fmt.Fprintf(out, "\n%s\n\n", paint(termstyle.Red, "The storage directory will be permanently deleted."))
	} else {
		fmt.Fprintf(out, "\n%s\n\n", paint(termstyle.Green, "✓ The storage directory is kept."))
	}
	fmt.Fprintln(out, "==================================================================")
	fmt.Fprintln(out, "               Uninstalling CloudVault")
	fmt.Fprintln(out, "==================================================================")
	fmt.Fprintln(out)

	fmt.Fprintln(out, "[Step 1/3] Removing the systemd service and the tray icon...")
	removeUserService()
	if home != "" {
		removeTrayAutostart(home)
	}
	stopTray()
	fmt.Fprintf(out, "  %s\n\n", paint(termstyle.Green, "✓ cloudvault.service stopped, disabled and removed."))

	fmt.Fprintln(out, "[Step 2/3] Removing the cloudvault command, the man page, the desktop entry and the binary...")
	if othersService() == nil { // else they belong to the CloudVault of another account
		sudo("rm", "-f", systemCommandLink, awakePath)
		RemoveSystemAssets(run)
	}
	if _, err := firewallBlock(ListenPort(cfg.ListenAddr), run); err != nil {
		fmt.Fprintf(out, "  %s\n", paint(termstyle.Yellow, fmt.Sprintf("The firewall may still allow the port: %v", err)))
	}
	if len(readOpened()) == 0 { // the note stays with the rules, also after a reset
		_ = os.Remove(openedPath())
	}
	RemoveUserAssets()
	_ = release.RemoveWeb(context.Background())
	_, _ = syscall.Rmdir(release.WebDir("")), syscall.Rmdir(config.DataDir()) // unless something of the user is in them
	if home != "" {
		// Already gone is fine; anything else is reported by the next launch.
		_ = os.Remove(filepath.Join(home, ".local", "bin", "cloudvault"))
		_ = os.RemoveAll(filepath.Dir(InstalledBinaryPath()))
	}
	fmt.Fprintf(out, "  %s\n\n", paint(termstyle.Green, "✓ Command, man page, desktop entry and binary removed."))

	fmt.Fprintln(out, "[Step 3/3] Removing the configuration and the storage directory...")
	for _, p := range settingsFiles(extraPaths...) {
		if err := os.RemoveAll(p); err != nil {
			fmt.Fprintf(out, "  %s\n", paint(termstyle.Red, fmt.Sprintf("Could not remove %s: %v", p, err)))
		}
	}
	fmt.Fprintf(out, "  %s\n", paint(termstyle.Green, "✓ Configuration, session key and Tailscale identity removed."))
	if deleteStorage {
		if abs, ok := safeToDeleteStorage(cfg.StorageDir, home); !ok {
			if strings.TrimSpace(cfg.StorageDir) == "" {
				fmt.Fprintf(out, "  %s\n", paint(termstyle.Yellow, "No storage directory is set; nothing deleted."))
			} else {
				fmt.Fprintf(out, "  %s\n", paint(termstyle.Yellow, fmt.Sprintf("The storage directory is a protected path (%s); not deleted.", abs)))
			}
		} else {
			deleteStorageFolder(abs, run, out)
		}
	} else {
		fmt.Fprintf(out, "  %s\n", paint(termstyle.Green, "✓ Storage directory kept at "+cfg.StorageDir))
	}

	fmt.Fprintln(out)
	fmt.Fprintln(out, "==================================================================")
	fmt.Fprintf(out, "       %s\n", paint(termstyle.Green, "✓ CloudVault was uninstalled"))
	fmt.Fprintln(out, "==================================================================")
	fmt.Fprintln(out, "FFmpeg and Poppler are not removed, because other programs may use them.")
	fmt.Fprintln(out, "Thank you for using CloudVault!")
	fmt.Fprintln(out)
}

// deleteStorageFolder deletes folder, and says what is so then. In a folder of root the user
// can empty their own, and only root can remove it.
func deleteStorageFolder(folder string, run func(...string) error, out io.Writer) {
	err, said := os.RemoveAll(folder), "Could not delete %s: %v"
	if left, lerr := os.ReadDir(folder); err != nil && lerr == nil && len(left) == 0 {
		err, said = run("rmdir", folder), "The stored files are deleted. The empty directory could not be removed: %s (%v)"
	}
	if err != nil {
		said = fmt.Sprintf(said, folder, err)
	} else {
		said = "✓ Storage directory deleted: " + folder
	}
	fmt.Fprintf(out, "  %s\n", termstyle.Paint(out, termstyle.Red, said))
}

// RemoveSettingsFiles deletes CloudVault's config files, transient resume
// markers, and caller-provided state paths (session key, Tailscale state dir).
// Shared by offline Settings.ResetAll and the running server's OnReset hook.
func RemoveSettingsFiles(extra ...string) error {
	var errs []error
	for _, p := range settingsFiles(extra...) {
		if err := os.RemoveAll(p); err != nil && !os.IsNotExist(err) {
			errs = append(errs, fmt.Errorf("could not delete %s: %w", p, err))
		}
	}
	return errors.Join(errs...)
}

// settingsFiles returns the config file paths (both spellings, honoring
// $XDG_CONFIG_HOME as well as legacy ~/.config), resume markers, and
// caller-provided state paths (session key, Tailscale state dir) for Reset Configuration
// and Uninstall.
func settingsFiles(extra ...string) []string {
	var paths []string
	add := func(p string) {
		if p != "" && !contains(paths, p) {
			paths = append(paths, p)
		}
	}
	if cfgDir := config.ConfigDir(); cfgDir != "" {
		add(filepath.Join(cfgDir, "couldvault-config.json"))
		add(filepath.Join(cfgDir, "cloudvault-config.json"))
	}
	if home := config.GetUserHome(); home != "" && home != "/home" {
		add(filepath.Join(home, ".config", "couldvault-config.json"))
		add(filepath.Join(home, ".config", "cloudvault-config.json"))
	}
	add(config.ConfigFilePath())
	add(resumeMarkerPath())
	add(legacyResumeMarkerPath())
	add(config.ServedFoldersPath())
	add(release.FoundPath())
	add(tray.ToldPath())
	add(config.LoggedOutPath())
	for _, p := range extra {
		add(p)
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

var protectedSystemDirs = map[string]bool{
	"/": true, "/bin": true, "/boot": true, "/dev": true, "/etc": true,
	"/home": true, "/lib": true, "/lib64": true, "/media": true, "/mnt": true,
	"/opt": true, "/proc": true, "/root": true, "/run": true, "/sbin": true,
	"/srv": true, "/sys": true, "/tmp": true, "/usr": true, "/var": true,
}

// safeToDeleteStorage resolves the storage folder (including symlinks) and
// refuses "", "/", ".", OS/system directories, cwd, home, and sensitive user dirs.
func safeToDeleteStorage(storageDir, home string) (string, bool) {
	s := strings.TrimSpace(storageDir)
	if s == "" || s == "." || s == ".." {
		return "", false
	}
	abs := resolveCanonicalPath(config.ResolveStorageDir(s))
	if abs == "" || abs == "." || protectedSystemDirs[abs] {
		return abs, false
	}
	if cwd, err := os.Getwd(); err == nil && cwd != "" && abs == filepath.Clean(cwd) {
		return abs, false
	}
	if isProtectedUserDir(abs, home) || isProtectedUserDir(abs, config.GetUserHome()) {
		return abs, false
	}
	return abs, true
}

func resolveCanonicalPath(p string) string {
	clean := filepath.Clean(p)
	if resolved, err := filepath.EvalSymlinks(clean); err == nil {
		return filepath.Clean(resolved)
	}
	if parent := filepath.Dir(clean); parent != clean { // it is not there yet
		return filepath.Join(resolveCanonicalPath(parent), filepath.Base(clean))
	}
	return clean
}

func isProtectedUserDir(abs, home string) bool {
	if home == "" {
		return false
	}
	ch := resolveCanonicalPath(home)
	if abs == ch {
		return true
	}
	for _, sub := range []string{".config", ".local", ".ssh", "Documents", "Desktop", "Downloads"} {
		if abs == filepath.Join(ch, sub) {
			return true
		}
	}
	return false
}
