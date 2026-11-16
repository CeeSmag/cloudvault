package system

// The full uninstall. It runs in the normal terminal after the dashboard
// closed; the user confirmed it in the dashboard's [99] pop-ups (typed
// "uninstall", then chose to keep or delete the stored files).

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"cloudvault/internal/auth"
	"cloudvault/internal/config"
	"cloudvault/internal/tailscale"
)

// lookPath finds a program (a variable so tests decide what is installed).
var lookPath = exec.LookPath

// sessionKeyPath is the server's session signing key file.
var sessionKeyPath = auth.SessionKeyPath

// Uninstall removes CloudVault, its service, links, settings and Tailscale
// state, and the stored files when deleteStorage is set. It may ask on in
// (whether to remove the Tailscale package) and runs sudo with the terminal.
// Every step is attempted even when an earlier one failed: a half-removed
// installation is worse than one with a leftover file.
func Uninstall(cfg config.Config, deleteStorage bool, in io.Reader, out io.Writer) {
	reader := bufio.NewReader(in)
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

	fmt.Fprintln(out, "[Step 1/6] Stopping and removing the CloudVault service...")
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

	fmt.Fprintln(out, "[Step 2/6] Resetting Tailscale Serve and disconnecting the node...")
	if _, err := lookPath("tailscale"); err == nil {
		sudo("tailscale", "serve", "reset")
		sudo("tailscale", "down")
		fmt.Fprintf(out, "  %s✓ Tailscale Serve reset and the node disconnected.%s\n\n", ansiGreen, ansiReset)
	} else {
		fmt.Fprintln(out, "  Tailscale command not found (skipped).")
		fmt.Fprintln(out)
	}

	fmt.Fprintln(out, "[Step 3/6] Stopping and disabling tailscaled.service...")
	sudo("systemctl", "stop", "tailscaled")
	sudo("systemctl", "disable", "tailscaled")
	fmt.Fprintf(out, "  %s✓ tailscaled.service stopped and disabled.%s\n\n", ansiGreen, ansiReset)

	fmt.Fprintln(out, "[Step 4/6] Tailscale package...")
	uninstallTailscalePackage(reader, out, sudo)

	fmt.Fprintln(out, "[Step 5/6] Removing the cloudvault commands and the installed copy...")
	sudo("rm", "-f", systemCommandLink)
	if home != "" {
		// Already gone is fine; anything else is reported by the next launch.
		_ = os.Remove(filepath.Join(home, ".local", "bin", "cloudvault"))
		_ = os.RemoveAll(filepath.Dir(InstalledBinaryPath()))
	}
	fmt.Fprintf(out, "  %s✓ Commands and the installed copy removed.%s\n\n", ansiGreen, ansiReset)

	fmt.Fprintln(out, "[Step 6/6] Removing the settings and the storage folder...")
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

// uninstallTailscalePackage offers to remove the tailscale package when
// pacman installed it.
func uninstallTailscalePackage(reader *bufio.Reader, out io.Writer, sudo func(...string)) {
	if _, err := lookPath("pacman"); err != nil {
		fmt.Fprintln(out, "  pacman not found (skipped).")
		fmt.Fprintln(out)
		return
	}
	if !packageInstalled("tailscale") {
		fmt.Fprintln(out, "  Tailscale is not installed with pacman (skipped).")
		fmt.Fprintln(out)
		return
	}
	fmt.Fprintln(out, "Do you also want to uninstall the Tailscale package and remove all")
	fmt.Fprintln(out, "Tailscale state (/var/lib/tailscale)? If you use Tailscale for anything")
	fmt.Fprintln(out, "else, press Enter to keep it.")
	fmt.Fprint(out, "Uninstall the Tailscale package? [y/N]: ")
	answer, _ := reader.ReadString('\n') // no answer (EOF) keeps the package
	if strings.ToLower(strings.TrimSpace(answer)) != "y" {
		fmt.Fprintf(out, "  %s✓ The Tailscale package is kept.%s\n\n", ansiGreen, ansiReset)
		return
	}
	if runPrivileged("pacman", "-Rns", "--noconfirm", "tailscale") != nil {
		sudo("pacman", "-R", "--noconfirm", "tailscale")
	}
	sudo("rm", "-rf", "/var/lib/tailscale")
	fmt.Fprintf(out, "  %s✓ Tailscale uninstalled and /var/lib/tailscale removed.%s\n\n", ansiGreen, ansiReset)
}

// packageInstalled asks pacman whether a package is installed (a variable so
// tests never run pacman).
var packageInstalled = func(name string) bool {
	return exec.Command("pacman", "-Qi", name).Run() == nil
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
