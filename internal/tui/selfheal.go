package tui

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// The service must never depend on where the project or a download lives.
// It runs a fixed installed copy (installedBinaryPath); every dashboard
// launch (and [1] Start) checks the installation and repairs it:
//
//   - the installed copy is updated when a newer build is launched;
//   - a service unit whose ExecStart is not the installed copy (moved or
//     deleted folder) is rewritten, and a failed/start-limit state cleared;
//   - broken `cloudvault` command links and the tray's autostart entry are
//     pointed at the installed copy;
//   - after Ctrl+Q (stop & exit) the service and tray are started again.
//
// Nothing here disables the service: startup at boot is left as it was.

// serviceUnitPath and systemCommandLink are variables so tests can use files
// in their temp home.
var (
	serviceUnitPath   = "/etc/systemd/system/cloudvault.service"
	systemCommandLink = "/usr/local/bin/cloudvault"
)

// runPrivileged runs a command with sudo in the terminal (a variable so tests
// can record the commands instead of running them).
var runPrivileged = func(args ...string) error {
	cmd := exec.Command("sudo", args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd.Run()
}

var runPrivilegedOutput = func(args ...string) (string, error) {
	cmd := exec.Command("sudo", args...)
	cmd.Stdin, cmd.Stderr = os.Stdin, os.Stderr
	out, err := cmd.Output()
	return string(out), err
}

// systemctlQuery runs an unprivileged `systemctl <verb> cloudvault` check
// (is-active, is-failed, is-enabled); a variable for tests.
var systemctlQuery = func(verb string) bool {
	return exec.Command("systemctl", verb, "--quiet", "cloudvault").Run() == nil
}

// installedBinaryPath is the copy the service and the tray run.
func installedBinaryPath() string {
	return filepath.Join(getUserHome(), ".local", "lib", "cloudvault", "cloudvault")
}

// currentExecutable is this program's resolved path.
func currentExecutable() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		return real
	}
	return exe
}

// syncInstalledBinary copies src to the installed location when the copy is
// missing, or differs and src is newer (an older build never replaces a
// newer installed one). It returns whether the installed copy changed.
func syncInstalledBinary(src string) (bool, error) {
	dst := installedBinaryPath()
	if src == "" || src == dst {
		return false, nil
	}
	srcInfo, err := os.Stat(src)
	if err != nil {
		return false, err
	}
	if dstInfo, err := os.Stat(dst); err == nil {
		if same, _ := sameFileContent(src, dst); same {
			return false, nil
		}
		if !srcInfo.ModTime().After(dstInfo.ModTime()) {
			return false, nil
		}
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
		return false, err
	}
	if err := copyBinary(src, dst); err != nil {
		return false, fmt.Errorf("could not install %s: %w", dst, err)
	}
	// Keep the build's time so "is the launched build newer?" stays meaningful.
	_ = os.Chtimes(dst, srcInfo.ModTime(), srcInfo.ModTime())
	return true, nil
}

func hashFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func copyBinary(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dst + ".tmp"
	_ = os.Remove(tmp)
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, dst)
}

func sameFileContent(a, b string) (bool, error) {
	ai, err := os.Stat(a)
	if err != nil {
		return false, err
	}
	bi, err := os.Stat(b)
	if err != nil {
		return false, err
	}
	if ai.Size() != bi.Size() {
		return false, nil
	}
	ha, err := hashFile(a)
	if err != nil {
		return false, err
	}
	hb, err := hashFile(b)
	if err != nil {
		return false, err
	}
	return ha == hb, nil
}

// unitExecStart returns the program path of a unit's ExecStart line.
func unitExecStart(unit string) string {
	for _, line := range strings.Split(unit, "\n") {
		line = strings.TrimSpace(line)
		if v, ok := strings.CutPrefix(line, "ExecStart="); ok {
			v = strings.TrimLeft(v, "-@:+!")
			if f := strings.Fields(v); len(f) > 0 {
				return strings.Trim(f[0], `"`)
			}
		}
	}
	return ""
}

// resumeMarkerPath is written by Ctrl+Q; the next launch starts the
// service and tray again and removes it.
func resumeMarkerPath() string {
	return filepath.Join(filepath.Dir(configFilePath()), "cloudvault-resume-on-launch")
}

// repairInstallation checks and fixes everything the service depends on.
// It prints what it changes and returns the problems it could not fix.
func repairInstallation(cfg *Config, out io.Writer) []error {
	var problems []error
	installed := installedBinaryPath()

	updated, err := syncInstalledBinary(currentExecutable())
	if err != nil {
		problems = append(problems, err)
	} else if updated {
		fmt.Fprintf(out, "%s✓ Installed this version of CloudVault to %s%s\n", colNeonGreen, installed, ansiReset)
	}
	if _, err := os.Stat(installed); err != nil {
		// Nothing usable to point the service at; leave it alone.
		return append(problems, fmt.Errorf("no installed copy at %s", installed))
	}

	// The service unit must run the installed copy. A unit that belongs to
	// another home (or user) is someone else's installation: leave it alone.
	unit, unitErr := os.ReadFile(serviceUnitPath)
	ours := unitErr == nil && unitBelongsToHome(string(unit), getUserHome())
	if ours {
		if exec := unitExecStart(string(unit)); exec != installed {
			reason := "an old location"
			if _, err := os.Stat(exec); err != nil {
				reason = "a missing file"
			}
			fmt.Fprintf(out, "%sThe CloudVault service points at %s (%s): %s%s\n", colYellow, exec, reason, ansiReset, "updating it")
			if err := createAndInstallSystemdUnit(cfg, out); err != nil {
				problems = append(problems, fmt.Errorf("could not update the service: %w", err))
			} else {
				fmt.Fprintf(out, "%s✓ The service now runs %s%s\n", colNeonGreen, installed, ansiReset)
			}
		}

		// A service that failed to start (e.g. start-limit-hit) refuses new
		// starts until its failed state is cleared.
		if systemctlQuery("is-failed") {
			if err := runPrivileged("systemctl", "reset-failed", "cloudvault"); err != nil {
				problems = append(problems, fmt.Errorf("could not clear the service's failed state: %w", err))
			} else {
				fmt.Fprintf(out, "%s✓ Cleared the service's failed state%s\n", colNeonGreen, ansiReset)
			}
		}
	}

	// `cloudvault` command links: re-point only broken ones (a working link
	// to a newer build is how updates get installed).
	for _, link := range []string{systemCommandLink, filepath.Join(getUserHome(), ".local", "bin", "cloudvault")} {
		fi, err := os.Lstat(link)
		if err != nil || fi.Mode()&os.ModeSymlink == 0 {
			continue
		}
		if _, err := os.Stat(link); err == nil {
			continue // link works
		}
		if err := relink(link, installed); err != nil {
			problems = append(problems, fmt.Errorf("could not fix %s: %w", link, err))
		} else {
			fmt.Fprintf(out, "%s✓ Fixed the broken command link %s%s\n", colNeonGreen, link, ansiReset)
		}
	}

	// The tray's login entry must start the installed copy.
	if entry, err := os.ReadFile(trayAutostartPath(getUserHome())); err == nil {
		if !bytes.Contains(entry, []byte("Exec="+desktopExecQuote(installed)+" --tray")) {
			if err := installTrayAutostart(getUserHome(), installed, -1, -1); err != nil {
				problems = append(problems, fmt.Errorf("could not update the tray's login entry: %w", err))
			} else {
				fmt.Fprintf(out, "%s✓ Updated the tray's login entry%s\n", colNeonGreen, ansiReset)
			}
		}
	}

	// A new version only runs after a restart, and only a service that runs
	// this installed copy is restarted (another user's, or another home's,
	// service is left alone).
	if updated && serviceRunsBinary(installed) && systemctlQuery("is-active") {
		fmt.Fprintln(out, "Restarting the service to run the new version…")
		if err := runPrivileged("systemctl", "restart", "cloudvault"); err != nil {
			problems = append(problems, fmt.Errorf("could not restart the service: %w", err))
		}
	}
	return problems
}

// unitBelongsToHome reports whether a service unit was installed for home:
// its Environment=HOME= (written by createAndInstallSystemdUnit) must match
// when present.
func unitBelongsToHome(unit, home string) bool {
	for _, line := range strings.Split(unit, "\n") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), "Environment=HOME="); ok {
			return filepath.Clean(strings.Trim(v, `"`)) == filepath.Clean(home)
		}
	}
	return true
}

// serviceRunsBinary reports whether the installed service unit starts path.
func serviceRunsBinary(path string) bool {
	data, err := os.ReadFile(serviceUnitPath)
	return err == nil && unitExecStart(string(data)) == path
}

func relink(link, target string) error {
	tmp := link + ".tmp"
	if err := os.Symlink(target, tmp); err == nil {
		if err := os.Rename(tmp, link); err == nil {
			return nil
		}
		_ = os.Remove(tmp)
	}
	return runPrivileged("ln", "-sfn", target, link)
}

// launchChecks runs when the dashboard starts: repair, then restore what
// Ctrl+Q stopped, then make sure the tray is running.
func launchChecks(cfg *Config, out io.Writer) {
	problems := repairInstallation(cfg, out)

	if _, err := os.Stat(resumeMarkerPath()); err == nil {
		if systemctlQuery("is-active") {
			_ = os.Remove(resumeMarkerPath())
		} else {
			fmt.Fprintln(out, "Starting the CloudVault service again (it was stopped with Ctrl+Q)…")
			if err := startServiceVerified(cfg); err != nil {
				problems = append(problems, err)
			} else {
				fmt.Fprintf(out, "%s✓ CloudVault is running again%s\n", colNeonGreen, ansiReset)
				_ = os.Remove(resumeMarkerPath())
			}
		}
	}

	if hasGraphicalSession() {
		startTrayNow(installedOrCurrent()) // exits at once if a tray is already running
	}

	if len(problems) > 0 {
		for _, p := range problems {
			fmt.Fprintf(out, "%s✗ %v%s\n", colRed, p, ansiReset)
		}
		fmt.Fprintln(out, "The dashboard opens anyway; check the items above.")
		time.Sleep(3 * time.Second)
	}
}

// installedOrCurrent prefers the installed copy and falls back to this program.
func installedOrCurrent() string {
	if _, err := os.Stat(installedBinaryPath()); err == nil {
		return installedBinaryPath()
	}
	return currentExecutable()
}

var errServiceNotStarted = errors.New("the CloudVault service did not start; see `journalctl -u cloudvault -n 30`")

// startServiceVerified starts the service and confirms it is running (and
// answering), instead of assuming success.
func startServiceVerified(cfg *Config) error {
	if err := runPrivileged("systemctl", "start", "cloudvault"); err != nil {
		return fmt.Errorf("systemctl start failed: %w", err)
	}
	for i := 0; i < 20; i++ {
		time.Sleep(500 * time.Millisecond)
		if ok, _ := checkCloudVaultStatus(cfg.ListenAddr); ok {
			return nil
		}
		if systemctlQuery("is-failed") {
			break
		}
	}
	return errServiceNotStarted
}
