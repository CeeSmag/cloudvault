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
	cmd := exec.Command("systemctl", full...)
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
	hasSystem := fileExists(serviceUnitPath)
	if hasUser && (!hasSystem || queryUserSystemctl("is-active")) {
		return ScopeUser
	}
	return ScopeSystem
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
	if err := InstallUserAssets(realExe); err != nil {
		paintf(out, termstyle.Yellow, "Warning: could not install all user assets: %v", err)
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
func UninstallUserService() {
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
	_ = runPrivileged("systemctl", "stop", "cloudvault")
	_ = runPrivileged("systemctl", "disable", "cloudvault")
	if err := runPrivileged("rm", "-f", serviceUnitPath); err != nil {
		return fmt.Errorf("removing %s: %w", serviceUnitPath, err)
	}
	_ = runPrivileged("rm", "-f", "/etc/systemd/system/multi-user.target.wants/cloudvault.service")
	_ = runPrivileged("systemctl", "daemon-reload")
	_ = runPrivileged("systemctl", "reset-failed")
	if out != nil {
		fmt.Fprintln(out, "CloudVault system service uninstalled.")
	}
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
		return "Configuration reloaded (user service).", nil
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
	return "Configuration reloaded via SIGHUP.", nil
}

// userAction runs one systemctl --user verb on the service.
func userAction(verb, done string) func(context.Context) (string, error) {
	return func(context.Context) (string, error) {
		if err := runUserSystemctl(verb, "cloudvault"); err != nil {
			return "", err
		}
		return "CloudVault user service " + done + ".", nil
	}
}

// StartWithScope starts the CloudVault service in the specified scope.
func (s Service) StartWithScope(ctx context.Context, scope ServiceScope) (string, error) {
	if scope == ScopeUser {
		return s.alone(ctx, func(ctx context.Context) (string, error) {
			if err := CheckStorageFolder(loadConfig()); err != nil {
				return "", err
			}
			return userAction("start", "started")(ctx)
		})
	}
	return s.Start(ctx)
}

// StopWithScope stops the CloudVault service in the specified scope.
func (s Service) StopWithScope(ctx context.Context, scope ServiceScope) (string, error) {
	if scope == ScopeUser {
		return s.alone(ctx, userAction("stop", "stopped"))
	}
	return s.Stop(ctx)
}

// RestartWithScope restarts the CloudVault service in the specified scope.
func (s Service) RestartWithScope(ctx context.Context, scope ServiceScope) (string, error) {
	if scope == ScopeUser {
		return s.alone(ctx, userAction("restart", "restarted"))
	}
	return s.Restart(ctx)
}

// SetBootEnabled enables or disables CloudVault startup at boot for scope, for
// the command line: it waits for an action under way.
func SetBootEnabled(scope ServiceScope, enabled bool) (string, error) {
	return Service{Wait: true}.alone(context.Background(), func(context.Context) (string, error) {
		return setBootEnabled(scope, enabled)
	})
}

func setBootEnabled(scope ServiceScope, enabled bool) (string, error) {
	verb := "disable"
	if enabled {
		verb = "enable"
	}
	if scope == ScopeUser {
		if err := runUserSystemctl(verb, "cloudvault"); err != nil {
			return "", err
		}
		if enabled {
			_ = enableUserLinger() // best effort for boot-time user services
		}
		return fmt.Sprintf("CloudVault user service boot %sd.", verb), nil
	}
	if err := runPrivileged("systemctl", verb, "cloudvault"); err != nil {
		return "", err
	}
	return fmt.Sprintf("CloudVault system service boot %sd.", verb), nil
}

// UserServiceActive reports whether the rootless user systemd unit is active.
func UserServiceActive() bool {
	return queryUserSystemctl("is-active")
}
