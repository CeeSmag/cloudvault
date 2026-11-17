package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"cloudvault/internal/config"
	"cloudvault/internal/diag"
	"cloudvault/internal/storage/junk"
	"cloudvault/internal/tailscale"
)

// HealthSummary provides a concise, high-speed status report for UI widgets, plasmoids, and monitoring.
type HealthSummary struct {
	Timestamp  string `json:"timestamp"`
	CloudVault struct {
		Online           bool    `json:"online"`
		PID              int     `json:"pid"`
		Uptime           string  `json:"uptime"`
		UptimeSeconds    int64   `json:"uptime_seconds"`
		ListenAddr       string  `json:"listen_addr"`
		StorageDir       string  `json:"storage_dir"`
		DiskFreeGB       float64 `json:"disk_free_gb"`
		DiskTotalGB      float64 `json:"disk_total_gb"`
		DiskUsagePercent float64 `json:"disk_usage_percent"`
	} `json:"cloudvault"`
	Tailscale struct {
		Enabled      bool   `json:"enabled"`
		Connected    bool   `json:"connected"`
		Mode         string `json:"mode"`
		Hostname     string `json:"hostname"`
		MagicDNS     string `json:"magic_dns"`
		IP           string `json:"ip"`
		ServeURL     string `json:"serve_url"`
		HTTPSEnabled bool   `json:"https_enabled"`
		AuthURL      string `json:"auth_url,omitempty"`
	} `json:"tailscale"`
	Health struct {
		Status       string                 `json:"status"` // "HEALTHY", "DEGRADED", "ERROR"
		ScorePercent int                    `json:"score_percent"`
		ChecksPassed int                    `json:"checks_passed"`
		ChecksTotal  int                    `json:"checks_total"`
		Checks       []diag.DoctorCheckItem `json:"checks"`
	} `json:"health"`
	Errors struct {
		Count       int             `json:"count"`
		HasCritical bool            `json:"has_critical"`
		Recent      []diag.LogEntry `json:"recent"`
	} `json:"errors"`
	Metrics struct {
		HeapAllocMB float64 `json:"heap_alloc_mb"`
		SysRAMMB    float64 `json:"sys_ram_mb"`
		Goroutines  int     `json:"goroutines"`
	} `json:"metrics"`
}

// GetHealthSummary generates a fast, consolidated system health report.
func (s *Server) GetHealthSummary() HealthSummary {
	var summary HealthSummary
	summary.Timestamp = time.Now().Format(time.RFC3339)

	cfg := s.config()

	// 1. CloudVault Core
	summary.CloudVault.Online = true
	summary.CloudVault.PID = os.Getpid()
	uptimeDuration := time.Since(s.startTime).Round(time.Second)
	summary.CloudVault.Uptime = uptimeDuration.String()
	summary.CloudVault.UptimeSeconds = int64(uptimeDuration.Seconds())
	summary.CloudVault.ListenAddr = config.FormatListenAddr(cfg.ListenAddr)
	summary.CloudVault.StorageDir = s.storage.RootDir()

	var stat syscall.Statfs_t
	if err := syscall.Statfs(s.storage.RootDir(), &stat); err == nil && stat.Blocks > 0 {
		total := stat.Blocks * uint64(stat.Bsize)
		free := stat.Bavail * uint64(stat.Bsize)
		totGB := float64(total) / (1024 * 1024 * 1024)
		freeGB := float64(free) / (1024 * 1024 * 1024)
		summary.CloudVault.DiskTotalGB = math.Round(totGB*10) / 10
		summary.CloudVault.DiskFreeGB = math.Round(freeGB*10) / 10
		used := float64(total - free)
		summary.CloudVault.DiskUsagePercent = math.Round((used/float64(total))*1000) / 10
	}

	// 2. Tailscale
	var tsInfo tailscale.LiveInfo
	if s.tailscale != nil {
		tsInfo = s.tailscale.Status()
	} else {
		tsInfo = tailscale.LiveInfo{
			IP:           "Disabled",
			MagicDNS:     "Not enabled",
			BackendState: tailscale.StateStopped,
			PeersList:    []string{},
		}
	}
	summary.Tailscale.Enabled = cfg.TailscaleEnabled
	summary.Tailscale.Connected = tsInfo.Connected
	summary.Tailscale.Mode = "embedded"
	summary.Tailscale.Hostname = cfg.TailscaleHostname
	summary.Tailscale.MagicDNS = tsInfo.MagicDNS
	summary.Tailscale.IP = tsInfo.IP
	summary.Tailscale.ServeURL = tsInfo.ServeURL
	summary.Tailscale.HTTPSEnabled = cfg.TailscaleHTTPS
	summary.Tailscale.AuthURL = tsInfo.AuthURL

	// 3. Overall Health & Doctor Checks
	doc := diag.RunCloudVaultDoctor(cfg, s.storage)
	summary.Health.Status = string(doc.OverallStatus)
	summary.Health.Checks = doc.Checks
	summary.Health.ChecksTotal = len(doc.Checks)
	passed := 0
	for _, c := range doc.Checks {
		if c.Status == "PASS" {
			passed++
		}
	}
	summary.Health.ChecksPassed = passed
	if summary.Health.ChecksTotal > 0 {
		summary.Health.ScorePercent = int(float64(passed) / float64(summary.Health.ChecksTotal) * 100)
	} else {
		summary.Health.ScorePercent = 100
	}

	// 4. Errors & Diagnostics
	recentErrors := diag.GlobalLogBuffer.GetErrors(10)
	summary.Errors.Count = len(recentErrors)
	summary.Errors.Recent = recentErrors
	for _, errLog := range recentErrors {
		if errLog.Level == diag.LevelError {
			summary.Errors.HasCritical = true
			break
		}
	}

	// 5. Lightweight Metrics
	var mem runtime.MemStats
	runtime.ReadMemStats(&mem)
	summary.Metrics.HeapAllocMB = math.Round((float64(mem.HeapAlloc)/(1024*1024))*10) / 10
	summary.Metrics.SysRAMMB = math.Round((float64(mem.Sys)/(1024*1024))*10) / 10
	summary.Metrics.Goroutines = runtime.NumGoroutine()

	return summary
}

func sanitizeHealthSummaryForClient(s HealthSummary) HealthSummary {
	s.CloudVault.StorageDir = "/"
	s.CloudVault.PID = 0
	if s.CloudVault.ListenAddr != "" {
		s.CloudVault.ListenAddr = config.FormatListenAddr(s.CloudVault.ListenAddr)
	}

	var sanitizedChecks []diag.DoctorCheckItem
	for _, c := range s.Health.Checks {
		detail := c.Details
		if strings.Contains(detail, "/home/") || strings.Contains(detail, "/usr/") {
			if c.Status == "PASS" {
				detail = "Operational"
			} else {
				detail = "Check failed"
			}
		}
		if strings.Contains(detail, "PID") {
			detail = "Service is active and listening"
		}
		if strings.Contains(detail, "btrfs") || strings.Contains(detail, "ext4") || strings.Contains(detail, "xfs") {
			detail = "Storage is writable and healthy"
		}
		sanitizedChecks = append(sanitizedChecks, diag.DoctorCheckItem{
			Name:    c.Name,
			Status:  c.Status,
			Details: detail,
		})
	}
	s.Health.Checks = sanitizedChecks
	s.Errors.Recent = nil
	return s
}

func (s *Server) handleSystemHealth(w http.ResponseWriter, r *http.Request) {
	summary := s.GetHealthSummary()
	sanitized := sanitizeHealthSummaryForClient(summary)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(sanitized)
}

func (s *Server) handleSystemDebug(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost {
		var payload struct {
			Verbose *bool `json:"verbose"`
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err == nil && payload.Verbose != nil {
			diag.SetVerboseDebug(*payload.Verbose)
		} else {
			diag.SetVerboseDebug(!diag.IsVerboseDebug())
		}

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"success":       true,
			"verbose_debug": diag.IsVerboseDebug(),
		})
		return
	}

	cfg := s.config()
	report := diag.RunCloudVaultDoctor(cfg, s.storage)
	for i := range report.Checks {
		detail := report.Checks[i].Details
		if strings.Contains(detail, "/home/") || strings.Contains(detail, "/usr/") {
			if report.Checks[i].Status == "PASS" {
				report.Checks[i].Details = "Operational"
			} else {
				report.Checks[i].Details = "Check failed"
			}
		}
		if strings.Contains(detail, "PID") {
			report.Checks[i].Details = "Active and listening"
		}
		if strings.Contains(detail, "btrfs") || strings.Contains(detail, "ext4") || strings.Contains(detail, "xfs") {
			report.Checks[i].Details = "Storage is writable and healthy"
		}
		if strings.Contains(report.Checks[i].Error, "/home/") || strings.Contains(report.Checks[i].Error, "/usr/") {
			report.Checks[i].Error = ""
		}
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(report)
}

func (s *Server) handleSystemLogs(w http.ResponseWriter, r *http.Request) {
	limitStr := r.URL.Query().Get("limit")
	limit := 100
	if l, err := strconv.Atoi(limitStr); err == nil && l > 0 {
		limit = l
	}

	minLevel := diag.LogLevel(strings.ToUpper(r.URL.Query().Get("level")))
	if minLevel == "" {
		minLevel = diag.LevelDebug
	}

	category := r.URL.Query().Get("category")
	logs := diag.GlobalLogBuffer.GetEntries(limit, minLevel, category)

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"total": len(logs),
		"logs":  logs,
	})
}

func (s *Server) handleSystemLogsClear(w http.ResponseWriter, r *http.Request) {
	diag.GlobalLogBuffer.Clear()
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"success": true,
		"message": "Log buffer cleared",
	})
}

func (s *Server) handleSystemTailscale(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		cfg := s.config()
		info := s.tailscale.Status()
		active, loginErr := s.tailscaleLoginProgress()
		_ = json.NewEncoder(w).Encode(map[string]any{
			"enabled":            cfg.TailscaleEnabled,
			"connected":          info.Connected,
			"ip":                 info.IP,
			"magic_dns":          info.MagicDNS,
			"serve_url":          info.ServeURL,
			"serve_active":       info.ServeActive,
			"auth_url":           info.AuthURL,
			"hostname":           cfg.TailscaleHostname,
			"https_enabled":      cfg.TailscaleHTTPS,
			"has_auth_key":       cfg.TailscaleAuthKey != "",
			"backend_state":      info.BackendState,
			"login_name":         info.LoginName,
			"tailnet":            info.Tailnet,
			"peers_count":        info.PeersCount,
			"peers_list":         info.PeersList,
			"active_peers_count": info.ActivePeersCount,
			"active_peers_list":  info.ActivePeersList,
			"login_active":       active,
			"login_error":        loginErr,
			"login_method":       cfg.TailscaleLoginMethod,
			"rates_ready":        info.RatesReady,
			"rx_rate":            info.RxRate,
			"tx_rate":            info.TxRate,
		})
		return
	}

	if r.Method == http.MethodPost {
		r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
		var req struct {
			AuthKey   *string `json:"auth_key"`
			Enabled   *bool   `json:"enabled"`
			Hostname  *string `json:"hostname"`
			HTTPS     *bool   `json:"https"`
			ResetNode bool    `json:"reset_node"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			WriteError(w, r, http.StatusBadRequest, "Invalid request payload")
			return
		}

		cfg := s.config()
		changed := false

		if req.AuthKey != nil {
			key := strings.TrimSpace(*req.AuthKey)
			if key != cfg.TailscaleAuthKey {
				cfg.TailscaleAuthKey = key
				if key != "" {
					cfg.TailscaleEnabled = true
				}
				changed = true
			}
		}
		if req.Enabled != nil {
			cfg.TailscaleEnabled = *req.Enabled
			changed = true
		}
		if req.Hostname != nil && strings.TrimSpace(*req.Hostname) != "" {
			hn, err := config.NormalizeHostname(*req.Hostname)
			if err != nil {
				WriteError(w, r, http.StatusBadRequest, "Invalid hostname: "+err.Error())
				return
			}
			cfg.TailscaleHostname = hn
			changed = true
		}
		if req.HTTPS != nil {
			cfg.TailscaleHTTPS = *req.HTTPS
			changed = true
		}

		if changed {
			if err := s.updateConfig(tailscaleSettingsOf(cfg)); err != nil {
				ServerError(w, r, "Could not save the settings", err)
				return
			}
		}

		if req.ResetNode {
			cfg.TailscaleLoginMethod = ""
			if err := s.updateConfig(tailscaleSettingsOf(cfg)); err != nil {
				ServerError(w, r, "Could not save the settings", err)
				return
			}
			s.cancelTailscaleLogin(false)
			if err := s.tailscale.ResetState(); err != nil {
				ServerError(w, r, "Could not delete the Tailscale identity", err)
				return
			}
		}

		if s.tailscale != nil {
			if cfg.TailscaleEnabled || cfg.TailscaleAuthKey != "" {
				if err := s.tailscale.Restart(s.routesHandler, cfg); err != nil {
					ServerError(w, r, "Could not start Tailscale", err)
					return
				}
			} else {
				s.tailscale.Stop()
			}
		}

		info := s.tailscale.Status()
		_ = json.NewEncoder(w).Encode(map[string]any{
			"success":   true,
			"enabled":   cfg.TailscaleEnabled,
			"connected": info.Connected,
			"ip":        info.IP,
			"magic_dns": info.MagicDNS,
			"serve_url": info.ServeURL,
			"hostname":  cfg.TailscaleHostname,
		})
		return
	}

	WriteError(w, r, http.StatusMethodNotAllowed, "Method not allowed")
}

// ---------------------------------------------------------------------------
// Interactive Tailscale login
// ---------------------------------------------------------------------------

type loginState struct {
	sync.Mutex
	gen        int
	active     bool
	err        string
	cancel     context.CancelFunc
	openedLink bool
}

func (s *Server) tailscaleLoginProgress() (bool, string) {
	s.tsLogin.Lock()
	defer s.tsLogin.Unlock()
	return s.tsLogin.active, s.tsLogin.err
}

func (s *Server) cancelTailscaleLogin(restore bool) {
	s.tsLogin.Lock()
	wasActive := s.tsLogin.active
	if s.tsLogin.cancel != nil {
		s.tsLogin.cancel()
	}
	s.tsLogin.gen++
	s.tsLogin.active, s.tsLogin.err, s.tsLogin.cancel = false, "", nil
	s.tsLogin.Unlock()

	if !restore || !wasActive {
		return
	}
	if st := s.tailscale.Status(); st.BackendState == tailscale.StateRunning {
		return
	}
	if s.routesHandler != nil {
		_ = s.tailscale.Restart(s.routesHandler, s.config())
	}
}

func (s *Server) beginTailscaleLogin(clearAuthKey bool) {
	s.tsLogin.Lock()
	if s.tsLogin.cancel != nil {
		s.tsLogin.cancel()
	}
	s.tsLogin.gen++
	gen := s.tsLogin.gen
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	s.tsLogin.active, s.tsLogin.err, s.tsLogin.cancel, s.tsLogin.openedLink = true, "", cancel, false
	s.tsLogin.Unlock()

	go func() {
		defer cancel()
		err := tailscale.RunLoginFlow(ctx, s.tailscale, tailscale.DefaultLoginTimings, func() error {
			cfg := s.config()
			cfg.TailscaleEnabled = true
			if clearAuthKey {
				cfg.TailscaleAuthKey = ""
			}
			s.tsLogin.Lock()
			cfg.TailscaleLoginMethod = "interactive"
			if s.tsLogin.openedLink {
				cfg.TailscaleLoginMethod = "web_link"
			}
			s.tsLogin.Unlock()
			if err := s.updateConfig(tailscaleSettingsOf(cfg)); err != nil {
				return fmt.Errorf("logged in, but setting could not be saved: %w", err)
			}
			diag.LogInfo("TSNET", "Tailscale login completed")
			return nil
		})

		s.tsLogin.Lock()
		defer s.tsLogin.Unlock()
		if gen != s.tsLogin.gen {
			return
		}
		s.tsLogin.active, s.tsLogin.cancel = false, nil
		switch {
		case err == nil, errors.Is(err, context.Canceled):
		case errors.Is(err, context.DeadlineExceeded):
			s.tsLogin.err = "the login was not completed within 15 minutes; start it again"
		default:
			s.tsLogin.err = err.Error()
		}
		if s.tsLogin.err != "" {
			diag.LogWarn("TSNET", "Tailscale login failed: %s", s.tsLogin.err)
		}
	}()
}

func (s *Server) handleTailscaleLogin(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	var req struct {
		Force      bool `json:"force"`
		Cancel     bool `json:"cancel"`
		OpenedLink bool `json:"opened_link"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteError(w, r, http.StatusBadRequest, "Invalid request payload")
		return
	}

	if req.OpenedLink {
		s.tsLogin.Lock()
		if s.tsLogin.active {
			s.tsLogin.openedLink = true
		}
		s.tsLogin.Unlock()
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true})
		return
	}

	if req.Cancel {
		s.cancelTailscaleLogin(true)
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "cancelled": true})
		return
	}

	if s.routesHandler == nil {
		WriteError(w, r, http.StatusServiceUnavailable, "The server is still starting; try again in a moment")
		return
	}

	cur := s.tailscale.Status()
	if cur.BackendState == tailscale.StateRunning && !req.Force {
		w.WriteHeader(http.StatusConflict)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"error":      "CloudVault is already logged in to Tailscale",
			"login_name": cur.LoginName,
			"tailnet":    cur.Tailnet,
			"request_id": RequestID(r),
		})
		return
	}

	cfg := s.config()
	if req.Force {
		s.cancelTailscaleLogin(false)
		if err := s.tailscale.ResetState(); err != nil {
			ServerError(w, r, "Could not delete the old Tailscale identity", err)
			return
		}
	}

	nodeCfg := *cfg
	nodeCfg.TailscaleEnabled = true
	nodeCfg.TailscaleAuthKey = ""
	s.tailscale.Stop()
	if err := s.tailscale.Start(s.routesHandler, &nodeCfg, false); err != nil {
		ServerError(w, r, "Could not start Tailscale", err)
		return
	}
	s.beginTailscaleLogin(req.Force)

	w.WriteHeader(http.StatusAccepted)
	_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "started": true})
}

func (s *Server) handleSystemReset(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	s.cancelTailscaleLogin(false)
	s.tailscale.Stop()

	if s.onReset != nil {
		if err := s.onReset(); err != nil {
			ServerError(w, r, "Could not reset all settings", err)
			return
		}
	}

	s.locked.Store(true)
	if err := s.authMgr.RotateSecret(); err != nil {
		// access is locked anyway; the old key is removed with the settings
		diag.LogError("SYSTEM", err, "Could not rotate the session key after Reset All")
	}
	diag.LogWarn("SYSTEM", "All settings were reset from the dashboard; access is locked until CloudVault is set up again and restarted")
	_ = json.NewEncoder(w).Encode(map[string]any{"success": true})
}

// handleSystemSettings answers the settings this server process runs with,
// which are read at startup. It also accepts POST to dynamically hot-reload settings
// such as WebappEnabled without requiring a service restart.
func (s *Server) handleSystemSettings(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost {
		var req struct {
			WebappEnabled *bool `json:"webapp_enabled"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			WriteError(w, r, http.StatusBadRequest, "Invalid JSON")
			return
		}
		if req.WebappEnabled != nil {
			if err := s.updateConfig(func(c *config.Config) {
				c.WebappEnabled = *req.WebappEnabled
			}); err != nil {
				ServerError(w, r, "Could not save setting", err)
				return
			}
		}
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"storage_limit_mb":    s.storage.LimitBytes() >> 20,
		"disk_reserve_mb":     s.storage.ReserveBytes() >> 20,
		"ignore_os_junk":      junk.GetIgnoreOSJunk(),
		"webapp_enabled":      s.config().WebappEnabled,
		"hardware_accel":      config.NormalizeHardwareAccel(s.config().HardwareAccel),
		"upload_workers":      config.NormalizeUploadWorkers(s.config().UploadWorkers),
		"upload_workers_mode": config.NormalizeUploadWorkersMode(s.config().UploadWorkersMode),
	})
}

// tailscaleSettingsOf is the change that saves cfg's Tailscale settings and
// nothing else, so saving them never brings back other settings as the
// server had them at startup.
func tailscaleSettingsOf(cfg *config.Config) func(*config.Config) {
	return func(c *config.Config) {
		c.TailscaleEnabled = cfg.TailscaleEnabled
		c.TailscaleAuthKey = cfg.TailscaleAuthKey
		c.TailscaleHostname = cfg.TailscaleHostname
		c.TailscaleHTTPS = cfg.TailscaleHTTPS
		c.TailscaleLoginMethod = cfg.TailscaleLoginMethod
	}
}
