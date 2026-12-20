package system

// The service must never depend on where the project or a download lives.
// It runs a fixed installed copy (InstalledBinaryPath); every dashboard
// launch (and Start the Server) checks the installation and repairs it:
//
//   - the installed copy is updated when a newer build is launched;
//   - a service unit whose ExecStart is not the installed copy (moved or
//     deleted folder) is rewritten, and a failed/start-limit state cleared;
//   - broken `cloudvault` command links and the tray's autostart entry are
//     pointed at the installed copy;
//   - after Ctrl+Q (stop and exit) the service and tray are started again.
//
// Nothing here disables the service: startup at boot is left as it was.

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"cloudvault/internal/config"
	"cloudvault/internal/tray"
)

// Paths of the system files the installer writes (variables so tests use
// files in their temporary home; TestMain sets them).
var (
	serviceUnitPath   = "/etc/systemd/system/cloudvault.service"
	systemCommandLink = "/usr/local/bin/cloudvault"
)

// Tray hooks (variables so tests never start, stop or install a real tray).
var (
	hasGraphicalSession  = tray.HasGraphicalSession
	startTrayNow         = tray.StartTrayNow
	stopTray             = tray.StopTrayProcesses
	installTrayAutostart = tray.InstallAutostart
	removeTrayAutostart  = tray.RemoveAutostart
	trayAutostartPath    = tray.AutostartPath
)

// Terminal colours for what the launch checks print before the dashboard opens.
const (
	ansiReset  = "\033[0m"
	ansiGreen  = "\033[38;2;46;204;113m"
	ansiYellow = "\033[38;2;241;196;15m"
	ansiRed    = "\033[38;2;231;76;60m"
)

// InstalledBinaryPath is the copy the service and the tray run.
func InstalledBinaryPath() string {
	return filepath.Join(config.GetUserHome(), ".local", "lib", "cloudvault", "cloudvault")
}

// CurrentExecutable is this program's resolved path ("" when unknown).
func CurrentExecutable() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		return real
	}
	return exe
}

// installedOrCurrent prefers the installed copy and falls back to this program.
func installedOrCurrent() string {
	if _, err := os.Stat(InstalledBinaryPath()); err == nil {
		return InstalledBinaryPath()
	}
	return CurrentExecutable()
}

// SameFileContent reports whether two files hold the same bytes.
func SameFileContent(a, b string) (bool, error) {
	ai, err := os.Stat(a)
	if err != nil {
		return false, fmt.Errorf("reading %s: %w", a, err)
	}
	bi, err := os.Stat(b)
	if err != nil {
		return false, fmt.Errorf("reading %s: %w", b, err)
	}
	if ai.Size() != bi.Size() {
		return false, nil
	}
	fa, err := os.Open(a)
	if err != nil {
		return false, fmt.Errorf("opening %s: %w", a, err)
	}
	defer fa.Close()
	fb, err := os.Open(b)
	if err != nil {
		return false, fmt.Errorf("opening %s: %w", b, err)
	}
	defer fb.Close()
	const chunk = 64 << 10
	ba, bb := make([]byte, chunk), make([]byte, chunk)
	for {
		na, ea := io.ReadFull(fa, ba)
		nb, eb := io.ReadFull(fb, bb)
		if !bytes.Equal(ba[:na], bb[:nb]) {
			return false, nil
		}
		if ea == io.EOF || ea == io.ErrUnexpectedEOF {
			return true, nil
		}
		if ea != nil {
			return false, fmt.Errorf("reading %s: %w", a, ea)
		}
		if eb != nil {
			return false, fmt.Errorf("reading %s: %w", b, eb)
		}
	}
}

// CopyBinary copies src to dst through a private temporary file, fsync, atomic
// rename, and parent directory fsync, so a running copy is never seen half written.
func CopyBinary(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return fmt.Errorf("opening %s: %w", src, err)
	}
	defer in.Close()

	dir := filepath.Dir(dst)
	out, err := os.CreateTemp(dir, "."+filepath.Base(dst)+".tmp-*")
	if err != nil {
		return fmt.Errorf("creating temp file in %s: %w", dir, err)
	}
	tmp := out.Name()
	cleanup := func() {
		_ = out.Close()    // best-effort cleanup on copy error
		_ = os.Remove(tmp) // remove partial temp binary
	}
	if err := out.Chmod(0o755); err != nil {
		cleanup()
		return fmt.Errorf("chmod %s: %w", tmp, err)
	}
	if _, err := io.Copy(out, in); err != nil {
		cleanup()
		return fmt.Errorf("copying to %s: %w", tmp, err)
	}
	if err := out.Sync(); err != nil {
		cleanup()
		return fmt.Errorf("syncing %s: %w", tmp, err)
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(tmp) // remove unclosed temp binary
		return fmt.Errorf("writing %s: %w", tmp, err)
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp) // rename failed; remove temp binary
		return fmt.Errorf("installing %s: %w", dst, err)
	}
	// Best effort: ensure the directory entry rename is durable.
	_ = config.SyncDir(dir)
	return nil
}

// SyncInstalledBinary copies src to the installed location when the copy is
// missing, or differs and src is newer (an older build never replaces a newer
// installed one). It returns whether the installed copy changed.
func SyncInstalledBinary(src string) (bool, error) {
	dst := InstalledBinaryPath()
	if src == "" || src == dst {
		return false, nil
	}
	srcInfo, err := os.Stat(src)
	if err != nil {
		return false, fmt.Errorf("reading %s: %w", src, err)
	}
	if dstInfo, err := os.Stat(dst); err == nil {
		if same, _ := SameFileContent(src, dst); same { // unreadable counts as different
			return false, nil
		}
		if !srcInfo.ModTime().After(dstInfo.ModTime()) {
			return false, nil
		}
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return false, fmt.Errorf("creating %s: %w", filepath.Dir(dst), err)
	}
	if err := CopyBinary(src, dst); err != nil {
		return false, fmt.Errorf("could not install %s: %w", dst, err)
	}
	// Keep the build's time so "is the launched build newer?" stays meaningful;
	// a copy with a fresh time still runs, it is only replaced less eagerly.
	_ = os.Chtimes(dst, srcInfo.ModTime(), srcInfo.ModTime())
	return true, nil
}

// UnitExecStart returns the program path of a unit's ExecStart line.
func UnitExecStart(unit string) string {
	for _, line := range strings.Split(unit, "\n") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), "ExecStart="); ok {
			if f := strings.Fields(strings.TrimLeft(v, "-@:+!")); len(f) > 0 {
				return strings.Trim(f[0], `"`)
			}
		}
	}
	return ""
}

// UnitNeedsUpgrade reports whether a CloudVault systemd unit uses legacy
// Type=simple and should be upgraded to Type=notify with systemd hardening.
func UnitNeedsUpgrade(unit string) bool {
	return strings.Contains(unit, "\nType=simple\n")
}

// UnitBelongsToHome reports whether a service unit was installed for home: its
// Environment=HOME= must match when present.
func UnitBelongsToHome(unit, home string) bool {
	for _, line := range strings.Split(unit, "\n") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), "Environment=HOME="); ok {
			return filepath.Clean(strings.Trim(v, `"`)) == filepath.Clean(home)
		}
	}
	return true
}

// relink points the symlink link at target, with sudo when the link is in a
// system folder.
func relink(run func(...string) error, link, target string) error {
	tmp := link + ".tmp"
	if err := os.Symlink(target, tmp); err == nil {
		if err := os.Rename(tmp, link); err == nil {
			return nil
		}
		_ = os.Remove(tmp) // the sudo fallback below replaces the link instead
	}
	if err := run("ln", "-sfn", target, link); err != nil {
		return fmt.Errorf("relinking %s: %w", link, err)
	}
	return nil
}

// serviceRunsBinary reports whether the installed service unit starts path.
func serviceRunsBinary(path string) bool {
	data, err := os.ReadFile(serviceUnitPath)
	return err == nil && UnitExecStart(string(data)) == path
}

// resumeMarkerPath is written by Ctrl+Q (stop and exit) in $XDG_STATE_HOME/cloudvault;
// the next launch starts the service and tray again and removes it.
func resumeMarkerPath() string {
	return filepath.Join(config.StateDir(), "resume-on-launch")
}

// legacyResumeMarkerPath is the pre-XDG-state location in ~/.config, checked on
// launch so upgrades from older versions still resume seamlessly.
func legacyResumeMarkerPath() string {
	return filepath.Join(filepath.Dir(config.ConfigFilePath()), "cloudvault-resume-on-launch")
}

func hasResumeMarker() bool {
	if _, err := os.Stat(resumeMarkerPath()); err == nil {
		return true
	}
	if _, err := os.Stat(legacyResumeMarkerPath()); err == nil {
		return true
	}
	return false
}

func clearResumeMarker() {
	// Best effort: removing whichever marker(s) exist; a leftover only retries the check.
	_ = os.Remove(resumeMarkerPath())
	_ = os.Remove(legacyResumeMarkerPath())
}

// repairInstallation checks and fixes everything the service depends on. It
// writes what it changes to out and returns the problems it could not fix.
// run runs a privileged command (interactive before the dashboard opens,
// non-interactive inside it).
func repairInstallation(cfg config.Config, run func(...string) error, out io.Writer) []error {
	var problems []error
	installed := InstalledBinaryPath()
	home := config.GetUserHome()

	updated, err := SyncInstalledBinary(CurrentExecutable())
	if err != nil {
		problems = append(problems, err)
	} else if updated {
		fmt.Fprintf(out, "%s✓ Installed this version of CloudVault to %s%s\n", ansiGreen, installed, ansiReset)
	}
	if _, err := os.Stat(installed); err != nil {
		// Nothing usable to point the service at; leave it alone.
		return append(problems, fmt.Errorf("no installed copy at %s", installed))
	}

	// The service unit must run the installed copy and be world-readable (0644).
	// A unit that belongs to another home (or user) is someone else's installation: leave it alone.
	unit, unitErr := os.ReadFile(serviceUnitPath)
	if errors.Is(unitErr, os.ErrPermission) {
		// Restore 0644 read permissions first without overwriting the unit, so
		// UnitBelongsToHome can still verify ownership before any rewrite.
		fmt.Fprintf(out, "%sThe CloudVault service unit is unreadable (permissions): restoring 0644 permissions%s\n", ansiYellow, ansiReset)
		if err := run("chmod", "0644", serviceUnitPath); err != nil {
			problems = append(problems, fmt.Errorf("could not repair the service permissions: %w", err))
		} else {
			unit, unitErr = os.ReadFile(serviceUnitPath)
		}
	}
	if unitErr == nil && UnitBelongsToHome(string(unit), home) {
		exe := UnitExecStart(string(unit))
		if exe != installed || UnitNeedsUpgrade(string(unit)) {
			if exe != installed {
				reason := "an old location"
				if _, err := os.Stat(exe); err != nil {
					reason = "a missing file"
				}
				fmt.Fprintf(out, "%sThe CloudVault service points at %s (%s): updating it%s\n", ansiYellow, exe, reason, ansiReset)
			} else {
				fmt.Fprintf(out, "%sUpdating the CloudVault systemd service unit (Type=notify & hardening)...%s\n", ansiYellow, ansiReset)
			}
			if err := installUnit(cfg, run, out); err != nil {
				problems = append(problems, fmt.Errorf("could not update the service: %w", err))
			} else {
				fmt.Fprintf(out, "%s✓ The service now runs %s%s\n", ansiGreen, installed, ansiReset)
			}
		}
		// A service that failed to start (e.g. start-limit-hit) refuses new
		// starts until its failed state is cleared.
		if systemctlQuery("is-failed") {
			if err := run("systemctl", "reset-failed", "cloudvault"); err != nil {
				problems = append(problems, fmt.Errorf("could not clear the service's failed state: %w", err))
			} else {
				fmt.Fprintf(out, "%s✓ Cleared the service's failed state%s\n", ansiGreen, ansiReset)
			}
		}
	}

	// `cloudvault` command links: re-point only broken ones (a working link to
	// a newer build is how updates get installed).
	for _, link := range []string{systemCommandLink, filepath.Join(home, ".local", "bin", "cloudvault")} {
		fi, err := os.Lstat(link)
		if err != nil || fi.Mode()&os.ModeSymlink == 0 {
			continue
		}
		if _, err := os.Stat(link); err == nil {
			continue // the link works
		}
		if err := relink(run, link, installed); err != nil {
			problems = append(problems, fmt.Errorf("could not fix %s: %w", link, err))
		} else {
			fmt.Fprintf(out, "%s✓ Fixed the broken command link %s%s\n", ansiGreen, link, ansiReset)
		}
	}

	// The tray's login entry must start the installed copy.
	if entry, err := os.ReadFile(trayAutostartPath(home)); err == nil {
		if !bytes.Contains(entry, []byte("Exec="+tray.DesktopExecQuote(installed)+" --tray")) {
			if err := installTrayAutostart(home, installed, -1, -1); err != nil {
				problems = append(problems, fmt.Errorf("could not update the tray's login entry: %w", err))
			} else {
				fmt.Fprintf(out, "%s✓ Updated the tray's login entry%s\n", ansiGreen, ansiReset)
			}
		}
	}

	// A new version only runs after a restart, and only a service that runs
	// this installed copy is restarted.
	if updated && serviceRunsBinary(installed) && systemctlQuery("is-active") {
		fmt.Fprintln(out, "Restarting the service to run the new version...")
		if err := run("systemctl", "restart", "cloudvault"); err != nil {
			problems = append(problems, fmt.Errorf("could not restart the service: %w", err))
		}
	}
	return problems
}

// LaunchChecks runs before the dashboard opens: repair the installation,
// restore what Ctrl+Q stopped, and make sure the tray is running. It writes to
// out and asks for the sudo password on the terminal when it needs it.
func LaunchChecks(cfg config.Config, out io.Writer) {
	problems := repairInstallation(cfg, runPrivileged, out)

	if hasResumeMarker() {
		if systemctlQuery("is-active") {
			clearResumeMarker()
		} else {
			fmt.Fprintln(out, "Starting the CloudVault service again (it was stopped with Ctrl+Q)...")
			if err := startVerified(cfg, runPrivileged); err != nil {
				problems = append(problems, err)
			} else {
				fmt.Fprintf(out, "%s✓ CloudVault is running again%s\n", ansiGreen, ansiReset)
				clearResumeMarker()
			}
		}
	}

	if hasGraphicalSession() {
		startTrayNow(installedOrCurrent()) // exits at once if a tray is already running
	}

	if len(problems) > 0 {
		for _, p := range problems {
			fmt.Fprintf(out, "%s✗ %v%s\n", ansiRed, p, ansiReset)
		}
		fmt.Fprintln(out, "The dashboard opens anyway; check the items above.")
		launchPause(3 * time.Second)
	}
}

// launchPause gives the user time to read the launch problems (a variable so
// tests do not wait).
var launchPause = time.Sleep

// errServiceNotStarted is what Start reports when the service never answered.
var errServiceNotStarted = errors.New("the CloudVault service did not start; see `journalctl -u cloudvault -n 30`")

// startTiming is how long startVerified waits for the service to answer
// (a variable so tests do not wait).
var startTiming = struct {
	poll  time.Duration
	tries int
}{poll: 500 * time.Millisecond, tries: 20}

// startVerified starts the service and confirms it is running and answering,
// instead of assuming success. With Type=notify, the first check succeeds immediately.
func startVerified(cfg config.Config, run func(...string) error) error {
	if err := run("systemctl", "start", "cloudvault"); err != nil {
		return fmt.Errorf("systemctl start failed: %w", err)
	}
	for i := range startTiming.tries {
		if serviceOnline(cfg.ListenAddr) {
			return nil
		}
		if systemctlQuery("is-failed") {
			break
		}
		if i+1 < startTiming.tries {
			time.Sleep(startTiming.poll)
		}
	}
	return errServiceNotStarted
}
