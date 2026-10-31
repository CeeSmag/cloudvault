package tui

// The dashboard's view of the system. The Bubble Tea UI talks to a dashBackend;
// the real implementation below handles local HTTP API, loadConfig/saveConfig,
// systemctl, and ufw silently and returns messages instead of printing.
// Tests use a fake backend.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"cloudvault/internal/config"
	"cloudvault/internal/storage"
	"cloudvault/internal/system"
)

// dashBackend is everything the dashboard needs from the outside world.
type dashBackend interface {
	// Live data, collected in the background.
	Start(ctx context.Context)
	Snapshot() dashSnapshot
	NetSamples() []tsSample
	Diag() diagSnapshot
	WantDiag(diag, logs bool)
	Refresh()
	SetRefreshRate(d time.Duration)
	Updated() <-chan struct{}

	// Settings: SetConfig validates, saves and applies one value and returns
	// a message for the footer (or an error to show in the editor).
	Config() Config
	SetConfig(key, value string) (string, error)
	// SpaceFacts measures the disk the storage folder is on, for checking
	// the storage settings against it.
	SpaceFacts() (SpaceFacts, error)

	// Actions. Those for which NeedsSudo is true run `sudo -n`; the UI makes
	// sure credentials are cached first (SudoReady / SudoAuth, the only
	// step that suspends the dashboard).
	Do(action, arg string) (string, error)
	NeedsSudo(action string) bool
	SudoReady() bool
	SudoAuth() error
	FollowJournal()

	CanOpenBrowser() bool
	OpenURL(url string) error
	ExportReport() exportResult
}

type exportResult struct {
	done bool
	path string
	size int
	err  error
}

// exportDiagnosticReport writes the full diagnostic report to the home dir.
func exportDiagnosticReport(cfg *Config) exportResult {
	reportText := GenerateDiagnosticReport(cfg)
	filename := fmt.Sprintf("cloudvault-diagnostics-%s.txt", time.Now().Format("20060102-150405"))
	outPath := filepath.Join(getUserHome(), filename)
	err := os.WriteFile(outPath, []byte(reportText), 0644)
	return exportResult{done: true, path: outPath, size: len(reportText), err: err}
}

func actionFollowJournal() {
	cmd := exec.Command("journalctl", "-u", "cloudvault", "-f")
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Stdin = os.Stdin
	_ = cmd.Run()
}

// Actions understood by Do.
const (
	actStart        = "start"
	actStop         = "stop"
	actRestart      = "restart"
	actRestartSudo  = "restart_sudo" // the fallback: sudo systemctl restart
	actStartup      = "startup"
	actStopForExit  = "stop_for_exit"
	actOpenWeb      = "open_web"
	actTSEnabled    = "ts_enabled"
	actTSHTTPS      = "ts_https"
	actTSResetNode  = "ts_reset_node"
	actTSLogin      = "ts_login" // arg "force" replaces the current login
	actTSLoginStop  = "ts_login_cancel"
	actTSOpenedLink = "ts_opened_link"
	actResetAll     = "reset_all"
	actFirewallOpen = "firewall_allow"
	actFirewallShut = "firewall_block"
	actDebug        = "debug_toggle"
	actTrashEmpty   = "trash_empty"
)

// Settings understood by SetConfig.
const (
	setPassword         = "master_password"
	setStorage          = "storage_dir"
	setListen           = "listen_addr"
	setStorageLimit     = "storage_limit_mb"
	setDiskReserve      = "disk_reserve_mb"
	setTrashTTL         = "trash_ttl_days"
	setHardwareAccel    = "hardware_accel"
	setIgnoreJunk       = "ignore_os_junk"
	setWebapp           = "webapp_enabled"
	setTSKey            = "ts_auth_key"
	setTSKeyReplace     = "ts_auth_key_replace" // also deletes the current login
	setTSHostname       = "ts_hostname"
	setUploadWorkers    = "upload_workers"
	setTerminalPageGap  = "terminal_page_gap"
	setPageSectionGap   = "page_section_gap"
	setSectionGap       = "section_gap"
	setSectionOptionGap = "section_option_gap"
	setColorPalette     = "color_palette"
)

// ---------------------------------------------------------------------------
// Real backend
// ---------------------------------------------------------------------------

type realBackend struct {
	data *dashData
}

func newRealBackend(cfg *Config) *realBackend {
	return &realBackend{data: newDashData(cfg)}
}

func (b *realBackend) Start(ctx context.Context)    { b.data.Start(ctx) }
func (b *realBackend) Snapshot() dashSnapshot       { return b.data.Snapshot() }
func (b *realBackend) NetSamples() []tsSample       { return b.data.NetSamples() }
func (b *realBackend) Diag() diagSnapshot           { return b.data.Diag() }
func (b *realBackend) Updated() <-chan struct{}     { return b.data.updated }
func (b *realBackend) ExportReport() exportResult   { c := b.Config(); return exportDiagnosticReport(&c) }
func (b *realBackend) OpenURL(url string) error     { return openURLInBrowser(url) }
func (b *realBackend) CanOpenBrowser() bool         { return hasGraphicalSession() }
func (b *realBackend) FollowJournal()               { actionFollowJournal() }
func (b *realBackend) NeedsSudo(action string) bool { return privilegedActions[action] }

func (b *realBackend) WantDiag(diag, logs bool) {
	b.data.wantDiag.Store(diag)
	b.data.wantLogs.Store(logs)
	if diag {
		kick(b.data.kickDiag)
	}
}

func (b *realBackend) Refresh() {
	b.reload()
	b.data.Refresh()
}

func (b *realBackend) SetRefreshRate(d time.Duration) {
	b.data.SetFastInterval(d)
}

// Config returns the current settings (re-read from disk on Refresh and
// after every change).
func (b *realBackend) Config() Config { return *b.data.cfg.Load() }

// SpaceFacts reads the free space of the storage disk now; what the folder
// holds comes from the last walk of the vault collector (-1 until it ran).
func (b *realBackend) SpaceFacts() (config.SpaceFacts, error) {
	cfg := b.Config()
	_, avail, err := storage.DiskUsage(resolveStorageDir(cfg.StorageDir))
	if err != nil {
		return config.SpaceFacts{}, fmt.Errorf("reading the free disk space: %w", err)
	}
	facts := config.SpaceFacts{FreeBytes: int64(min(avail, math.MaxInt64)), UsedBytes: -1}
	if v := b.Snapshot().Vault; v.Ready {
		facts.UsedBytes = v.VaultBytes + v.TrashBytes
	}
	return facts, nil
}

func (b *realBackend) reload() { b.data.setConfig(loadConfig()) }

// stopTray closes the tray icon (a variable so tests never touch a real one).
var stopTray = stopTrayProcesses

// actRestart is not in the list: the server restarts itself on request (see
// selfRestart), and only falls back to actRestartSudo when it cannot.
var privilegedActions = map[string]bool{
	actStart: true, actStop: true, actRestartSudo: true, actStartup: true, actStopForExit: true,
	actFirewallOpen: true, actFirewallShut: true,
}

// SudoReady reports whether sudo can run without asking for a password.
func (b *realBackend) SudoReady() bool { return sudoReady() }

// sudoReady is SudoReady (a variable so tests never run sudo).
var sudoReady = func() bool {
	return exec.Command("sudo", "-n", "true").Run() == nil
}

// SudoAuth asks for the sudo password on the terminal (the dashboard is
// suspended while it runs).
func (b *realBackend) SudoAuth() error {
	fmt.Println("CloudVault needs administrator rights (sudo) for this action.")
	cmd := exec.Command("sudo", "-v")
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	return cmd.Run()
}

// useNonInteractiveSudo makes the privileged helpers use `sudo -n` with
// captured output while the dashboard owns the terminal (a password prompt
// would draw over the frame). It returns a function restoring them.
func useNonInteractiveSudo() func() {
	prevRun, prevOut := runPrivileged, runPrivilegedOutput
	runPrivileged = func(args ...string) error {
		out, err := exec.Command("sudo", append([]string{"-n"}, args...)...).CombinedOutput()
		return sudoError(err, out)
	}
	runPrivilegedOutput = func(args ...string) (string, error) {
		var stderr bytes.Buffer
		cmd := exec.Command("sudo", append([]string{"-n"}, args...)...)
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		return string(out), sudoError(err, stderr.Bytes())
	}
	return func() { runPrivileged, runPrivilegedOutput = prevRun, prevOut }
}

// sudoError turns a failed command's output into a one-line error.
func sudoError(err error, out []byte) error {
	if err == nil {
		return nil
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if last := strings.TrimSpace(lines[len(lines)-1]); last != "" {
		return errors.New(last)
	}
	return err
}

// backendActions maps every action understood by Do to its method.
var backendActions = map[string]func(b *realBackend, cfg *Config, arg string) (string, error){
	actStart:        (*realBackend).doStart,
	actStop:         (*realBackend).doStop,
	actStopForExit:  (*realBackend).doStopForExit,
	actRestart:      (*realBackend).doRestart,
	actRestartSudo:  (*realBackend).doRestartSudo,
	actStartup:      (*realBackend).doStartup,
	actOpenWeb:      (*realBackend).doOpenWeb,
	actTSEnabled:    (*realBackend).doTSEnabled,
	actTSHTTPS:      (*realBackend).doTSHTTPS,
	actTSResetNode:  (*realBackend).doTSResetNode,
	actTSLogin:      (*realBackend).doTSLogin,
	actTSLoginStop:  (*realBackend).doTSLoginStop,
	actTSOpenedLink: (*realBackend).doTSOpenedLink,
	actTrashEmpty:   (*realBackend).doTrashEmpty,
	actResetAll:     (*realBackend).doResetAll,
	actFirewallOpen: (*realBackend).doFirewallOpen,
	actFirewallShut: (*realBackend).doFirewallShut,
	actDebug:        (*realBackend).doDebug,
}

var (
	customBackendActionsMu sync.RWMutex
	customBackendActions   = map[string]func(cfg *Config, arg string) (string, error){}
)

func registerBackendAction(action string, fn func(cfg *Config, arg string) (string, error)) {
	customBackendActionsMu.Lock()
	defer customBackendActionsMu.Unlock()
	customBackendActions[action] = fn
}

func runCustomBackendAction(cfg *Config, action, arg string) (string, error, bool) {
	customBackendActionsMu.RLock()
	fn, ok := customBackendActions[action]
	customBackendActionsMu.RUnlock()
	if ok && fn != nil {
		msg, err := fn(cfg, arg)
		return msg, err, true
	}
	return "", nil, false
}

// Do runs one action and returns a message for the footer.
func (b *realBackend) Do(action, arg string) (string, error) {
	defer b.Refresh()
	cfg := b.Config()
	if run, ok := backendActions[action]; ok {
		return run(b, &cfg, arg)
	}
	if msg, err, ok := runCustomBackendAction(&cfg, action, arg); ok {
		return msg, err
	}
	return "", fmt.Errorf("unknown action %q", action)
}

// The actions, one method each (see backendActions). cfg is a copy of the
// current settings; an action that changes it saves it itself.

func (b *realBackend) doStart(cfg *Config, _ string) (string, error) {
	var log bytes.Buffer
	problems := repairInstallation(cfg, &log)
	if err := startServiceVerified(cfg); err != nil {
		return "", err
	}
	msg := "CloudVault is running at " + getLocalWebURL(cfg.ListenAddr) + "."
	if len(problems) > 0 {
		msg += " Note: " + problems[0].Error()
	}
	return msg, nil
}

func (b *realBackend) doStop(cfg *Config, _ string) (string, error) {
	if stopped, err := stopServiceQuiet(cfg); err != nil {
		return "", err
	} else if !stopped {
		return "", fmt.Errorf("CloudVault still answers on %s: it is not stopped", formatListenAddr(cfg.ListenAddr))
	}
	return "CloudVault stopped. Startup at boot is unchanged.", nil
}

func (b *realBackend) doStopForExit(cfg *Config, _ string) (string, error) {
	// The next launch starts the service and the tray again.
	if err := os.WriteFile(resumeMarkerPath(), []byte(time.Now().Format(time.RFC3339)+"\n"), 0600); err != nil {
		return "", fmt.Errorf("could not remember to restart CloudVault on the next launch: %w", err)
	}
	stopTray()
	if stopped, err := stopServiceQuiet(cfg); err != nil {
		return "", err
	} else if !stopped {
		return "", errors.New("the service may still be running; check it with: systemctl status cloudvault")
	}
	return "CloudVault is stopped.", nil
}

func (b *realBackend) doRestart(cfg *Config, arg string) (string, error) {
	err := selfRestart(cfg)
	if err == nil {
		return "CloudVault restarted.", nil
	}
	if !errors.Is(err, errNoSelfRestart) {
		return "", fmt.Errorf("restart failed: %w", err)
	}
	if !sudoReady() {
		// The model asks for the password and continues with actRestartSudo.
		return "", errRestartNeedsSudo
	}
	return b.doRestartSudo(cfg, arg)
}

func (b *realBackend) doRestartSudo(cfg *Config, _ string) (string, error) {
	if err := runPrivileged("systemctl", "restart", "cloudvault"); err != nil {
		return "", fmt.Errorf("restart failed: %w", err)
	}
	return "CloudVault restarted.", nil
}

func (b *realBackend) doStartup(cfg *Config, _ string) (string, error) {
	return setStartupEnabled(cfg, !getCloudVaultServiceStatus().Enabled)
}

func (b *realBackend) doOpenWeb(cfg *Config, _ string) (string, error) {
	if !cfg.WebappEnabled {
		return "", errors.New("the web app is disabled; enable it in Settings ([15]) first")
	}
	if online, _ := checkCloudVaultStatus(cfg.ListenAddr); !online {
		return "", errors.New("CloudVault is not running; start it with [3] Start the Server first")
	}
	u := getLocalWebURL(cfg.ListenAddr)
	if err := openURLInBrowser(u); err != nil {
		return "", fmt.Errorf("could not open a browser (%v); open %s yourself", err, u)
	}
	return "Opened " + u + " in the browser.", nil
}

func (b *realBackend) doTSEnabled(cfg *Config, _ string) (string, error) {
	cfg.TailscaleEnabled = !cfg.TailscaleEnabled
	return b.saveTailscale(cfg, false, onOffWord("Tailscale", cfg.TailscaleEnabled))
}

func (b *realBackend) doTSHTTPS(cfg *Config, _ string) (string, error) {
	cfg.TailscaleHTTPS = !cfg.TailscaleHTTPS
	what := "HTTPS with automatic certificates enabled"
	if !cfg.TailscaleHTTPS {
		what = "HTTP mode (port 80) enabled"
	}
	return b.saveTailscale(cfg, false, what)
}

func (b *realBackend) doTSResetNode(cfg *Config, _ string) (string, error) {
	_, err := syncTailscaleWithRunningServer(cfg, true)
	if errors.Is(err, errServiceDown) {
		err = resetEmbeddedTailscaleState()
	}
	if err != nil {
		return "", err
	}
	return "This device was forgotten. Log in again with [1].", nil
}

func (b *realBackend) doTSLogin(cfg *Config, arg string) (string, error) {
	if err := startServiceLogin(cfg, arg == "force"); err != nil {
		return "", err
	}
	return "", nil
}

func (b *realBackend) doTSLoginStop(cfg *Config, _ string) (string, error) {
	_, _, err := callService(cfg, http.MethodPost, "/api/system/tailscale/login", map[string]bool{"cancel": true}, 10*time.Second)
	if err != nil {
		return "", err
	}
	return "Login cancelled. The saved settings were not changed.", nil
}

func (b *realBackend) doTSOpenedLink(cfg *Config, _ string) (string, error) {
	_, _, err := callService(cfg, http.MethodPost, "/api/system/tailscale/login", map[string]bool{"opened_link": true}, 5*time.Second)
	return "", err
}

func (b *realBackend) doTrashEmpty(cfg *Config, _ string) (string, error) {
	return emptyTrash(cfg)
}

func (b *realBackend) doResetAll(cfg *Config, _ string) (string, error) {
	_, _, err := callService(cfg, http.MethodPost, "/api/system/reset", map[string]any{}, 30*time.Second)
	switch {
	case err == nil:
	case errors.Is(err, errServiceDown):
		if lerr := resetAllSettingsFiles(); lerr != nil {
			return "", lerr
		}
	default:
		return "", fmt.Errorf("nothing was reset: %w", err)
	}
	invalidateTailscaleCache()
	return "All settings were reset.", nil
}

func (b *realBackend) doFirewallOpen(cfg *Config, _ string) (string, error) {
	subnets, err := firewallAllowPort(listenPort(cfg.ListenAddr))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("Port %s allowed from your home network: %s.", listenPort(cfg.ListenAddr), strings.Join(subnets, ", ")), nil
}

func (b *realBackend) doFirewallShut(cfg *Config, _ string) (string, error) {
	removed, err := firewallBlockPort(listenPort(cfg.ListenAddr))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("Port %s blocked (%d firewall rule(s) removed).", listenPort(cfg.ListenAddr), len(removed)), nil
}

func (b *realBackend) doDebug(cfg *Config, _ string) (string, error) {
	on := !(cfg.Debug || IsVerboseDebug())
	SetVerboseDebug(on)
	cfg.Debug = on
	if err := saveConfig(cfg); err != nil {
		return "", fmt.Errorf("could not save the debug setting: %w", err)
	}
	syncDebugWithRunningServer(on)
	return onOffWord("Verbose debug mode", on), nil
}

func onOffWord(what string, on bool) string {
	if on {
		return what + " enabled."
	}
	return what + " disabled."
}

// saveTailscale saves Tailscale settings and sends them to the running service.
func (b *realBackend) saveTailscale(cfg *Config, resetNode bool, what string) (string, error) {
	if err := saveConfig(cfg); err != nil {
		return "", fmt.Errorf("could not save the settings: %w", err)
	}
	_, err := syncTailscaleWithRunningServer(cfg, resetNode)
	return what + " " + appliedText(err), nil
}

// appliedText says how a saved change reached the running service.
func appliedText(err error) string {
	switch {
	case err == nil:
		return "Applied."
	case errors.Is(err, errServiceDown):
		return "Saved; it applies when the service starts."
	}
	return "Saved, but the running service was not updated: " + err.Error()
}

// settingAppliers maps every setting understood by SetConfig to the method
// that validates, saves and applies it.
var settingAppliers = map[string]func(b *realBackend, cfg *Config, key, value string) (string, error){
	setPassword:         (*realBackend).applyPassword,
	setStorage:          (*realBackend).applyStorage,
	setListen:           (*realBackend).applyListen,
	setStorageLimit:     (*realBackend).applyStorageLimit,
	setDiskReserve:      (*realBackend).applyDiskReserve,
	setTrashTTL:         (*realBackend).applyTrashTTL,
	setHardwareAccel:    (*realBackend).applyHardwareAccel,
	setIgnoreJunk:       (*realBackend).applyIgnoreJunk,
	setWebapp:           (*realBackend).applyWebapp,
	setTSKey:            (*realBackend).applyTSKey,
	setTSKeyReplace:     (*realBackend).applyTSKey,
	setTSHostname:       (*realBackend).applyTSHostname,
	setUploadWorkers:    (*realBackend).applyUploadWorkers,
	setTerminalPageGap:  (*realBackend).applyTerminalPageGap,
	setPageSectionGap:   (*realBackend).applyPageSectionGap,
	setSectionGap:       (*realBackend).applySectionGap,
	setSectionOptionGap: (*realBackend).applySectionOptionGap,
	setColorPalette:     (*realBackend).applyColorPalette,
}

// SetConfig validates, saves and applies one setting.
func (b *realBackend) SetConfig(key, value string) (string, error) {
	defer b.Refresh()
	cfg := b.Config()
	value = strings.TrimSpace(value)
	apply, ok := settingAppliers[key]
	if !ok {
		return "", fmt.Errorf("unknown setting %q", key)
	}
	return apply(b, &cfg, key, value)
}

// saveSettings saves cfg; the error is the one the dashboard shows.
func saveSettings(cfg *Config) error {
	if err := saveConfig(cfg); err != nil {
		return fmt.Errorf("could not save the settings: %w", err)
	}
	return nil
}

// parseOnOff reads an on/off setting: on, true, 1, yes or off, false, 0, no.
func parseOnOff(value string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "on", "true", "1", "yes":
		return true, nil
	case "off", "false", "0", "no":
		return false, nil
	}
	return false, errors.New("choose on or off")
}

// The settings, one method each (see settingAppliers). value is already
// trimmed; key tells setTSKey and setTSKeyReplace apart.

func (b *realBackend) applyPassword(cfg *Config, _, value string) (string, error) {
	if value == "" {
		return "", errors.New("the password cannot be empty")
	}
	cfg.MasterPassword = value
	if err := saveSettings(cfg); err != nil {
		return "", err
	}
	return "Master password saved. Restart the service (r) so it uses the new one.", nil
}

func (b *realBackend) applyStorage(cfg *Config, _, value string) (string, error) {
	if value == "" {
		return "", errors.New("enter a folder")
	}
	dir := resolveStorageDir(value)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return "", fmt.Errorf("could not create %s: %w", dir, err)
	}
	cfg.StorageDir, cfg.TrashDir = dir, filepath.Join(dir, ".trash")
	if err := os.MkdirAll(cfg.TrashDir, 0755); err != nil {
		return "", fmt.Errorf("could not create the trash folder: %w", err)
	}
	if err := saveSettings(cfg); err != nil {
		return "", err
	}
	return "Storage directory set to " + dir + ". Restart the service (r) to use it.", nil
}

func (b *realBackend) applyListen(cfg *Config, _, value string) (string, error) {
	_, port, err := net.SplitHostPort(value)
	if p, perr := strconv.Atoi(port); err != nil || perr != nil || p < 1 || p > 65535 {
		return "", errors.New("use host:port, e.g. 0.0.0.0:8080 (local network) or 127.0.0.1:8080 (this computer only)")
	}
	old := cfg.ListenAddr
	cfg.ListenAddr = value
	if err := saveSettings(cfg); err != nil {
		return "", err
	}
	msg := "Listen address set to " + value + ". Restart the service (r) to use it."
	if op, np := listenPort(old), listenPort(value); op != np && op != "" {
		msg += fmt.Sprintf(" The port changed (%s → %s): allow the new port in [5] Local Network Access → [2].", op, np)
	}
	return msg, nil
}

func (b *realBackend) applyStorageLimit(cfg *Config, _, value string) (string, error) {
	mb, err := config.ParseSizeMB(value)
	if err != nil {
		return "", err
	}
	if mb > 0 {
		facts, err := b.SpaceFacts()
		if err != nil {
			return "", err
		}
		// Below what is stored is allowed (the dashboard warned); out of
		// range is not.
		if err := config.CheckStorageLimit(mb, cfg.DiskReserveMB, facts); err != nil {
			return "", err
		}
	}
	cfg.StorageLimitMB = mb
	if err := saveSettings(cfg); err != nil {
		return "", err
	}
	if mb == 0 {
		return fmt.Sprintf("Max Storage: the folder may use the free disk space minus the %s reserve.", config.FormatMB(cfg.DiskReserveMB)), nil
	}
	return fmt.Sprintf("Storage limit set to %s.", config.FormatMB(mb)), nil
}

func (b *realBackend) applyDiskReserve(cfg *Config, _, value string) (string, error) {
	mb, err := config.ParseSizeMB(value)
	if err != nil {
		return "", err
	}
	facts, err := b.SpaceFacts()
	if err != nil {
		return "", err
	}
	if err := config.CheckReserve(mb, facts); err != nil {
		return "", err
	}
	cfg.DiskReserveMB = mb
	if err := saveSettings(cfg); err != nil {
		return "", err
	}
	return fmt.Sprintf("Reserve set to %s of free disk space.", config.FormatMB(mb)), nil
}

func (b *realBackend) applyTrashTTL(cfg *Config, _, value string) (string, error) {
	days, err := strconv.Atoi(value)
	if err != nil || days <= 0 {
		return "", errors.New("enter a whole number of days, e.g. 30")
	}
	cfg.TrashTTLDays = days
	if err := saveSettings(cfg); err != nil {
		return "", err
	}
	return fmt.Sprintf("Trash retention set to %d days.", days), nil
}

func (b *realBackend) applyHardwareAccel(cfg *Config, _, value string) (string, error) {
	if !isValidHardwareAccel(value) {
		return "", errors.New("choose auto, cpu, or an available GPU encoder")
	}
	norm := normalizeHardwareAccel(value)
	cfg.HardwareAccel = norm
	if err := saveSettings(cfg); err != nil {
		return "", err
	}
	return fmt.Sprintf("Video transcoding set to %s.", describeHardwareAccelFull(norm)), nil
}

func (b *realBackend) applyIgnoreJunk(cfg *Config, _, value string) (string, error) {
	on, err := parseOnOff(value)
	if err != nil {
		return "", err
	}
	cfg.IgnoreOSJunk = on
	if err := saveSettings(cfg); err != nil {
		return "", err
	}
	if on {
		return "Junk file filter is ON: junk files are hidden and dropped on upload.", nil
	}
	return "Junk file filter is OFF: junk files are stored and shown like any other file.", nil
}

func (b *realBackend) applyWebapp(cfg *Config, _, value string) (string, error) {
	on, err := parseOnOff(value)
	if err != nil {
		return "", err
	}
	cfg.WebappEnabled = on
	if online, _ := checkCloudVaultStatus(cfg.ListenAddr); online {
		_, _, err := callService(cfg, http.MethodPost, "/api/system/settings", map[string]bool{"webapp_enabled": on}, 5*time.Second)
		if err != nil {
			return "", fmt.Errorf("could not update web app setting: %w", err)
		}
	} else {
		if err := saveSettings(cfg); err != nil {
			return "", err
		}
	}
	if on {
		return "Web app is ON: web application is available in the browser.", nil
	}
	return "Web app is OFF: web UI is disabled; API and VaultDrive continue to work.", nil
}

func (b *realBackend) applyTSKey(cfg *Config, key, value string) (string, error) {
	if value == "" {
		return "", errors.New("paste a key, or type clear to remove the saved one")
	}
	if strings.EqualFold(value, "clear") {
		cfg.TailscaleAuthKey = ""
		return b.saveTailscale(cfg, false, "Auth key cleared.")
	}
	cfg.TailscaleAuthKey = value
	cfg.TailscaleEnabled = true
	return b.saveTailscale(cfg, key == setTSKeyReplace, "Auth key saved; embedded Tailscale enabled.")
}

func (b *realBackend) applyTSHostname(cfg *Config, _, value string) (string, error) {
	full, err := normalizeHostname(value)
	if err != nil {
		return "", err
	}
	cfg.TailscaleHostname = full
	if err := saveSettings(cfg); err != nil {
		return "", err
	}
	saved, serr := syncTailscaleWithRunningServer(cfg, false)
	if saved != "" {
		full = saved
	}
	msg := "Hostname set to " + full + ". "
	if serr == nil {
		msg += "The node restarted with it."
	} else {
		msg += "It applies when the node restarts."
	}
	return msg + ` If the name is taken in your tailnet, Tailscale adds "-1".`, nil
}

func (b *realBackend) applyUploadWorkers(cfg *Config, _, value string) (string, error) {
	trimmed := strings.ToLower(strings.TrimSpace(value))
	profile := system.EvaluateSystem(cfg.StorageDir)
	if trimmed == "auto" {
		cfg.UploadWorkersMode = config.UploadWorkersModeAuto
		cfg.UploadWorkers = profile.OptimalWorkers
		if err := saveSettings(cfg); err != nil {
			return "", err
		}
		return fmt.Sprintf("Upload workers set to Auto (%d workers evaluated).", profile.OptimalWorkers), nil
	}

	n, err := strconv.Atoi(trimmed)
	if err != nil {
		return "", errors.New("enter a whole number, e.g. 4")
	}
	val, err := config.ValidateUploadWorkers(n, profile.CeilingWorkers)
	if err != nil {
		return "", err
	}
	cfg.UploadWorkersMode = config.UploadWorkersModeManual
	cfg.UploadWorkers = val
	if err := saveSettings(cfg); err != nil {
		return "", err
	}
	return fmt.Sprintf("Upload workers set to %d.", val), nil
}

func (b *realBackend) applyTerminalPageGap(cfg *Config, _, value string) (string, error) {
	n, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil || n < btTerminalPageGapMin || n > btTerminalPageGapMax {
		return "", fmt.Errorf("choose a space between %d and %d", btTerminalPageGapMin, btTerminalPageGapMax)
	}
	cfg.TerminalPageGap = config.IntPtr(n)
	if err := saveSettings(cfg); err != nil {
		return "", err
	}
	btTerminalPageGap = n
	if n == 1 {
		return "Terminal-to-page space set to 1 space.", nil
	}
	return fmt.Sprintf("Terminal-to-page space set to %d spaces.", n), nil
}

func (b *realBackend) applyPageSectionGap(cfg *Config, _, value string) (string, error) {
	n, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil || n < btPageSectionGapMin || n > btPageSectionGapMax {
		return "", fmt.Errorf("choose a space between %d and %d", btPageSectionGapMin, btPageSectionGapMax)
	}
	cfg.PageSectionGap = config.IntPtr(n)
	if err := saveSettings(cfg); err != nil {
		return "", err
	}
	btPageSectionGap = n
	if n == 1 {
		return "Page-to-section space set to 1 space.", nil
	}
	return fmt.Sprintf("Page-to-section space set to %d spaces.", n), nil
}

func (b *realBackend) applySectionGap(cfg *Config, _, value string) (string, error) {
	n, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil || n < btSectionGapMin || n > btSectionGapMax {
		return "", fmt.Errorf("choose a section gap between %d and %d spaces", btSectionGapMin, btSectionGapMax)
	}
	cfg.SectionGap = config.IntPtr(n)
	if err := saveSettings(cfg); err != nil {
		return "", err
	}
	btSectionPadding = n
	btSectionGap = n
	if n == 1 {
		return "Section gap set to 1 space.", nil
	}
	return fmt.Sprintf("Section gap set to %d spaces.", n), nil
}

func (b *realBackend) applySectionOptionGap(cfg *Config, _, value string) (string, error) {
	n, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil || n < btSectionOptionGapMin || n > btSectionOptionGapMax {
		return "", fmt.Errorf("choose a space between %d and %d", btSectionOptionGapMin, btSectionOptionGapMax)
	}
	cfg.SectionOptionGap = config.IntPtr(n)
	if err := saveSettings(cfg); err != nil {
		return "", err
	}
	btSectionOptionGap = n
	if n == 1 {
		return "Section-to-option space set to 1 space.", nil
	}
	return fmt.Sprintf("Section-to-option space set to %d spaces.", n), nil
}

func (b *realBackend) applyColorPalette(cfg *Config, _, value string) (string, error) {
	norm := config.NormalizeColorPalette(value)
	cfg.ColorPalette = norm
	if err := saveSettings(cfg); err != nil {
		return "", err
	}
	p := btLookupPalette(norm)
	btApplyPalette(p)
	return fmt.Sprintf("Color theme set to %s.", p.Name), nil
}

// ---------------------------------------------------------------------------
// Service control without terminal output
// ---------------------------------------------------------------------------

// stopServiceQuiet stops the service (never disabling startup at boot) and
// reports whether CloudVault stopped answering.
func stopServiceQuiet(cfg *Config) (bool, error) {
	if err := runPrivileged("systemctl", "stop", "cloudvault"); err != nil {
		return false, fmt.Errorf("systemctl stop failed: %w", err)
	}
	killLingeringServerProcesses()
	time.Sleep(500 * time.Millisecond)
	online, _ := checkCloudVaultStatus(cfg.ListenAddr)
	return !online, nil
}

// setStartupEnabled turns start-at-boot on or off (installing the unit first
// when needed).
func setStartupEnabled(cfg *Config, on bool) (string, error) {
	if !on {
		if err := runPrivileged("systemctl", "disable", "cloudvault"); err != nil {
			return "", fmt.Errorf("could not disable the startup service: %w", err)
		}
		return "Startup service OFF: CloudVault will not start at boot.", nil
	}
	if _, err := os.Stat(serviceUnitPath); err != nil {
		if err := createAndInstallSystemdUnit(cfg, io.Discard); err != nil {
			return "", fmt.Errorf("could not install the service: %w", err)
		}
	}
	if err := runPrivileged("systemctl", "enable", "cloudvault"); err != nil {
		return "", fmt.Errorf("could not enable the startup service: %w", err)
	}
	return "Startup service ON: CloudVault starts at boot.", nil
}

// emptyTrash deletes everything in the trash for good. A running server does
// it itself, so it cannot be moving a file into the trash at the same moment;
// without one the files are removed directly.
func emptyTrash(cfg *Config) (string, error) {
	before, _ := measureVault(cfg)
	_, _, err := callService(cfg, http.MethodDelete, "/api/fs/trash?all=true", nil, 5*time.Minute)
	switch {
	case err == nil:
	case errors.Is(err, errServiceDown):
		if ferr := emptyTrashFiles(cfg); ferr != nil {
			return "", ferr
		}
	default:
		return "", fmt.Errorf("the trash was not emptied: %w", err)
	}
	if before.TrashCount == 0 {
		return "The trash was already empty.", nil
	}
	return fmt.Sprintf("Trash emptied: %d items (%s) deleted for good.", before.TrashCount, btBytes(before.TrashBytes)), nil
}
