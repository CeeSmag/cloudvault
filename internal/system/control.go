package system

// The dashboard's service actions. Each has the shape the dashboard's task
// runner wants, func(context.Context) (string, error), or for one that takes
// a value, func(context.Context, string) (string, error); each reads the
// current config itself and returns the message for the footer.
//
// The privileged ones run `sudo -n`: the dashboard caches sudo's credentials
// first when ServiceState.NeedsSudo says so.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"

	"cloudvault/internal/config"
	"cloudvault/internal/release"
	"cloudvault/internal/rows"
)

// Service runs the dashboard's actions on the CloudVault service, the boot
// setting, the listen address and the firewall. Its zero value is ready.
type Service struct {
	// Wait makes an action wait for the one under way instead of refusing, and lets sudo
	// ask in the terminal. The command line waits, as a script goes on with its next line.
	// The dashboard refuses: a stop that comes half a minute after the key is one that
	// nobody means any more.
	Wait bool
}

// The actions, one at a time (see alone).

func (s Service) Start(ctx context.Context) (string, error) {
	return s.StartWithScope(ctx, DetectServiceScope())
}
func (s Service) Stop(ctx context.Context) (string, error) {
	return s.StopWithScope(ctx, DetectServiceScope())
}
func (s Service) Restart(ctx context.Context) (string, error) {
	return s.RestartWithScope(ctx, DetectServiceScope())
}
func (s Service) AllowPort(ctx context.Context) (string, error) { return s.alone(ctx, allowPort) }
func (s Service) BlockPort(ctx context.Context) (string, error) { return s.alone(ctx, blockPort) }

// StopForExit always waits: who stops and exits has left, and cannot try again.
func (Service) StopForExit(ctx context.Context) (string, error) {
	return Service{Wait: true}.alone(ctx, stopForExit)
}

// DebugLog receives optional guarded debug trace logs from system service
// actions (wired by cmd/cloudvault; nil is a no-op so internal/system never
// imports internal/diag).
var DebugLog func(format string, args ...any)

// TaskOutput is where an action writes what it does, for the user to follow (wired by
// cmd/cloudvault, as DebugLog is).
var TaskOutput = func(context.Context) io.Writer { return io.Discard }

func debugf(format string, args ...any) {
	if DebugLog != nil {
		DebugLog(format, args...)
	}
}

// loadConfig reads the settings an action works on (a variable so tests can
// hand in a config without a file).
var loadConfig = func() config.Config { return *config.LoadConfig() }

// startService repairs the installation, or makes one when there is none, starts the
// service and confirms it answers. It does not turn on the start at boot.
func startService(ctx context.Context, scope ServiceScope, run func(...string) error) (string, error) {
	started := time.Now()
	cfg := loadConfig()
	if serviceOnline(cfg.ListenAddr) {
		return "Your cloud is on already. To restart it: " + rows.Restart + ".", nil
	}
	if err := startProblem(cfg); err != nil {
		return "", err
	}
	if scope == ScopeUser {
		said, err := startVerified(cfg, scope, run)
		if err != nil {
			return "", err
		}
		return "Your cloud is on." + said, nil
	}
	out := TaskOutput(ctx)
	problems := repairInstallation(cfg, run, out)
	hint := ""
	if unit, err := os.ReadFile(serviceUnitPath); err != nil || !strings.Contains(string(unit), "ExecStart="+viaEnv) { // that of an older version is renewed
		if err := installUnit(cfg, run, out); err != nil {
			return "", fmt.Errorf("could not install the service: %w", err)
		}
		if err != nil {
			hint = " To have it start with the PC: " + rows.Boot + "."
		}
	}
	said, err := startVerified(cfg, scope, run)
	if err != nil {
		debugf("Service start failed after %s: %v", time.Since(started).Round(time.Millisecond), err)
		return "", err
	}
	debugf("Service started in %s (repair_problems=%d)", time.Since(started).Round(time.Millisecond), len(problems))
	msg := "Your cloud is on: " + config.LocalWebURL(cfg.ListenAddr) + "." + said + hint
	if len(problems) > 0 {
		msg += " Note: " + problems[0].Error()
	}
	return msg, nil
}

// stopService stops the service; startup at boot is left as it is.
func stopService(scope ServiceScope, run func(...string) error) (string, error) {
	cfg := loadConfig()
	stopped, err := stopAndCheck(cfg, scope, run)
	switch {
	case err != nil:
		return "", err
	case !stopped:
		return "", errors.New("your cloud still runs: a second copy of it is on. Try again, or restart the computer")
	}
	return "Your cloud is off. Whether it starts with the PC stays as it was.", nil
}

// stopForExit stops the service and the tray for Ctrl+Q (stop and exit), and
// remembers to start them again on the next launch.
func stopForExit(context.Context) (string, error) {
	cfg := loadConfig()
	if err := markResume(); err != nil {
		return "", err
	}
	stopTray()
	stopped, err := stopAndCheck(cfg, DetectServiceScope(), runPrivilegedQuiet)
	switch {
	case err != nil:
		return "", err
	case !stopped:
		return "", errors.New("your cloud may still be on. Try again, or restart the computer")
	}
	return "Your cloud is off. Opening CloudVault here starts it again.", nil
}

// restartService restarts the service with the saved settings.
func restartService(ctx context.Context, scope ServiceScope, run func(...string) error) (string, error) {
	started := time.Now()
	if err := restartServer(ctx, loadConfig(), scope, run); err != nil {
		debugf("Service restart failed after %s: %v", time.Since(started).Round(time.Millisecond), err)
		return "", err
	}
	debugf("Service restarted in %s", time.Since(started).Round(time.Millisecond))
	return "Your cloud has restarted.", nil
}

// SetBoot turns the start at boot on or off. The command line has SetBootEnabled, which can
// ask for the password itself and does not install a service.
func (s Service) SetBoot(ctx context.Context, on bool) (string, error) {
	return s.alone(ctx, func(context.Context) (string, error) {
		if DetectServiceScope() == ScopeUser {
			return setUserBoot(on)
		}
		return setBoot(loadConfig(), runPrivilegedQuiet, on)
	})
}

// OpenWeb opens the web app in the desktop's browser.
func (Service) OpenWeb(context.Context) (string, error) {
	cfg := loadConfig()
	if !cfg.WebappEnabled {
		return "", errors.New("browsers are switched off. Switch them on first: " + rows.Webapp)
	}
	if !serviceOnline(cfg.ListenAddr) {
		return "", errors.New("your cloud is off. Start it first: " + rows.Start)
	}
	if release.InstalledWeb() == "" {
		return "", errors.New("the web app is not installed. Install it first: " + rows.Webapp)
	}
	u := config.LocalWebURL(cfg.ListenAddr)
	if err := openURL(u); err != nil {
		return "", fmt.Errorf("no browser opened (%w). Open this address yourself: %s", err, u)
	}
	return "Opened " + u + " in the browser.", nil
}

// allowPort allows the listen port from the local networks in ufw.
func allowPort(context.Context) (string, error) {
	port := ListenPort(loadConfig().ListenAddr)
	subnets, err := firewallAllow(port)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("The firewall is open for your home network: port %s, %s.", port, strings.Join(subnets, ", ")), nil
}

// blockPort removes the ufw rules that allow the listen port.
func blockPort(context.Context) (string, error) {
	port := ListenPort(loadConfig().ListenAddr)
	removed, err := firewallBlock(port, runQuiet)
	if err != nil {
		return "", err
	}
	if ReadFirewall(port).Firewalld() {
		return fmt.Sprintf("Port %s is no longer opened by CloudVault. Your zone of firewalld may open it by itself, as that of Fedora Workstation does.", port), nil
	}
	return fmt.Sprintf("The firewall is closed: port %s, %d rule(s) removed.", port, len(removed)), nil
}

// SetListen saves the listen address (host:port), when the server could use it.
func (Service) SetListen(_ context.Context, value string) (string, error) {
	value = strings.TrimSpace(value)
	if err := CheckListenAddr(value); err != nil {
		return "", err
	}
	old := loadConfig().ListenAddr
	if err := config.Update(func(c *config.Config) { c.ListenAddr = value }); err != nil {
		return "", fmt.Errorf("could not save the settings: %w", err)
	}
	msg := "Saved. It is in use after a restart: " + rows.Restart + "."
	if op, np := ListenPort(old), ListenPort(value); op != np && op != "" {
		msg += fmt.Sprintf(" The port is now %s and not %s, so open the firewall for it: %s.", np, op, rows.Firewall)
	}
	return msg, nil
}

// SudoReady reports whether sudo's credentials are cached.
func (Service) SudoReady() bool { return sudoReady() }

// SudoCommand is `sudo -v`, run in the terminal to ask for the password.
func (Service) SudoCommand() *exec.Cmd { return SudoCommand() }

// JournalCommand follows the service's journal in the terminal.
func (Service) JournalCommand() *exec.Cmd {
	return serviceCommand("journalctl", "-u", "cloudvault", "-f")
}

// Firewall changes (variables so tests never run ufw).
var (
	firewallAllow = FirewallAllowPort
	firewallBlock = FirewallBlockPort
)
