package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/user"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

// btop-grade TrueColor and ANSI terminal palette
const (
	ansiReset        = "\033[0m"
	ansiBold         = "\033[1m"
	ansiDim          = "\033[2m"
	ansiItalic       = "\033[3m"
	colUnderline     = "\033[4m"
	colBorder        = "\033[38;2;0;180;216m" // Electric Cyan / Teal
	colTitleTag      = "\033[1;38;2;255;255;255;48;2;14;116;144m"
	colCyan          = "\033[38;2;56;189;248m"
	colBrightCyan    = "\033[1;38;2;56;189;248m"
	colNeonGreen     = "\033[1;38;2;34;197;94m"
	colGreen         = "\033[38;2;74;222;128m"
	colYellow        = "\033[38;2;251;191;36m"
	colBrightYellow  = "\033[1;38;2;251;191;36m"
	colOrange        = "\033[38;2;249;115;22m"
	colRed           = "\033[1;38;2;239;68;68m"
	colPurple        = "\033[38;2;168;85;247m"
	colMuted         = "\033[38;2;148;163;184m"
	colWhite         = "\033[1;38;2;248;250;252m"
	ansiBorderCol    = colBorder
	ansiGreen        = colGreen
	ansiBrightGreen  = colNeonGreen
	ansiCyan         = colCyan
	ansiBrightCyan   = colBrightCyan
	ansiYellow       = colYellow
	ansiBrightYellow = colBrightYellow
	ansiRed          = colRed
	ansiBrightRed    = colRed
)

type winsize struct {
	Row    uint16
	Col    uint16
	Xpixel uint16
	Ypixel uint16
}

// getTerminalSize queries both columns and rows via kernel ioctl (zero subprocess forks).
func getTerminalSize() (int, int) {
	ws := &winsize{}
	ret, _, _ := syscall.Syscall(syscall.SYS_IOCTL, os.Stdout.Fd(), uintptr(syscall.TIOCGWINSZ), uintptr(unsafe.Pointer(ws)))
	if int(ret) >= 0 && ws.Col > 0 && ws.Row > 0 {
		return int(ws.Col), int(ws.Row)
	}
	retIn, _, _ := syscall.Syscall(syscall.SYS_IOCTL, os.Stdin.Fd(), uintptr(syscall.TIOCGWINSZ), uintptr(unsafe.Pointer(ws)))
	if int(retIn) >= 0 && ws.Col > 0 && ws.Row > 0 {
		return int(ws.Col), int(ws.Row)
	}
	return 120, 24
}

var (
	termInitMu    sync.Mutex
	isAltScreenOn bool
	origTermios   *unix.Termios
	isTerminalRaw bool
)

// enterAltScreen switches to the xterm alternate screen buffer, clears it, and homes the cursor.
// It also disables Alternate Scroll Mode (\033[?1007l) and mouse reporting to prevent touchpad scroll
// gestures from generating cursor escape codes (^[OA, ^[OB) in terminal emulators like Alacritty.
func enterAltScreen() {
	termInitMu.Lock()
	defer termInitMu.Unlock()
	if !isAltScreenOn {
		os.Stdout.WriteString("\033[?1049h\033[?1007l\033[?1000l\033[?1002l\033[?1006l\033[H\033[2J")
		isAltScreenOn = true
	}
}

// restoreTerminal switches back to the primary screen buffer, restores cooked termios mode,
// re-enables alternate scroll mode, and unhides the cursor (identical to btop Term::restore()).
func restoreTerminal() {
	termInitMu.Lock()
	defer termInitMu.Unlock()
	if isTerminalRaw && origTermios != nil {
		_ = unix.IoctlSetTermios(int(os.Stdin.Fd()), unix.TCSETS, origTermios)
		isTerminalRaw = false
	}
	if isAltScreenOn {
		os.Stdout.WriteString(seqSyncEnd + "\033[0m" + seqWrapOn + "\033[?25h\033[?1007h\033[?1049l")
		isAltScreenOn = false
	}
}

// setTerminalRaw puts stdin into non-canonical mode without echo (btop: echo(false), linebuffered(false)),
// or restores cooked mode for interactive submenus with normal line-editing and backspace.
func setTerminalRaw(enable bool) error {
	termInitMu.Lock()
	defer termInitMu.Unlock()

	fd := int(os.Stdin.Fd())
	if enable {
		if isTerminalRaw {
			return nil
		}
		t, err := unix.IoctlGetTermios(fd, unix.TCGETS)
		if err != nil {
			return err
		}
		if origTermios == nil {
			saved := *t
			origTermios = &saved
		}
		raw := *t
		raw.Lflag &^= (unix.ECHO | unix.ICANON | unix.IEXTEN)
		raw.Iflag &^= unix.IXON // Ctrl+Q / Ctrl+S reach the app, not flow control
		raw.Cc[unix.VMIN] = 0
		raw.Cc[unix.VTIME] = 0
		if err := unix.IoctlSetTermios(fd, unix.TCSETS, &raw); err != nil {
			return err
		}
		isTerminalRaw = true
		return nil
	} else {
		if !isTerminalRaw || origTermios == nil {
			return nil
		}
		_ = unix.IoctlSetTermios(fd, unix.TCSETS, origTermios)
		isTerminalRaw = false
		return nil
	}
}

// StorageStats holds filesystem disk usage.
type StorageStats struct {
	TotalGB float64
	UsedGB  float64
	FreeGB  float64
	Pct     float64
	Path    string
}

func getStorageStats(path string) StorageStats {
	absPath := resolveStorageDir(path)
	_ = os.MkdirAll(absPath, 0755)

	var stat syscall.Statfs_t
	if err := syscall.Statfs(absPath, &stat); err != nil {
		return StorageStats{Path: absPath, TotalGB: 100, UsedGB: 10, FreeGB: 90, Pct: 10}
	}

	totalBytes := stat.Blocks * uint64(stat.Bsize)
	freeBytes := stat.Bavail * uint64(stat.Bsize)
	usedBytes := totalBytes - freeBytes

	totalGB := float64(totalBytes) / (1024 * 1024 * 1024)
	usedGB := float64(usedBytes) / (1024 * 1024 * 1024)
	freeGB := float64(freeBytes) / (1024 * 1024 * 1024)
	pct := 0.0
	if totalBytes > 0 {
		pct = (float64(usedBytes) / float64(totalBytes)) * 100.0
	}

	return StorageStats{
		Path:    absPath,
		TotalGB: totalGB,
		UsedGB:  usedGB,
		FreeGB:  freeGB,
		Pct:     pct,
	}
}

// SystemdStatus represents systemctl status information.
type SystemdStatus struct {
	Active      bool
	Enabled     bool
	UptimeStr   string
	PID         int
	ActiveEnter time.Time
}

func getCloudVaultServiceStatus() SystemdStatus {
	st := SystemdStatus{
		UptimeStr: "Inactive",
	}

	out, err := exec.Command("systemctl", "show", "cloudvault",
		"-p", "ActiveState",
		"-p", "UnitFileState",
		"-p", "MainPID",
		"-p", "ActiveEnterTimestamp",
	).Output()
	if err != nil {
		return st
	}

	lines := strings.Split(string(out), "\n")
	var rawTimestamp string
	for _, l := range lines {
		l = strings.TrimSpace(l)
		if strings.HasPrefix(l, "ActiveState=") {
			st.Active = (strings.TrimPrefix(l, "ActiveState=") == "active")
		} else if strings.HasPrefix(l, "UnitFileState=") {
			st.Enabled = (strings.TrimPrefix(l, "UnitFileState=") == "enabled")
		} else if strings.HasPrefix(l, "MainPID=") {
			if pid, err := strconv.Atoi(strings.TrimPrefix(l, "MainPID=")); err == nil {
				st.PID = pid
			}
		} else if strings.HasPrefix(l, "ActiveEnterTimestamp=") {
			rawTimestamp = strings.TrimPrefix(l, "ActiveEnterTimestamp=")
		}
	}

	if st.Active && rawTimestamp != "" {
		layouts := []string{
			"Mon 2006-01-02 15:04:05 MST",
			"2006-01-02 15:04:05 MST",
			time.ANSIC,
		}
		for _, layout := range layouts {
			t, err := time.Parse(layout, rawTimestamp)
			if err == nil {
				st.ActiveEnter = t
				dur := time.Since(t)
				if dur < time.Hour {
					st.UptimeStr = fmt.Sprintf("Active (running) - Uptime: %dm", int(dur.Minutes()))
				} else if dur < 24*time.Hour {
					st.UptimeStr = fmt.Sprintf("Active (running) - Uptime: %dh %dm", int(dur.Hours()), int(dur.Minutes())%60)
				} else {
					days := int(dur.Hours()) / 24
					hours := int(dur.Hours()) % 24
					st.UptimeStr = fmt.Sprintf("Active (running) - Uptime: %dd %dh", days, hours)
				}
				break
			}
		}
		if st.UptimeStr == "Inactive" {
			st.UptimeStr = "Active (running)"
		}
	}

	return st
}

// checkCloudVaultStatus checks if the CloudVault HTTP server is online.
func checkCloudVaultStatus(addr string) (bool, string) {
	client := &http.Client{Timeout: 1500 * time.Millisecond}
	hostAddr := dialListenAddr(addr)
	targetURL := "http://" + hostAddr + "/"

	req, err := http.NewRequest(http.MethodGet, targetURL, nil)
	if err != nil {
		return false, targetURL
	}

	resp, err := client.Do(req)
	if err != nil {
		return false, targetURL
	}
	_ = resp.Body.Close()

	return true, targetURL
}

// checkTailscaleStatus returns the live status of CloudVault's Tailscale node.
func checkTailscaleStatus() (bool, string, string) {
	tsInfo := getTailscaleLiveInfo()
	if tsInfo.Connected {
		urlStr := tsInfo.ServeURL
		if urlStr == "" && tsInfo.MagicDNS != "" {
			urlStr = "https://" + tsInfo.MagicDNS
		}
		return true, "Tailscale is connected (embedded)", urlStr
	}
	cfg := loadConfig()
	if cfg.TailscaleEnabled {
		if tsInfo.AuthURL != "" {
			return false, "Tailscale pending login", ""
		}
		return false, "Tailscale connecting", ""
	}
	return false, "Tailscale disabled", ""
}

// TailscaleLiveInfo represents the live state of Tailscale.
type TailscaleLiveInfo struct {
	Connected   bool
	IP          string
	MagicDNS    string
	ServeURL    string
	ServeActive bool
	AuthURL     string
	PeersCount  int
	PeersList   []string

	BackendState string // Running, NeedsLogin, NeedsMachineAuth, Starting, Stopped
	LoginName    string // account the node is logged in as
	Tailnet      string // name of the tailnet
}

func getTailscaleLiveInfo() TailscaleLiveInfo {
	info := TailscaleLiveInfo{
		IP:        "Not connected",
		MagicDNS:  "Not configured",
		PeersList: []string{},
	}

	cfg := loadConfig()

	// 1. Check in-process embedded Tailscale node
	if globalEmbeddedTailscale != nil {
		return globalEmbeddedTailscale.getStatus()
	}
	if globalServerHandler != nil {
		return getEmbeddedTailscaleStatus()
	}

	// 2. Query running local CloudVault server for embedded Tailscale status
	client := http.Client{Timeout: 500 * time.Millisecond}
	req, reqErr := http.NewRequest("GET", fmt.Sprintf("http://%s/api/system/tailscale", dialListenAddr(cfg.ListenAddr)), nil)
	if reqErr != nil {
		return info
	}
	if cfg.MasterPassword != "" {
		req.Header.Set("Authorization", "Bearer "+cfg.MasterPassword)
	}
	resp, err := client.Do(req)
	if err == nil && resp.StatusCode == http.StatusOK {
		var tsData struct {
			Enabled      bool   `json:"enabled"`
			Connected    bool   `json:"connected"`
			IP           string `json:"ip"`
			MagicDNS     string `json:"magic_dns"`
			ServeURL     string `json:"serve_url"`
			ServeActive  bool   `json:"serve_active"`
			AuthURL      string `json:"auth_url"`
			Hostname     string `json:"hostname"`
			HTTPSEnabled bool   `json:"https_enabled"`
		}
		if json.NewDecoder(resp.Body).Decode(&tsData) == nil {
			_ = resp.Body.Close()
			if tsData.Enabled || tsData.Connected {
				info.Connected = tsData.Connected
				info.IP = tsData.IP
				if info.IP == "" {
					if tsData.Connected {
						info.IP = "Connected"
					} else {
						info.IP = "Connecting..."
					}
				}
				info.MagicDNS = tsData.MagicDNS
				info.ServeURL = tsData.ServeURL
				info.ServeActive = tsData.ServeActive
				info.AuthURL = tsData.AuthURL
				info.PeersList = append(info.PeersList, fmt.Sprintf("%s [Embedded]", tsData.Hostname))
				info.PeersCount = 1
				return info
			}
		} else {
			_ = resp.Body.Close()
		}
	}

	// 3. If embedded Tailscale is enabled in config but server is stopped
	if cfg.TailscaleEnabled || cfg.TailscaleAuthKey != "" {
		info.Connected = false
		info.IP = "Daemon stopped"
		info.MagicDNS = cfg.TailscaleHostname
		if cfg.TailscaleHTTPS {
			info.ServeURL = "https://" + cfg.TailscaleHostname
		} else {
			info.ServeURL = "http://" + cfg.TailscaleHostname
		}
		return info
	}

	// 4. Fallback to host OS Tailscale if installed
	if _, err := exec.LookPath("tailscale"); err != nil {
		info.IP = "Disabled (tsnet)"
		info.MagicDNS = "Set up with [6] Remote Access"
		return info
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, "tailscale", "status", "--json")
	out, err := cmd.Output()
	if err != nil {
		return info
	}

	var raw struct {
		BackendState string   `json:"BackendState"`
		CertDomains  []string `json:"CertDomains"`
		TailscaleIPs []string `json:"TailscaleIPs"`
		Self         struct {
			HostName string `json:"HostName"`
			DNSName  string `json:"DNSName"`
			Online   bool   `json:"Online"`
		} `json:"Self"`
		Peer map[string]struct {
			HostName string `json:"HostName"`
			DNSName  string `json:"DNSName"`
			Online   bool   `json:"Online"`
		} `json:"Peer"`
	}

	if err := json.Unmarshal(out, &raw); err != nil {
		return info
	}

	info.Connected = raw.BackendState == "Running"
	if len(raw.TailscaleIPs) > 0 {
		info.IP = raw.TailscaleIPs[0]
	}
	if raw.Self.DNSName != "" {
		info.MagicDNS = strings.TrimSuffix(raw.Self.DNSName, ".")
	}

	if len(raw.CertDomains) > 0 && raw.CertDomains[0] != "" {
		info.ServeURL = "https://" + raw.CertDomains[0]
	} else if info.MagicDNS != "" {
		info.ServeURL = "https://" + info.MagicDNS
	}

	// Check tailscale serve status
	serveOut, err := exec.Command("tailscale", "serve", "status").Output()
	if err == nil && strings.Contains(string(serveOut), "proxy") {
		info.ServeActive = true
		lines := strings.Split(string(serveOut), "\n")
		for _, l := range lines {
			if strings.HasPrefix(strings.TrimSpace(l), "https://") {
				parts := strings.Fields(l)
				if len(parts) > 0 {
					info.ServeURL = parts[0]
				}
			}
		}
	}

	selfHost := raw.Self.HostName
	if selfHost == "" {
		if h, err := os.Hostname(); err == nil && h != "" {
			selfHost = h
		} else {
			selfHost = "localhost"
		}
	}
	info.PeersList = append(info.PeersList, fmt.Sprintf("%s [This PC]", selfHost))

	activePeers := 1
	for _, p := range raw.Peer {
		name := p.HostName
		if name == "" || name == "localhost" {
			dns := strings.TrimSuffix(p.DNSName, ".")
			parts := strings.Split(dns, ".")
			if len(parts) > 0 && parts[0] != "" {
				name = parts[0]
			}
		}
		if p.Online {
			activePeers++
			info.PeersList = append(info.PeersList, fmt.Sprintf("%s [Online]", name))
		} else {
			info.PeersList = append(info.PeersList, fmt.Sprintf("%s [Offline]", name))
		}
	}
	info.PeersCount = activePeers

	return info
}

var (
	tsCacheMu   sync.Mutex
	cachedTS    TailscaleLiveInfo
	lastTSCheck time.Time
)

func getTailscaleLiveInfoCached() TailscaleLiveInfo {
	tsCacheMu.Lock()
	defer tsCacheMu.Unlock()
	if time.Since(lastTSCheck) < 3*time.Second && !lastTSCheck.IsZero() {
		return cachedTS
	}
	cachedTS = getTailscaleLiveInfo()
	lastTSCheck = time.Now()
	return cachedTS
}

func invalidateTailscaleCache() {
	tsCacheMu.Lock()
	lastTSCheck = time.Time{}
	tsCacheMu.Unlock()
}

func isTailscaledEnabled() bool {
	cfg := loadConfig()
	return cfg.TailscaleEnabled
}

// btopBrailleUp table from btop-1.4.7/src/btop_draw.cpp:63-69
var btopBrailleUp = [25]string{
	" ", "⢀", "⢠", "⢰", "⢸",
	"⡀", "⣀", "⣠", "⣰", "⣸",
	"⡄", "⣄", "⣤", "⣴", "⣼",
	"⡆", "⣆", "⣦", "⣶", "⣾",
	"⡇", "⣇", "⣧", "⣷", "⣿",
}

// gradientRGB calculates linear TrueColor RGB stops: Sky Cyan -> Emerald Green -> Amber Yellow -> Neon Crimson
func gradientRGB(val float64) (int, int, int) {
	if val < 0 {
		val = 0
	}
	if val > 1 {
		val = 1
	}

	if val <= 0.5 {
		t := val / 0.5
		r := int(math.Round(56.0 + t*(34.0-56.0)))
		g := int(math.Round(189.0 + t*(197.0-189.0)))
		b := int(math.Round(248.0 + t*(94.0-248.0)))
		return r, g, b
	} else if val <= 0.8 {
		t := (val - 0.5) / 0.3
		r := int(math.Round(34.0 + t*(245.0-34.0)))
		g := int(math.Round(197.0 + t*(158.0-197.0)))
		b := int(math.Round(94.0 + t*(11.0-94.0)))
		return r, g, b
	} else {
		t := (val - 0.8) / 0.2
		r := int(math.Round(245.0 + t*(239.0-245.0)))
		g := int(math.Round(158.0 + t*(68.0-158.0)))
		b := int(math.Round(11.0 + t*(68.0-11.0)))
		return r, g, b
	}
}

// gradientColor returns an ANSI 24-bit TrueColor escape code for a value in range 0.0 .. 1.0
func gradientColor(val float64) string {
	r, g, b := gradientRGB(val)
	return fmt.Sprintf("\033[38;2;%d;%d;%dm", r, g, b)
}

// renderGradientMeter renders a btop-grade TrueColor gradient meter bar using '■' blocks
func renderGradientMeter(pct float64, width int) string {
	if width < 1 {
		width = 1
	}
	if pct < 0 {
		pct = 0
	}
	if pct > 100 {
		pct = 100
	}
	filledLen := int(math.Round(pct / 100.0 * float64(width)))
	if filledLen > width {
		filledLen = width
	}

	var sb strings.Builder
	sb.WriteString("[")
	for i := 1; i <= filledLen; i++ {
		pos := float64(i) / float64(width)
		sb.WriteString(gradientColor(pos))
		sb.WriteString("■")
	}
	if filledLen < width {
		sb.WriteString("\033[38;2;51;65;85m") // Dark slate background track (#334155)
		sb.WriteString(strings.Repeat("■", width-filledLen))
	}
	sb.WriteString(ansiReset)
	sb.WriteString("]")
	return sb.String()
}

// SystemMetrics holds Linux system-wide resource metrics for btop headers.
type SystemMetrics struct {
	Hostname     string
	OSName       string
	UptimeStr    string
	Load1m       float64
	Load5m       float64
	Load15m      float64
	MemTotalGB   float64
	MemUsedGB    float64
	MemPct       float64
	CloudPID     int
	CloudRSSMB   float64
	CloudThreads int
	Goroutines   int
}

var (
	osPrettyNameOnce   sync.Once
	cachedOSPrettyName string
)

func getOSPrettyName() string {
	osPrettyNameOnce.Do(func() {
		data, err := os.ReadFile("/etc/os-release")
		if err == nil {
			lines := strings.Split(string(data), "\n")
			for _, l := range lines {
				if strings.HasPrefix(l, "PRETTY_NAME=") {
					v := strings.TrimPrefix(l, "PRETTY_NAME=")
					cachedOSPrettyName = strings.Trim(v, `"'`)
					return
				}
			}
		}
		cachedOSPrettyName = "Linux"
	})
	return cachedOSPrettyName
}

func getSystemMetrics(servicePID int) SystemMetrics {
	hostname, _ := os.Hostname()
	if hostname == "" {
		hostname = "localhost"
	}

	met := SystemMetrics{
		Hostname:   hostname,
		OSName:     getOSPrettyName(),
		UptimeStr:  "Up",
		Goroutines: runtime.NumGoroutine(),
	}

	if upData, err := os.ReadFile("/proc/uptime"); err == nil {
		fields := strings.Fields(string(upData))
		if len(fields) > 0 {
			if sec, err := strconv.ParseFloat(fields[0], 64); err == nil {
				h := int(sec) / 3600
				m := (int(sec) % 3600) / 60
				if h >= 24 {
					met.UptimeStr = fmt.Sprintf("%dd %dh", h/24, h%24)
				} else {
					met.UptimeStr = fmt.Sprintf("%dh %dm", h, m)
				}
			}
		}
	}

	if loadData, err := os.ReadFile("/proc/loadavg"); err == nil {
		fields := strings.Fields(string(loadData))
		if len(fields) >= 3 {
			met.Load1m, _ = strconv.ParseFloat(fields[0], 64)
			met.Load5m, _ = strconv.ParseFloat(fields[1], 64)
			met.Load15m, _ = strconv.ParseFloat(fields[2], 64)
		}
	}

	if memData, err := os.ReadFile("/proc/meminfo"); err == nil {
		var totalKB, availKB float64
		lines := strings.Split(string(memData), "\n")
		for _, l := range lines {
			parts := strings.Split(l, ":")
			if len(parts) >= 2 {
				key := strings.TrimSpace(parts[0])
				valParts := strings.Fields(parts[1])
				if len(valParts) > 0 {
					val, _ := strconv.ParseFloat(valParts[0], 64)
					if key == "MemTotal" {
						totalKB = val
					} else if key == "MemAvailable" {
						availKB = val
					}
				}
			}
		}
		if totalKB > 0 {
			usedKB := totalKB - availKB
			met.MemTotalGB = totalKB / (1024 * 1024)
			met.MemUsedGB = usedKB / (1024 * 1024)
			met.MemPct = (usedKB / totalKB) * 100.0
		}
	}

	pid := servicePID
	if pid <= 0 {
		pid = os.Getpid()
	}
	met.CloudPID = pid

	if statusData, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", pid)); err == nil {
		lines := strings.Split(string(statusData), "\n")
		for _, l := range lines {
			if strings.HasPrefix(l, "VmRSS:") {
				fields := strings.Fields(l)
				if len(fields) >= 2 {
					if kb, err := strconv.ParseFloat(fields[1], 64); err == nil {
						met.CloudRSSMB = kb / 1024.0
					}
				}
			} else if strings.HasPrefix(l, "Threads:") {
				fields := strings.Fields(l)
				if len(fields) >= 2 {
					met.CloudThreads, _ = strconv.Atoi(fields[1])
				}
			}
		}
	}

	return met
}

var (
	historyMu     sync.Mutex
	lastRxBytes   uint64
	lastTxBytes   uint64
	lastNetCheck  time.Time
	lastRxRate    float64
	lastTxRate    float64
	lastCPUIdle   uint64
	lastCPUTotal  uint64
	lastCPUPct    float64
	spinnerFrames = []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}
)

// getCPUUsage calculates true live CPU utilization percentage across ticks from /proc/stat.
func getCPUUsage() float64 {
	data, err := os.ReadFile("/proc/stat")
	if err != nil {
		return 0.0
	}
	lines := strings.Split(string(data), "\n")
	if len(lines) == 0 {
		return 0.0
	}
	fields := strings.Fields(lines[0])
	if len(fields) < 5 || fields[0] != "cpu" {
		return 0.0
	}
	var user, nice, system, idle, iowait, irq, softirq, steal uint64
	user, _ = strconv.ParseUint(fields[1], 10, 64)
	nice, _ = strconv.ParseUint(fields[2], 10, 64)
	system, _ = strconv.ParseUint(fields[3], 10, 64)
	idle, _ = strconv.ParseUint(fields[4], 10, 64)
	if len(fields) > 5 {
		iowait, _ = strconv.ParseUint(fields[5], 10, 64)
	}
	if len(fields) > 6 {
		irq, _ = strconv.ParseUint(fields[6], 10, 64)
	}
	if len(fields) > 7 {
		softirq, _ = strconv.ParseUint(fields[7], 10, 64)
	}
	if len(fields) > 8 {
		steal, _ = strconv.ParseUint(fields[8], 10, 64)
	}

	idleAll := idle + iowait
	total := user + nice + system + idleAll + irq + softirq + steal

	historyMu.Lock()
	defer historyMu.Unlock()

	pct := lastCPUPct
	if lastCPUTotal > 0 && total > lastCPUTotal {
		totalDelta := float64(total - lastCPUTotal)
		idleDelta := float64(idleAll - lastCPUIdle)
		if totalDelta > 0 {
			pct = (1.0 - (idleDelta / totalDelta)) * 100.0
			if pct < 0 {
				pct = 0
			}
			if pct > 100 {
				pct = 100
			}
		}
	} else if lastCPUTotal == 0 {
		if loadData, err := os.ReadFile("/proc/loadavg"); err == nil {
			lFields := strings.Fields(string(loadData))
			if len(lFields) > 0 {
				if l1, err := strconv.ParseFloat(lFields[0], 64); err == nil {
					pct = (l1 / float64(runtime.NumCPU())) * 100.0
					if pct > 100 {
						pct = 100
					}
				}
			}
		}
	}
	lastCPUIdle = idleAll
	lastCPUTotal = total
	lastCPUPct = pct
	return pct
}

// getSystemUptimeFormatted returns uptime formatted as Xd:Yh:Zm:Ss or Xd:Ym:Zs.
func getSystemUptimeFormatted() string {
	data, err := os.ReadFile("/proc/uptime")
	if err != nil {
		return "00m:00s"
	}
	fields := strings.Fields(string(data))
	if len(fields) == 0 {
		return "00m:00s"
	}
	sec, err := strconv.ParseFloat(fields[0], 64)
	if err != nil {
		return "00m:00s"
	}
	totalSec := int(sec)
	days := totalSec / 86400
	hours := (totalSec % 86400) / 3600
	mins := (totalSec % 3600) / 60
	secs := totalSec % 60
	if days > 0 {
		return fmt.Sprintf("%dd %02dh %02dm", days, hours, mins)
	}
	if hours > 0 {
		return fmt.Sprintf("%02dh %02dm %02ds", hours, mins, secs)
	}
	return fmt.Sprintf("%02dm %02ds", mins, secs)
}

// formatProcessUptime formats a process duration cleanly without awkward leading zeros.
func formatProcessUptime(dur time.Duration) string {
	totalSec := int(dur.Seconds())
	if totalSec < 0 {
		totalSec = 0
	}
	days := totalSec / 86400
	hours := (totalSec % 86400) / 3600
	mins := (totalSec % 3600) / 60
	secs := totalSec % 60

	if days > 0 {
		return fmt.Sprintf("%dd %02dh %02dm", days, hours, mins)
	}
	if hours > 0 {
		return fmt.Sprintf("%02dh %02dm %02ds", hours, mins, secs)
	}
	return fmt.Sprintf("%02dm %02ds", mins, secs)
}

// getCloudVaultProcessUptime calculates the exact runtime of the CloudVault server without spawning child processes.
func getCloudVaultProcessUptime(pid int, active bool, activeEnter time.Time) string {
	if !active && pid <= 0 {
		return "Offline"
	}

	if !activeEnter.IsZero() {
		return formatProcessUptime(time.Since(activeEnter))
	}

	if pid > 0 {
		if fi, err := os.Stat(fmt.Sprintf("/proc/%d", pid)); err == nil {
			return formatProcessUptime(time.Since(fi.ModTime()))
		}
	}

	if active {
		return "1s"
	}
	return "Offline"
}

func formatBytesRate(b float64) string {
	if b >= 1024*1024*1024 {
		return fmt.Sprintf("%.1f GB/s", b/(1024*1024*1024))
	}
	if b >= 1024*1024 {
		return fmt.Sprintf("%.1f MB/s", b/(1024*1024))
	}
	if b >= 1024 {
		return fmt.Sprintf("%.1f KB/s", b/1024)
	}
	return fmt.Sprintf("%.1f B/s", b)
}

func getNetTrafficRates() (rxRateStr, txRateStr string, totalRateMB float64) {
	data, err := os.ReadFile("/proc/net/dev")
	if err != nil {
		return "0.0 B/s", "0.0 B/s", 0.15
	}
	var totalRx, totalTx uint64
	lines := strings.Split(string(data), "\n")
	for _, l := range lines {
		if strings.Contains(l, ":") {
			parts := strings.Split(l, ":")
			if len(parts) >= 2 {
				iface := strings.TrimSpace(parts[0])
				if iface == "lo" {
					continue
				}
				fields := strings.Fields(parts[1])
				if len(fields) >= 9 {
					rx, _ := strconv.ParseUint(fields[0], 10, 64)
					tx, _ := strconv.ParseUint(fields[8], 10, 64)
					totalRx += rx
					totalTx += tx
				}
			}
		}
	}

	now := time.Now()
	historyMu.Lock()
	defer historyMu.Unlock()

	rxRate := lastRxRate
	txRate := lastTxRate

	if !lastNetCheck.IsZero() && now.After(lastNetCheck) {
		dur := now.Sub(lastNetCheck).Seconds()
		if dur > 0 {
			if totalRx >= lastRxBytes {
				rxRate = float64(totalRx-lastRxBytes) / dur
			}
			if totalTx >= lastTxBytes {
				txRate = float64(totalTx-lastTxBytes) / dur
			}
		}
	}
	lastRxBytes = totalRx
	lastTxBytes = totalTx
	lastNetCheck = now
	lastRxRate = rxRate
	lastTxRate = txRate

	totalBytesPerSec := rxRate + txRate
	rateMB := totalBytesPerSec / (1024 * 1024)
	if rateMB > 1.0 {
		rateMB = 1.0
	}
	if rateMB < 0.05 {
		rateMB = 0.05
	}

	return formatBytesRate(rxRate), formatBytesRate(txRate), rateMB
}

// killLingeringServerProcesses terminates any lingering standalone server processes.
func killLingeringServerProcesses() {
	currentPID := os.Getpid()
	out, err := exec.Command("pgrep", "-f", "cloudvault.*--server").Output()
	if err == nil {
		lines := strings.Fields(string(out))
		for _, pStr := range lines {
			if p, err := strconv.Atoi(pStr); err == nil && p != currentPID && p > 1 {
				_ = runPrivileged("kill", "-15", strconv.Itoa(p))
			}
		}
	}
}

// DesktopBrowserCheck contains the outcome of probing the host desktop session and browser launcher.
type DesktopBrowserCheck struct {
	Available bool
	Opener    string
	Args      []string
	Reason    string
}

// checkDesktopEnvironmentWithBrowser inspects the current session to verify if a graphical
// desktop environment is active and if a supported browser or opener utility is installed.
func checkDesktopEnvironmentWithBrowser() DesktopBrowserCheck {
	switch runtime.GOOS {
	case "darwin":
		if p, err := exec.LookPath("open"); err == nil {
			return DesktopBrowserCheck{Available: true, Opener: p}
		}
		return DesktopBrowserCheck{
			Available: false,
			Reason:    "The 'open' command is not available in PATH on macOS.",
		}

	case "windows":
		return DesktopBrowserCheck{
			Available: true,
			Opener:    "rundll32",
			Args:      []string{"url.dll,FileProtocolHandler"},
		}

	default: // linux, freebsd, openbsd, etc.
		wayland := os.Getenv("WAYLAND_DISPLAY")
		display := os.Getenv("DISPLAY")
		if wayland == "" && display == "" {
			return DesktopBrowserCheck{
				Available: false,
				Reason:    "No graphical display detected ($DISPLAY and $WAYLAND_DISPLAY are unset).\nThe dashboard is running in a headless server or an SSH session without GUI forwarding.",
			}
		}

		// Check for standard desktop openers
		if p, err := exec.LookPath("xdg-open"); err == nil {
			return DesktopBrowserCheck{Available: true, Opener: p}
		}
		if p, err := exec.LookPath("gio"); err == nil {
			return DesktopBrowserCheck{Available: true, Opener: p, Args: []string{"open"}}
		}

		// Fallback check for known graphical web browser binaries
		browsers := []string{
			"firefox", "chromium", "google-chrome", "google-chrome-stable",
			"brave", "brave-browser", "zen-browser", "epiphany", "microsoft-edge", "opera",
		}
		for _, b := range browsers {
			if p, err := exec.LookPath(b); err == nil {
				return DesktopBrowserCheck{Available: true, Opener: p}
			}
		}

		return DesktopBrowserCheck{
			Available: false,
			Reason:    "A display session was detected, but no default browser opener ('xdg-open', 'gio') or graphical web browser executable was found in PATH.",
		}
	}
}

// getLocalWebURL computes the local browser-accessible HTTP URL dynamically derived from cfg.ListenAddr.
// It avoids hardcoding addresses and handles ":port", "0.0.0.0:port", "localhost:port", and custom IP bindings.
func getLocalWebURL(listenAddr string) string {
	addr := strings.TrimSpace(listenAddr)
	if addr == "" {
		addr = defaultListenAddr
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		if strings.HasPrefix(addr, ":") {
			return "http://127.0.0.1" + addr
		}
		return "http://" + addr
	}
	if host == "" || host == "0.0.0.0" || host == "::" || host == "localhost" {
		return fmt.Sprintf("http://127.0.0.1:%s", port)
	}
	return fmt.Sprintf("http://%s:%s", host, port)
}

// lanWebURLs lists the addresses other devices on the local network can use,
// e.g. http://192.168.1.10:8080. Empty when CloudVault only listens on this
// computer. Container/VM bridges and Tailscale addresses are left out.
func lanWebURLs(listenAddr string) []string {
	host, port, err := net.SplitHostPort(strings.TrimSpace(listenAddr))
	if err != nil {
		return nil
	}
	if ip := net.ParseIP(host); ip != nil && !ip.IsUnspecified() {
		if ip.IsLoopback() {
			return nil
		}
		return []string{"http://" + net.JoinHostPort(host, port)}
	}
	if host != "" && host != "0.0.0.0" && host != "::" {
		return nil // a host name: shown as configured elsewhere
	}
	var urls []string
	for _, ipNet := range lanInterfaceAddrs() {
		urls = append(urls, "http://"+net.JoinHostPort(ipNet.IP.String(), port))
	}
	return urls
}

// lanInterfaceAddrs are the IPv4 addresses of this PC's real network
// interfaces (Wi-Fi, Ethernet), without loopback, link-local, container/VM
// bridges and Tailscale addresses.
func lanInterfaceAddrs() []*net.IPNet {
	_, cgnat, _ := net.ParseCIDR("100.64.0.0/10") // Tailscale
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var out []*net.IPNet
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		name := ifc.Name
		if strings.HasPrefix(name, "docker") || strings.HasPrefix(name, "br-") || strings.HasPrefix(name, "veth") ||
			strings.HasPrefix(name, "virbr") || strings.HasPrefix(name, "tailscale") || strings.HasPrefix(name, "lxc") {
			continue
		}
		addrs, _ := ifc.Addrs()
		for _, a := range addrs {
			ipNet, ok := a.(*net.IPNet)
			if !ok || ipNet.IP.To4() == nil || ipNet.IP.IsLinkLocalUnicast() || cgnat.Contains(ipNet.IP) {
				continue
			}
			out = append(out, ipNet)
		}
	}
	return out
}

// createAndInstallSystemdUnit generates and installs the systemd unit file to /etc/systemd/system/cloudvault.service.
func createAndInstallSystemdUnit(cfg *Config, out io.Writer) error {
	currentUser, err := user.Current()
	if err != nil {
		return fmt.Errorf("unable to detect current user: %w", err)
	}
	if sudoUser := os.Getenv("SUDO_USER"); sudoUser != "" {
		if u, err := user.Lookup(sudoUser); err == nil && u != nil {
			currentUser = u
		}
	}

	// The service runs the fixed installed copy, never a build inside a
	// project or download folder that may move (see selfheal.go).
	if _, err := syncInstalledBinary(currentExecutable()); err != nil {
		fmt.Fprintf(out, "%sWarning: %v%s\n", colYellow, err, ansiReset)
	}
	realExe := installedOrCurrent()
	if realExe == "" {
		return errors.New("unable to detect the executable path")
	}
	// The tray entry belongs to the invoking user ($HOME, or SUDO_USER's home under sudo).
	userHome := getUserHome()
	if os.Geteuid() == 0 && os.Getenv("SUDO_USER") != "" {
		userHome = currentUser.HomeDir
	}
	workDir := currentUser.HomeDir
	if workDir == "" {
		workDir = getUserHome()
	}
	if workDir == "" || workDir == "/home" {
		workDir = "/home/" + currentUser.Username
	}
	groupName := currentUser.Username
	if g, err := user.LookupGroupId(currentUser.Gid); err == nil && g.Name != "" {
		groupName = g.Name
	}

	desktopEnv := os.Getenv("XDG_CURRENT_DESKTOP")
	if desktopEnv == "" {
		desktopEnv = "KDE"
	}

	// Ensure config file exists in user's ~/.config before service starts
	if err := saveConfig(cfg); err != nil {
		return fmt.Errorf("could not save the config file: %w", err)
	}

	serviceContent := fmt.Sprintf(`[Unit]
Description=CloudVault Personal Cloud Storage & Web File Manager
After=network.target network-online.target
Wants=network-online.target
StartLimitIntervalSec=60s
StartLimitBurst=5

[Service]
Type=simple
User=%s
Group=%s
WorkingDirectory=%s
Environment=HOME=%s
Environment=XDG_CURRENT_DESKTOP=%s
Environment=DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/%s/bus
ExecStart=%s --server
Restart=on-failure
RestartSec=5s
LimitNOFILE=65536

[Install]
WantedBy=multi-user.target
`, currentUser.Username, groupName, workDir, currentUser.HomeDir, desktopEnv, currentUser.Uid, realExe)

	// A private temporary file (not a fixed name in the shared /tmp).
	tmp, err := os.CreateTemp("", "cloudvault-*.service")
	if err != nil {
		return fmt.Errorf("error writing temporary service file: %w", err)
	}
	tmpFile := tmp.Name()
	defer os.Remove(tmpFile)
	if _, err := tmp.WriteString(serviceContent); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("error writing temporary service file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("error writing temporary service file: %w", err)
	}

	fmt.Fprintf(out, "Configuring systemd service for user '%s' (UID %s)...\n", currentUser.Username, currentUser.Uid)
	if err := runPrivileged("cp", tmpFile, serviceUnitPath); err != nil {
		return fmt.Errorf("failed to install service file: %w", err)
	}
	if err := runPrivileged("systemctl", "daemon-reload"); err != nil {
		return fmt.Errorf("systemctl daemon-reload failed: %w", err)
	}

	// Desktop users get a tray icon showing whether the server is running.
	uid, gid := -1, -1
	if os.Geteuid() == 0 {
		uid, _ = strconv.Atoi(currentUser.Uid)
		gid, _ = strconv.Atoi(currentUser.Gid)
	}
	if err := installTrayAutostart(userHome, realExe, uid, gid); err != nil {
		fmt.Fprintf(out, "%sWarning: could not add the tray to your login: %v%s\n", colYellow, err, ansiReset)
	} else if os.Geteuid() != 0 {
		startTrayNow(realExe)
	}
	return nil
}

// installOrEnableSystemdService dynamically configures and enables systemd service for any user and host.
func installOrEnableSystemdService(cfg *Config) {
	fmt.Printf("\n%s[8] Enable CloudVault Run on Startup (systemd)%s\n", ansiBrightCyan, ansiReset)
	if err := createAndInstallSystemdUnit(cfg, os.Stdout); err != nil {
		fmt.Printf("Error installing systemd unit: %v\n", err)
		return
	}

	enableCmd := exec.Command("sudo", "systemctl", "enable", "--now", "cloudvault")
	enableCmd.Stdout = os.Stdout
	enableCmd.Stderr = os.Stderr
	enableCmd.Stdin = os.Stdin
	_ = enableCmd.Run()

	fmt.Printf("%sCloudVault service configured and enabled on startup!%s\n", ansiBrightGreen, ansiReset)
	time.Sleep(2 * time.Second)
}

// colorizeLogLine applies TrueColor highlights to log lines based on level and status codes.
func colorizeLogLine(line string) string {
	if strings.Contains(line, "[ERROR]") {
		line = strings.Replace(line, "[ERROR]", colRed+"[ERROR]"+ansiReset, 1)
	} else if strings.Contains(line, "[WARN]") {
		line = strings.Replace(line, "[WARN]", colYellow+"[WARN]"+ansiReset, 1)
	} else if strings.Contains(line, "[INFO]") {
		line = strings.Replace(line, "[INFO]", colBrightCyan+"[INFO]"+ansiReset, 1)
	} else if strings.Contains(line, "[DEBUG]") {
		line = strings.Replace(line, "[DEBUG]", colMuted+"[DEBUG]"+ansiReset, 1)
	}

	if strings.Contains(line, "-> 200") {
		line = strings.Replace(line, "-> 200", colNeonGreen+"-> 200"+ansiReset, 1)
	} else if strings.Contains(line, "-> 206") {
		line = strings.Replace(line, "-> 206", colNeonGreen+"-> 206"+ansiReset, 1)
	} else if strings.Contains(line, "-> 401") || strings.Contains(line, "-> 404") || strings.Contains(line, "-> 403") {
		line = strings.Replace(line, "-> 401", colYellow+"-> 401"+ansiReset, 1)
		line = strings.Replace(line, "-> 404", colYellow+"-> 404"+ansiReset, 1)
		line = strings.Replace(line, "-> 403", colYellow+"-> 403"+ansiReset, 1)
	} else if strings.Contains(line, "-> 500") || strings.Contains(line, "-> 502") {
		line = strings.Replace(line, "-> 500", colRed+"-> 500"+ansiReset, 1)
		line = strings.Replace(line, "-> 502", colRed+"-> 502"+ansiReset, 1)
	}

	for _, m := range []string{"GET", "POST", "DELETE", "PUT"} {
		if strings.Contains(line, " "+m+" ") {
			line = strings.Replace(line, " "+m+" ", " "+ansiBold+colWhite+m+ansiReset+" ", 1)
		}
	}
	return line
}

// syncDebugWithRunningServer sends a notification to the background server to update debug mode.
func syncDebugWithRunningServer(enabled bool) {
	cfg := loadConfig()
	targetURL := fmt.Sprintf("http://%s/api/system/debug", dialListenAddr(cfg.ListenAddr))

	payload, _ := json.Marshal(map[string]bool{"verbose": enabled})
	client := http.Client{Timeout: 500 * time.Millisecond}
	req, err := http.NewRequest(http.MethodPost, targetURL, strings.NewReader(string(payload)))
	if err == nil {
		req.Header.Set("Content-Type", "application/json")
		if cfg.MasterPassword != "" {
			req.Header.Set("Authorization", "Bearer "+cfg.MasterPassword)
		}
		resp, reqErr := client.Do(req)
		if reqErr == nil {
			_ = resp.Body.Close()
		}
	}
}
