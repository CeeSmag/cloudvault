package system

// The dashboard's service actions. Each has the shape the dashboard's task
// runner wants, func(context.Context) (string, error), or for one that takes
// a value, func(context.Context, string) (string, error); each reads the
// current config itself and returns the message for the footer.
//
// The privileged ones run `sudo -n`: the dashboard caches sudo's credentials
// first when ServiceState.NeedsSudo says so.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"cloudvault/internal/config"
)

// Service runs the dashboard's actions on the CloudVault service, the boot
// setting, the listen address and the firewall. Its zero value is ready.
type Service struct {
	// Wait makes an action wait for the one under way instead of refusing. The
	// command line waits, as a script goes on with its next line. The dashboard
	// refuses: a stop that comes half a minute after the key is one that
	// nobody means any more.
	Wait bool
}

// The actions, one at a time (see alone).

func (s Service) Start(ctx context.Context) (string, error)      { return s.alone(ctx, startService) }
func (s Service) Stop(ctx context.Context) (string, error)       { return s.alone(ctx, stopService) }
func (s Service) Restart(ctx context.Context) (string, error)    { return s.alone(ctx, restartService) }
func (s Service) ToggleBoot(ctx context.Context) (string, error) { return s.alone(ctx, toggleBoot) }
func (s Service) AllowPort(ctx context.Context) (string, error)  { return s.alone(ctx, allowPort) }
func (s Service) BlockPort(ctx context.Context) (string, error)  { return s.alone(ctx, blockPort) }

// StopForExit always waits: who stops and exits has left, and cannot try again.
func (Service) StopForExit(ctx context.Context) (string, error) {
	return Service{Wait: true}.alone(ctx, stopForExit)
}

// DebugLog receives optional guarded debug trace logs from system service
// actions (wired by cmd/cloudvault; nil is a no-op so internal/system never
// imports internal/diag).
var DebugLog func(format string, args ...any)

func debugf(format string, args ...any) {
	if DebugLog != nil {
		DebugLog(format, args...)
	}
}

// loadConfig reads the settings an action works on (a variable so tests can
// hand in a config without a file).
var loadConfig = func() config.Config { return *config.LoadConfig() }

// startService repairs the installation, installs the service when there is none,
// and starts it, and confirms it answers. It does not turn on the start at boot.
func startService(ctx context.Context) (string, error) {
	started := time.Now()
	cfg := loadConfig()
	if serviceOnline(cfg.ListenAddr) {
		return "CloudVault is already running. Use [8] Restart Server to restart it.", nil
	}
	if err := CheckStorageFolder(cfg); err != nil {
		return "", err
	}
	if DetectServiceScope() == ScopeUser {
		return userAction("start", "started")(ctx)
	}
	var log bytes.Buffer
	problems := repairInstallation(cfg, runPrivilegedQuiet, &log)
	hint := ""
	if !fileExists(serviceUnitPath) {
		if err := installUnit(cfg, runPrivilegedQuiet, &log); err != nil {
			return "", fmt.Errorf("could not install the service: %w", err)
		}
		hint = " Turn on [4] to have it start with this computer."
	}
	if err := startVerified(cfg, runPrivilegedQuiet); err != nil {
		debugf("Service start failed after %s: %v", time.Since(started).Round(time.Millisecond), err)
		return "", err
	}
	debugf("Service started in %s (repair_problems=%d)", time.Since(started).Round(time.Millisecond), len(problems))
	msg := "CloudVault is running at " + config.LocalWebURL(cfg.ListenAddr) + "." + hint
	if len(problems) > 0 {
		msg += " Note: " + problems[0].Error()
	}
	return msg, nil
}

// stopService stops the service; startup at boot is left as it is.
func stopService(context.Context) (string, error) {
	cfg := loadConfig()
	stopped, err := stopAndCheck(cfg, runPrivilegedQuiet)
	switch {
	case err != nil:
		return "", err
	case !stopped:
		return "", fmt.Errorf("CloudVault still answers on %s: it is not stopped", config.FormatListenAddr(cfg.ListenAddr))
	}
	return "CloudVault stopped. Startup at boot is unchanged.", nil
}

// stopForExit stops the service and the tray for Ctrl+Q (stop and exit), and
// remembers to start them again on the next launch.
func stopForExit(context.Context) (string, error) {
	cfg := loadConfig()
	if err := markResume(); err != nil {
		return "", err
	}
	stopTray()
	stopped, err := stopAndCheck(cfg, runPrivilegedQuiet)
	switch {
	case err != nil:
		return "", err
	case !stopped:
		return "", errors.New("the service may still be running; check it with: systemctl status cloudvault")
	}
	return "CloudVault is stopped.", nil
}

// restartService restarts the service: by asking it to restart itself (no
// sudo), or with sudo systemctl restart when it cannot.
func restartService(context.Context) (string, error) {
	started := time.Now()
	cfg := loadConfig()
	err := selfRestart(cfg)
	switch {
	case err == nil:
		debugf("Service restarted via SIGUSR1 (no sudo) in %s", time.Since(started).Round(time.Millisecond))
		return "CloudVault restarted.", nil
	case !errors.Is(err, errNoSelfRestart):
		debugf("Service SIGUSR1 restart failed after %s: %v", time.Since(started).Round(time.Millisecond), err)
		return "", fmt.Errorf("restart failed: %w", err)
	}
	debugf("Falling back to sudo systemctl restart cloudvault")
	if err := runPrivilegedQuiet("systemctl", "restart", "cloudvault"); err != nil {
		debugf("sudo systemctl restart failed after %s: %v", time.Since(started).Round(time.Millisecond), err)
		return "", fmt.Errorf("restart failed: %w", err)
	}
	debugf("Service restarted via systemctl in %s", time.Since(started).Round(time.Millisecond))
	return "CloudVault restarted.", nil
}

// toggleBoot turns start-at-boot on when it is off, and off when it is on.
func toggleBoot(context.Context) (string, error) {
	return setBoot(loadConfig(), runPrivilegedQuiet, !serviceStatus().Enabled)
}

// OpenWeb opens the web app in the desktop's browser.
func (Service) OpenWeb(context.Context) (string, error) {
	cfg := loadConfig()
	if !cfg.WebappEnabled {
		return "", errors.New("the web app is disabled; enable it in Settings ([15]) first")
	}
	if !serviceOnline(cfg.ListenAddr) {
		return "", errors.New("CloudVault is not running; start it with [3] Start the Server first")
	}
	u := config.LocalWebURL(cfg.ListenAddr)
	if err := openURL(u); err != nil {
		return "", fmt.Errorf("could not open a browser (%w); open %s yourself", err, u)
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
	return fmt.Sprintf("Port %s allowed from your home network: %s.", port, strings.Join(subnets, ", ")), nil
}

// blockPort removes the ufw rules that allow the listen port.
func blockPort(context.Context) (string, error) {
	port := ListenPort(loadConfig().ListenAddr)
	removed, err := firewallBlock(port)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("Port %s blocked (%d firewall rule(s) removed).", port, len(removed)), nil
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
	msg := "Listen address set to " + value + ". Restart the service (r) to use it."
	if op, np := ListenPort(old), ListenPort(value); op != np && op != "" {
		msg += fmt.Sprintf(" The port changed (%s to %s): allow the new port in [5] Local Network Access, [2].", op, np)
	}
	return msg, nil
}

// SudoReady reports whether sudo's credentials are cached.
func (Service) SudoReady() bool { return sudoReady() }

// SudoCommand is `sudo -v`, run in the terminal to ask for the password.
func (Service) SudoCommand() *exec.Cmd { return SudoCommand() }

// JournalCommand follows the service's journal in the terminal.
func (Service) JournalCommand() *exec.Cmd {
	return exec.Command("journalctl", "-u", "cloudvault", "-f")
}

// Firewall changes (variables so tests never run ufw).
var (
	firewallAllow = FirewallAllowPort
	firewallBlock = FirewallBlockPort
)
