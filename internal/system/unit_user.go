package system

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"cloudvault/internal/config"
	"cloudvault/internal/fsatomic"
	"cloudvault/internal/rows"
	"cloudvault/internal/termstyle"
)

// ServiceScope indicates whether CloudVault is managed as a system-wide unit
// (/etc/systemd/system/cloudvault.service) or a rootless user unit
// ($XDG_CONFIG_HOME/systemd/user/cloudvault.service).
type ServiceScope string

const (
	ScopeSystem ServiceScope = "system"
	ScopeUser   ServiceScope = "user"
)

// runUserSystemctl executes `systemctl --user <args...>` (variable so tests stub it).
var runUserSystemctl = func(args ...string) error {
	full := append([]string{"--user"}, args...)
	cmd := detached(exec.Command("systemctl", full...))
	if out, err := cmd.CombinedOutput(); err != nil {
		msg := strings.TrimSpace(string(out))
		if msg != "" {
			return fmt.Errorf("systemctl --user %s: %s: %w", strings.Join(args, " "), msg, err)
		}
		return fmt.Errorf("systemctl --user %s: %w", strings.Join(args, " "), err)
	}
	return nil
}

// queryUserSystemctl runs `systemctl --user is-<verb> --quiet cloudvault`.
var queryUserSystemctl = func(verb string) bool {
	return exec.Command("systemctl", "--user", verb, "--quiet", "cloudvault").Run() == nil
}

// enableUserLinger runs best-effort `loginctl enable-linger` for boot persistence.
var enableUserLinger = func() error {
	return exec.Command("loginctl", "enable-linger").Run()
}

// UserServiceUnitPath returns $XDG_CONFIG_HOME/systemd/user/cloudvault.service.
func UserServiceUnitPath() string {
	cfgDir := config.ConfigDir()
	if cfgDir == "" {
		return ""
	}
	return filepath.Join(cfgDir, "systemd", "user", "cloudvault.service")
}

// DetectServiceScope returns ScopeUser if a rootless user unit is installed
// (and either active or no system unit exists), otherwise ScopeSystem.
func DetectServiceScope() ServiceScope {
	userUnit := UserServiceUnitPath()
	hasUser := userUnit != "" && fileExists(userUnit)
	if hasUser && (!systemService() || queryUserSystemctl("is-active")) {
		return ScopeUser
	}
	return ScopeSystem
}

// systemService reports whether there is a service of the whole computer, and it is ours.
func systemService() bool { return fileExists(serviceUnitPath) && othersService() == nil }

// othersService is why the service of the whole computer is left alone: its file names another
// account. It is nil when there is none, or it is ours.
func othersService() error {
	unit, err := os.ReadFile(serviceUnitPath)
	me, uerr := resolveTargetUser()
	if err != nil || uerr != nil {
		return nil // what cannot be read is repaired
	}
	for line := range strings.Lines(string(unit)) {
		if owner, ok := strings.CutPrefix(strings.TrimSpace(line), "User="); ok && owner != me.Username && owner != me.Uid {
			return fmt.Errorf("the service on this computer is that of the account %s, and stays as it is. For one of your own: cloudvault service install --user", owner)
		}
	}
	return nil
}

func fileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

// RenderUnitForScope returns the rendered systemd unit file for the requested scope.
func RenderUnitForScope(scope ServiceScope) (string, error) {
	currentUser, err := resolveTargetUser()
	if err != nil {
		return "", err
	}
	realExe := installedOrCurrent()
	if realExe == "" {
		realExe = InstalledBinaryPath()
	}
	params := buildServiceUnitParams(currentUser, realExe)
	if scope == ScopeUser {
		return UserServiceUnit(params), nil
	}
	return ServiceUnit(params), nil
}

// InstallUserService installs, enables, and starts CloudVault as a rootless
// systemd --user service (zero sudo required).
func InstallUserService(cfg config.Config, out io.Writer) error {
	unlock, err := lockActions(context.Background(), true)
	if err != nil {
		return err
	}
	defer unlock()
	if err := portProblem(cfg); err != nil {
		return err
	}
	unitPath := UserServiceUnitPath()
	if unitPath == "" {
		return errors.New("could not determine user systemd config directory")
	}
	if _, err := SyncInstalledBinary(CurrentExecutable()); err != nil {
		paintf(out, termstyle.Yellow, "Warning: %v", err)
	}
	realExe := installedOrCurrent()
	if realExe == "" {
		return errors.New("unable to detect the executable path")
	}
	if err := config.SaveConfig(&cfg); err != nil {
		return fmt.Errorf("could not save the config file: %w", err)
	}
	if err := addCommand(out); err != nil {
		paintf(out, termstyle.Yellow, "Warning: could not add the command cloudvault: %v", err)
	}
	currentUser, err := resolveTargetUser()
	if err != nil {
		return err
	}
	unit := UserServiceUnit(buildServiceUnitParams(currentUser, realExe))
	if err := fsatomic.WriteFileAtomicMkdir(unitPath, []byte(unit), 0o644, 0o755); err != nil {
		return fmt.Errorf("writing user service unit %s: %w", unitPath, err)
	}
	if err := runUserSystemctl("daemon-reload"); err != nil {
		return err
	}
	if err := runUserSystemctl("enable", "--now", "cloudvault"); err != nil {
		return err
	}
	if err := enableUserLinger(); err != nil {
		paintf(out, termstyle.Yellow, "Note: loginctl enable-linger skipped (%v); user service runs while logged in", err)
	}
	return nil
}

// UninstallUserService stops, disables, and removes the rootless user unit.
func UninstallUserService() error {
	unlock, err := lockActions(context.Background(), true)
	if err != nil {
		return err
	}
	defer unlock()
	removeUserService()
	return nil
}

func removeUserService() {
	unitPath := UserServiceUnitPath()
	if unitPath == "" || !fileExists(unitPath) {
		return
	}
	_ = runUserSystemctl("stop", "cloudvault")
	_ = runUserSystemctl("disable", "cloudvault")
	_ = os.Remove(unitPath)
	_ = runUserSystemctl("daemon-reload")
	_ = runUserSystemctl("reset-failed")
}

// UninstallSystemService stops, disables, and removes the system-wide systemd
// unit without deleting user data, configuration, or the installed binary.
func UninstallSystemService(out io.Writer) error {
	err := Service{Wait: true}.withRights(removeSystemService)
	if err == nil && out != nil {
		fmt.Fprintln(out, "CloudVault system service uninstalled.")
	}
	return err
}

// removeSystemService ends where the service runs on, or its file stays. What is gone already
// makes its command fail, too, which changes nothing.
func removeSystemService(run func(...string) error) error {
	if err := ScopeSystem.systemctl(run, "stop"); err != nil && (serviceStatus().Active || othersService() != nil) {
		return fmt.Errorf("stopping the service: %w", err)
	}
	_ = run("systemctl", "disable", "cloudvault")
	if err := run("rm", "-f", serviceUnitPath, "/etc/systemd/system/multi-user.target.wants/cloudvault.service"); err != nil {
		return fmt.Errorf("removing %s: %w", serviceUnitPath, err)
	}
	_ = run("systemctl", "daemon-reload")
	_ = run("systemctl", "reset-failed")
	return nil
}

// Reload live-reloads the running CloudVault server configuration via SIGHUP
// without dropping active HTTP connections, uploads, or media streams.
func (Service) Reload(ctx context.Context) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	scope := DetectServiceScope()
	if scope == ScopeUser && queryUserSystemctl("is-active") {
		if err := runUserSystemctl("reload", "cloudvault"); err != nil {
			return "", fmt.Errorf("reloading user service: %w", err)
		}
		return "Configuration reloaded (user service). What waits for a restart is in the log: " + rows.Diagnostics, nil
	}
	pids := serverPIDs()
	if len(pids) == 0 {
		return "", errors.New("CloudVault server is not running")
	}
	for _, pid := range pids {
		if err := signalProcess(pid, syscall.SIGHUP); err != nil {
			return "", fmt.Errorf("sending SIGHUP to pid %d: %w", pid, err)
		}
	}
	return "Configuration reloaded via SIGHUP. What waits for a restart is in the log: " + rows.Diagnostics, nil
}

// serviceCommand is a systemctl or journalctl that only reads, for the service
// CloudVault runs as.
func serviceCommand(name string, args ...string) *exec.Cmd {
	if DetectServiceScope() == ScopeUser {
		args = append([]string{"--user"}, args...)
	}
	return exec.Command(name, args...)
}

// systemctl runs verb on the service of scope: that of the user's own account
// needs no rights, that of the whole computer goes through run.
func (scope ServiceScope) systemctl(run func(...string) error, verb string) error {
	if scope == ScopeUser {
		return runUserSystemctl(verb, "cloudvault")
	}
	if err := othersService(); err != nil {
		return err
	}
	return run("systemctl", verb, "cloudvault")
}

// is asks systemd about the service of scope: is-active, is-failed, is-enabled.
func (scope ServiceScope) is(verb string) bool {
	if scope == ScopeUser {
		return queryUserSystemctl(verb)
	}
	return systemctlQuery(verb)
}

// StartWithScope starts the CloudVault service in the specified scope.
func (s Service) StartWithScope(ctx context.Context, scope ServiceScope) (string, error) {
	return s.act(ctx, func(run func(...string) error) (string, error) { return startService(ctx, scope, run) })
}

// StopWithScope stops the CloudVault service in the specified scope.
func (s Service) StopWithScope(ctx context.Context, scope ServiceScope) (string, error) {
	return s.act(ctx, func(run func(...string) error) (string, error) { return stopService(scope, run) })
}

// RestartWithScope restarts the CloudVault service in the specified scope.
func (s Service) RestartWithScope(ctx context.Context, scope ServiceScope) (string, error) {
	return s.act(ctx, func(run func(...string) error) (string, error) { return restartService(ctx, scope, run) })
}

// SetBootEnabled enables or disables CloudVault startup at boot for scope, for
// the command line: it waits for an action under way, and asks for the sudo
// password on the terminal.
func SetBootEnabled(scope ServiceScope, enabled bool) (string, error) {
	line := Service{Wait: true}
	if scope == ScopeUser {
		return line.alone(context.Background(), func(context.Context) (string, error) { return setUserBoot(enabled) })
	}
	verb := bootVerb(enabled)
	if err := line.withRights(func(run func(...string) error) error { return scope.systemctl(run, verb) }); err != nil {
		return "", err
	}
	return fmt.Sprintf("The start with this computer is %sd.", verb), nil
}

// setUserBoot is setBoot for the service of the user's own account.
func setUserBoot(on bool) (string, error) {
	verb := bootVerb(on)
	if err := runUserSystemctl(verb, "cloudvault"); err != nil {
		return "", err
	}
	if on {
		_ = enableUserLinger() // best effort for boot-time user services
	}
	return fmt.Sprintf("The start with this computer is %sd.", verb), nil
}

func bootVerb(on bool) string {
	if on {
		return "enable"
	}
	return "disable"
}

// UserServiceActive reports whether the rootless user systemd unit is active.
func UserServiceActive() bool {
	return queryUserSystemctl("is-active")
}
