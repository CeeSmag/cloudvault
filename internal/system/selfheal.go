package system

// The service must never depend on where the project or a download lives.
// It runs a fixed installed copy (InstalledBinaryPath); every dashboard
// launch (and Start CloudVault) checks the installation and repairs it:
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
	"cloudvault/internal/release"
	"cloudvault/internal/rows"
	"cloudvault/internal/termstyle"
	"cloudvault/internal/tray"
)

// Paths of the system files the installer writes (variables so tests use
// files in their temporary home; TestMain sets them).
var (
	serviceUnitPath   = "/etc/systemd/system/cloudvault.service"
	systemCommandLink = "/usr/local/bin/cloudvault"
	packagedUnitPath  = "/usr/lib/systemd/user/cloudvault.service" // of the Arch package
	packagedCommand   = "/usr/bin/cloudvault"
)

// Tray hooks (variables so tests never start, stop or install a real tray).
var (
	hasGraphicalSession  = tray.HasGraphicalSession
	startTrayNow         = tray.Start
	stopTray             = tray.StopAll
	installTrayAutostart = tray.InstallAutostart
	removeTrayAutostart  = tray.RemoveAutostart
	trayAutostartPath    = tray.AutostartPath
)

func paintf(out io.Writer, color, format string, args ...any) {
	fmt.Fprintln(out, termstyle.Paint(out, color, fmt.Sprintf(format, args...)))
}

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

// UnitExecStart returns the program path of a unit's ExecStart line, with env before it or, as
// older versions wrote it, without.
func UnitExecStart(unit string) string {
	for _, line := range strings.Split(unit, "\n") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), "ExecStart="); ok {
			if f := strings.Fields(strings.TrimPrefix(strings.TrimLeft(v, "-@:+!"), viaEnv)); len(f) > 0 {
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

// serviceRunsBinary reports whether the installed service unit of scope starts path.
func serviceRunsBinary(scope ServiceScope, path string) bool {
	unit := serviceUnitPath
	if scope == ScopeUser {
		unit = UserServiceUnitPath()
	}
	data, err := os.ReadFile(unit)
	return err == nil && UnitExecStart(string(data)) == path
}

// resumeMarkerPath is written in $XDG_STATE_HOME/cloudvault by Ctrl+Q (stop and exit),
// and by the installer when there is no password yet; the next launch starts the
// service and tray and removes it.
func resumeMarkerPath() string {
	return filepath.Join(config.StateDir(), "resume-on-launch")
}

// legacyResumeMarkerPath is the pre-XDG-state location in ~/.config, checked on
// launch so upgrades from older versions still resume seamlessly.
func legacyResumeMarkerPath() string {
	return filepath.Join(filepath.Dir(config.ConfigFilePath()), "cloudvault-resume-on-launch")
}

// markResume has the next launch start the service.
func markResume() error {
	if err := config.WriteFileAtomic(resumeMarkerPath(), []byte(time.Now().Format(time.RFC3339)+"\n"), 0o600); err != nil {
		return fmt.Errorf("could not save the marker that starts the service on the next launch: %w", err)
	}
	return nil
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
		paintf(out, termstyle.Green, "✓ Installed this version of CloudVault to %s", installed)
	}
	if _, err := os.Stat(installed); err != nil {
		return append(problems, fmt.Errorf("no installed binary at %s", installed))
	}

	problems = append(problems, repairServiceUnit(cfg, home, installed, run, out)...)
	problems = append(problems, repairBrokenCommandLinks(installed, run, out)...)
	problems = append(problems, repairTrayAutostart(home, installed, out)...)

	if scope := DetectServiceScope(); updated && serviceRunsBinary(scope, installed) && scope.is("is-active") {
		fmt.Fprintln(out, "Restarting the service to run the new version...")
		err := startProblem(cfg)
		if err != nil {
			err = fmt.Errorf("the previous version keeps running, because the new one cannot start: %w", err)
		} else if err = selfRestart(cfg, io.Discard, stepRestart); errors.Is(err, errNoSelfRestart) { // it needs no password
			err = scope.systemctl(run, "try-restart")
		}
		if err != nil {
			problems = append(problems, fmt.Errorf("could not restart the service: %w", err))
		}
	}
	return problems
}

func repairServiceUnit(cfg config.Config, home, installed string, run func(...string) error, out io.Writer) []error {
	var problems []error
	unit, unitErr := os.ReadFile(serviceUnitPath)
	if errors.Is(unitErr, os.ErrPermission) {
		paintf(out, termstyle.Yellow, "The CloudVault service unit is unreadable (permissions): restoring 0644 permissions")
		if err := run("chmod", "0644", serviceUnitPath); err != nil {
			return append(problems, fmt.Errorf("could not repair the service permissions: %w", err))
		}
		unit, unitErr = os.ReadFile(serviceUnitPath)
	}
	if unitErr != nil || !UnitBelongsToHome(string(unit), home) {
		return problems
	}
	if err := maybeUpgradeServiceUnit(cfg, string(unit), installed, run, out); err != nil {
		problems = append(problems, err)
	}
	if systemctlQuery("is-failed") {
		if err := run("systemctl", "reset-failed", "cloudvault"); err != nil {
			problems = append(problems, fmt.Errorf("could not clear the service's failed state: %w", err))
		} else {
			paintf(out, termstyle.Green, "✓ Cleared the service's failed state")
		}
	}
	return problems
}

func maybeUpgradeServiceUnit(cfg config.Config, unit, installed string, run func(...string) error, out io.Writer) error {
	exe := UnitExecStart(unit)
	if exe == installed && !UnitNeedsUpgrade(unit) {
		return nil
	}
	if exe != installed {
		reason := "an old location"
		if _, err := os.Stat(exe); err != nil {
			reason = "a missing file"
		}
		paintf(out, termstyle.Yellow, "The CloudVault service points at %s (%s): updating it", exe, reason)
	} else {
		paintf(out, termstyle.Yellow, "Updating the CloudVault systemd service unit (Type=notify & hardening)...")
	}
	if err := installUnit(cfg, run, out); err != nil {
		return fmt.Errorf("could not update the service: %w", err)
	}
	paintf(out, termstyle.Green, "✓ The service now runs %s", installed)
	return nil
}

func repairBrokenCommandLinks(installed string, run func(...string) error, out io.Writer) []error {
	var problems []error
	for _, link := range []string{systemCommandLink, userCommandLink()} {
		if fi, err := os.Lstat(link); err != nil || fi.Mode()&os.ModeSymlink == 0 || fileExists(link) {
			continue
		}
		if err := relink(run, link, installed); err != nil {
			problems = append(problems, fmt.Errorf("could not repair the symlink %s: %w", link, err))
		} else {
			paintf(out, termstyle.Green, "✓ Repaired the broken symlink %s", link)
		}
	}
	if link := userCommandLink(); copiedCommand(link) {
		if err := linkCommand(out); err != nil {
			problems = append(problems, fmt.Errorf("could not replace %s with a symlink: %w", link, err))
		} else {
			paintf(out, termstyle.Green, "✓ %s is now a symlink to the installed binary; the previous file is kept as cloudvault.old", link)
		}
	}
	return problems
}

func userCommandLink() string {
	return filepath.Join(config.GetUserHome(), ".local", "bin", "cloudvault")
}

// copiedCommand reports whether path is the program itself, as versions before this one
// installed the command: it would stay old with every update. No script is that large.
func copiedCommand(path string) bool {
	fi, err := os.Lstat(path)
	return err == nil && fi.Mode().IsRegular() && fi.Size() > 1<<20
}

// addCommand adds the command cloudvault for the terminal, unless there is one.
func addCommand(out io.Writer) error {
	if _, err := lookPath("cloudvault"); err == nil || fileExists(userCommandLink()) {
		return nil
	}
	return linkCommand(out)
}

// linkCommand makes the command cloudvault of this user, with what the desktop and the shells
// need of it. It leads to the installed copy or, from a git workspace, to the program that is
// built there anew all the time.
func linkCommand(out io.Writer) error {
	link, target := userCommandLink(), InstalledBinaryPath()
	if exe := CurrentExecutable(); inWorkspace(exe) {
		target = exe
	}
	if fi, err := os.Lstat(link); err == nil && fi.Mode().IsRegular() {
		_ = os.Rename(link, link+".old") // what is wrong with it shows below
	}
	_ = os.Remove(link)
	err := errors.Join(os.MkdirAll(filepath.Dir(link), 0o755), os.Symlink(target, link), InstallUserAssets(link))
	if hint := CommandHint(); hint != "" {
		fmt.Fprintln(out, hint)
	}
	return err
}

// CommandHint is what to do where this terminal does not find the command that was added: one
// that was open before may not look into the folder of it. It is "" where there is nothing to do.
func CommandHint() string {
	link := userCommandLink()
	if _, err := lookPath("cloudvault"); err == nil || !fileExists(link) {
		return ""
	}
	return "cloudvault is not in the PATH of this shell. Log in again, or run " + link + "."
}

func inWorkspace(exe string) bool { return fileExists(filepath.Join(filepath.Dir(exe), ".git")) }

// InstallCommand installs this program as the command cloudvault, for this user or, with
// ScopeSystem, for everybody on this computer.
func InstallCommand(scope ServiceScope, out io.Writer) error {
	exe, link := CurrentExecutable(), systemCommandLink
	if scope != ScopeSystem {
		link = userCommandLink()
		if installed := InstalledBinaryPath(); exe != installed && !inWorkspace(exe) {
			if err := errors.Join(os.MkdirAll(filepath.Dir(installed), 0o755), CopyBinary(exe, installed)); err != nil {
				return err
			}
		}
		if err := linkCommand(out); err != nil {
			return fmt.Errorf("installing %s: %w", link, err)
		}
		fmt.Fprintln(out, "To apply it to a running service: cloudvault restart")
	} else {
		install := []string{"install", "-D", "-m", "0755", exe, link}
		if inWorkspace(exe) {
			install = []string{"ln", "-sfn", exe, link}
		}
		if err := runPrivileged(install...); err != nil {
			return fmt.Errorf("installing %s: %w", link, err)
		}
		if err := InstallSystemAssets(link, runPrivileged); err != nil {
			fmt.Fprintf(out, "Note: could not install all system assets: %v\n", err)
		}
	}
	fmt.Fprintf(out, "Installed CloudVault to %s.\n", link)
	return nil
}

func repairTrayAutostart(home, installed string, out io.Writer) []error {
	entry, err := os.ReadFile(trayAutostartPath(home))
	if err != nil || bytes.Contains(entry, []byte("Exec="+tray.DesktopExecQuote(installed)+" --tray")) {
		return nil
	}
	if err := installTrayAutostart(home, installed, -1, -1); err != nil {
		return []error{fmt.Errorf("could not update the tray autostart entry: %w", err)}
	}
	paintf(out, termstyle.Green, "✓ Updated the tray autostart entry")
	return nil
}

// LaunchChecks runs before the dashboard opens: repair the installation,
// restore what Ctrl+Q stopped, and make sure the tray is running. It writes to
// out and asks for the sudo password on the terminal when it needs it. While
// another action is under way it leaves all of that to the next launch.
func LaunchChecks(cfg config.Config, out io.Writer) {
	var problems []error
	if err := (Service{}).withRights(func(run func(...string) error) error {
		problems = repairAndResume(cfg, run, out)
		return nil
	}); err != nil {
		problems = append(problems, err)
	}
	if hasGraphicalSession() {
		startTrayNow(installedOrCurrent()) // exits at once if a tray is already running
	}

	if len(problems) > 0 {
		for _, p := range problems {
			paintf(out, termstyle.Red, "✗ %s", rows.Plain(p.Error()))
		}
		fmt.Fprintln(out, "The dashboard opens anyway; check the items above.")
		launchPause(3 * time.Second)
	}
}

func repairAndResume(cfg config.Config, run func(...string) error, out io.Writer) []error {
	problems := repairInstallation(cfg, run, out)
	if scope := DetectServiceScope(); hasResumeMarker() {
		if scope.is("is-active") {
			clearResumeMarker()
		} else {
			fmt.Fprintln(out, "Starting the CloudVault service...")
			if said, err := startVerified(cfg, scope, run); err != nil {
				problems = append(problems, err)
			} else {
				paintf(out, termstyle.Green, "✓ Service started.%s", said)
				clearResumeMarker()
			}
		}
	}
	return problems
}

// launchPause gives the user time to read the launch problems (a variable so
// tests do not wait).
var launchPause = time.Sleep

// errServiceNotStarted is what Start reports when the service never answered.
var errServiceNotStarted = errors.New("service failed to start. See the logs: " + rows.Diagnostics)

// startTiming is how long startVerified waits for the service to answer
// (a variable so tests do not wait).
var startTiming = struct {
	poll  time.Duration
	tries int
}{poll: 500 * time.Millisecond, tries: 20}

// startVerified starts the service and confirms it is running and answering,
// instead of assuming success. With Type=notify, the first check succeeds immediately.
// After an update the first start may fail, and the version of before comes some seconds
// later: that is waited for, and said.
func startVerified(cfg config.Config, scope ServiceScope, run func(...string) error) (said string, err error) {
	if err := CheckStorageFolder(cfg); err != nil {
		return "", err
	}
	before, tries := kept(), startTiming.tries
	if err := scope.systemctl(run, "start"); err != nil {
		if !fileExists(beside("tried")) {
			return "", fmt.Errorf("service failed to start: %w", err)
		}
		tries *= 3
	}
	for i := range tries {
		if serviceOnline(cfg.ListenAddr) {
			if now, _ := os.Stat(InstalledBinaryPath()); os.SameFile(before, now) {
				said = " Version " + release.ReadFound().Failed + " failed to start; rolled back to the previous version."
			}
			return said, nil
		}
		if scope.is("is-failed") {
			break
		}
		if i+1 < tries {
			time.Sleep(startTiming.poll)
		}
	}
	return "", errServiceNotStarted
}
