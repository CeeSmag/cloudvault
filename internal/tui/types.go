package tui

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"

	"cloudvault/internal/config"
	"cloudvault/internal/diag"
	"cloudvault/internal/storage"
	"cloudvault/internal/system"
	"cloudvault/internal/tailscale"
	"cloudvault/internal/tray"
)

type Config = config.Config
type LogEntry = diag.LogEntry
type LogLevel = diag.LogLevel
type DoctorReport = diag.DoctorReport
type DoctorCheckItem = diag.DoctorCheckItem
type ActiveStreamInfo = diag.ActiveStreamInfo
type ActiveOptimizeInfo = diag.ActiveOptimizeInfo
type FirewallState = system.FirewallState
type fwState = system.FirewallState
type FirewallRule = system.FirewallRule
type fwRule = system.FirewallRule
type TrashItem = storage.TrashItem

const (
	LevelDebug = diag.LevelDebug
	LevelInfo  = diag.LevelInfo
	LevelWarn  = diag.LevelWarn
	LevelError = diag.LevelError

	tsStateRunning          = tailscale.StateRunning
	tsStateNeedsLogin       = tailscale.StateNeedsLogin
	tsStateNeedsMachineAuth = tailscale.StateNeedsMachineAuth
	tailscaleHostnamePrefix = tailscale.DefaultHostnamePrefix
	defaultListenAddr       = config.DefaultListenAddr
)

var GlobalLogBuffer = diag.GlobalLogBuffer

var (
	loadConfig           = config.LoadConfig
	saveConfig           = config.SaveConfig
	defaultConfig        = config.DefaultConfig
	configFilePath       = config.ConfigFilePath
	resolveStorageDir    = config.ResolveStorageDir
	normalizeHostname    = config.NormalizeHostname
	getUserHome          = config.GetUserHome
	IsVerboseDebug       = diag.IsVerboseDebug
	SetVerboseDebug      = diag.SetVerboseDebug
	stopTrayProcesses    = tray.StopTrayProcesses
	removeTrayAutostart  = tray.RemoveAutostart
	hasGraphicalSession  = tray.HasGraphicalSession
	installTrayAutostart = tray.InstallAutostart
	startTrayNow         = tray.StartTrayNow
	trayAutostartPath    = tray.AutostartPath
	desktopExecQuote     = tray.DesktopExecQuote
	readFirewall         = system.ReadFirewall
	listenPort           = system.ListenPort
	listensOnNetwork     = system.ListensOnNetwork
	firewallAllowPort    = system.FirewallAllowPort
	firewallBlockPort    = system.FirewallBlockPort
	renderQR             = tailscale.RenderQR
	errHostnameEmpty     = config.ErrHostnameEmpty
	Version              = config.Version
	Commit               = config.Commit
)

func UseLegacyDashboard(flagSet bool, cfg *Config) bool {
	return flagSet || (cfg != nil && cfg.LegacyTUI)
}

var useLegacyDashboard = UseLegacyDashboard

func RunBubbleDashboard(cfg *Config) {
	runBubbleDashboard(cfg)
}

func RunInteractiveDashboard(cfg *Config) {
	runInteractiveDashboard(cfg)
}

func LaunchChecks(cfg *Config, out io.Writer) {
	launchChecks(cfg, out)
}

func InstallOrEnableSystemdService(cfg *Config) {
	installOrEnableSystemdService(cfg)
}

func formatListenAddr(addr string) string {
	if strings.HasPrefix(addr, ":") {
		return "localhost" + addr
	}
	return addr
}

func dialListenAddr(addr string) string {
	host, port, err := net.SplitHostPort(strings.TrimSpace(addr))
	if err != nil {
		if strings.HasPrefix(addr, ":") {
			return "127.0.0.1" + addr
		}
		return addr
	}
	switch host {
	case "", "0.0.0.0", "::", "localhost":
		host = "127.0.0.1"
	}
	return net.JoinHostPort(host, port)
}

func getTailscaleStateDir() string {
	return filepath.Join(getUserHome(), ".config", "cloudvault-tsnet")
}

func resetEmbeddedTailscaleState() error {
	return os.RemoveAll(getTailscaleStateDir())
}

func resetAllSettingsFiles() error {
	paths := []string{getTailscaleStateDir()}
	home := getUserHome()
	if home != "" && home != "/home" {
		paths = append(paths,
			filepath.Join(home, ".config", "couldvault-config.json"),
			filepath.Join(home, ".config", "cloudvault-config.json"))
	}
	if p := configFilePath(); !contains(paths, p) {
		paths = append(paths, p)
	}
	var errs []error
	for _, p := range paths {
		if err := os.RemoveAll(p); err != nil && !os.IsNotExist(err) {
			errs = append(errs, fmt.Errorf("could not delete %s: %w", p, err))
		}
	}
	return errors.Join(errs...)
}

func listTrashItems() ([]TrashItem, error) {
	cfg := loadConfig()
	trashDir := cfg.TrashDir
	if trashDir == "" {
		trashDir = filepath.Join(resolveStorageDir(cfg.StorageDir), ".trash")
	}
	entries, err := os.ReadDir(trashDir)
	if err != nil {
		return nil, err
	}
	var items []TrashItem
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".meta.json") {
			manifestPath := filepath.Join(trashDir, entry.Name())
			data, err := os.ReadFile(manifestPath)
			if err != nil {
				continue
			}
			var item TrashItem
			if err := json.Unmarshal(data, &item); err == nil {
				items = append(items, item)
			}
		}
	}
	return items, nil
}

func qrFits(lines []string, cols, rows, reserve int) bool {
	if len(lines) == 0 {
		return false
	}
	return TextWidth(lines[0])+2 <= cols && len(lines)+reserve <= rows
}

func describeMB(mb int64) string {
	if mb%1024 == 0 {
		return fmt.Sprintf("%d GB", mb/1024)
	}
	return fmt.Sprintf("%d MB", mb)
}

func describeConfiguredUpload(cfg *Config) string {
	if cfg.MaxUploadMB > 0 {
		return fmt.Sprintf("%d MB", cfg.MaxUploadMB)
	}
	if cfg.DiskReserveMB <= 0 {
		return "Unlimited (free space)"
	}
	return fmt.Sprintf("Unlimited (free − %s)", describeMB(cfg.DiskReserveMB))
}

func firewallSummary(st fwState, port string) string {
	switch {
	case !st.Installed:
		return fmt.Sprintf("%sno ufw firewall on this PC: port %s is not blocked%s", colMuted, port, ansiReset)
	case !st.Enabled:
		return fmt.Sprintf("%sufw is installed but turned off: port %s is not blocked%s", colYellow, port, ansiReset)
	case len(st.Allowed) == 0:
		return fmt.Sprintf("%sport %s BLOCKED: other devices cannot connect%s", colRed, port, ansiReset)
	}
	var from []string
	anywhere := false
	for _, r := range st.Allowed {
		if r.Anywhere() {
			anywhere = true
		}
		src := r.Source
		if r.Anywhere() {
			src = "anywhere"
		}
		if !contains(from, src) {
			from = append(from, src)
		}
	}
	s := fmt.Sprintf("%sport %s ALLOWED from %s%s", colNeonGreen, port, strings.Join(from, ", "), ansiReset)
	if anywhere {
		s += fmt.Sprintf("\n                   %s⚠ \"anywhere\" includes any network this PC joins (e.g. public Wi-Fi)%s", colYellow, ansiReset)
	}
	return s
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
