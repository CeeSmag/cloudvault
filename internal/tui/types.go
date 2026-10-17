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
	Version              = config.Version
	Commit               = config.Commit
)

// DashboardOption configures how the dashboard starts.
type DashboardOption func(*dashboardOptions)

type dashboardOptions struct {
	initialView btView
}

// WithLiveLogs starts the dashboard directly on the live streaming activity and event log.
func WithLiveLogs() DashboardOption {
	return func(o *dashboardOptions) {
		o.initialView = btViewLogs
	}
}

func RunBubbleDashboard(cfg *Config, opts ...DashboardOption) {
	var opt dashboardOptions
	for _, fn := range opts {
		fn(&opt)
	}
	runBubbleDashboard(cfg, opt.initialView)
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

type TranscodeDevice = storage.TranscodeDevice

var (
	detectAvailableDevices     = storage.DetectAvailableTranscodeDevices
	buildVideoTranscodingCheck = diag.BuildVideoTranscodingCheck
)

func availableManualDevices() []TranscodeDevice {
	devs := detectAvailableDevices()
	hasCPU := false
	out := make([]TranscodeDevice, 0, len(devs)+1)
	for _, d := range devs {
		if d.ID == "cpu" {
			hasCPU = true
		}
		out = append(out, d)
	}
	if !hasCPU {
		out = append(out, TranscodeDevice{
			ID:         "cpu",
			Name:       "CPU",
			Vendor:     "CPU",
			Kind:       "CPU",
			Encoder:    "cpu",
			Detail:     "Universal software encoding (libx264)",
			IsDiscrete: false,
		})
	}
	return out
}

func isValidHardwareAccel(mode string) bool {
	return config.IsValidHardwareAccel(mode)
}

func normalizeHardwareAccel(mode string) string {
	return config.NormalizeHardwareAccel(mode)
}

func hardwareAccelShortName(mode string) string {
	devs := availableManualDevices()
	norm := normalizeHardwareAccel(mode)
	if norm == "auto" {
		return storage.ResolveTranscodeDeviceFromList("auto", devs).Device.Name
	}
	if norm == "cpu" {
		return "CPU"
	}
	res := storage.ResolveTranscodeDeviceFromList(norm, devs)
	if !res.Fallback {
		return res.Device.Name
	}
	switch norm {
	case "nvidia-dgpu", "nvidia", "nvenc":
		return "Nvidia dGPU"
	case "amd-dgpu":
		return "AMD dGPU"
	case "amd-igpu", "amd":
		return "AMD iGPU"
	case "intel-dgpu":
		return "Intel dGPU"
	case "intel-igpu", "intel", "qsv", "vaapi":
		return "Intel iGPU"
	default:
		return res.Device.Name
	}
}

func describeHardwareAccelFull(mode string) string {
	norm := normalizeHardwareAccel(mode)
	name := hardwareAccelShortName(norm)
	if norm == "auto" {
		return "Auto - " + name
	}
	return "Manual - " + name
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
