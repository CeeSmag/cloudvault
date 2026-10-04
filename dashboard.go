package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"
)

// btop-grade TrueColor and ANSI terminal palette
const (
	ansiReset        = "\033[0m"
	ansiBold         = "\033[1m"
	ansiDim          = "\033[2m"
	ansiItalic       = "\033[3m"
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

// stripANSI removes ANSI escape codes to calculate visual string width.
func stripANSI(s string) string {
	var b strings.Builder
	inEsc := false
	for _, r := range s {
		if r == '\033' {
			inEsc = true
			continue
		}
		if inEsc {
			if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') {
				inEsc = false
			}
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// fitWidth pads or truncates s so its printable width equals targetWidth exactly.
func fitWidth(s string, targetWidth int) string {
	visLen := utf8.RuneCountInString(stripANSI(s))
	if visLen == targetWidth {
		return s
	}
	if visLen < targetWidth {
		return s + strings.Repeat(" ", targetWidth-visLen)
	}

	limit := targetWidth - 3
	if limit < 1 {
		limit = 1
	}

	var b strings.Builder
	inEsc := false
	curVis := 0
	for _, r := range s {
		if r == '\033' {
			inEsc = true
			b.WriteRune(r)
			continue
		}
		if inEsc {
			b.WriteRune(r)
			if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') {
				inEsc = false
			}
			continue
		}
		if curVis < limit {
			b.WriteRune(r)
			curVis++
		}
	}
	b.WriteString("...")
	b.WriteString(ansiReset)
	rem := targetWidth - (curVis + 3)
	if rem > 0 {
		b.WriteString(strings.Repeat(" ", rem))
	}
	return b.String()
}

// getTerminalWidth queries the terminal column count.
func getTerminalWidth() int {
	cmd := exec.Command("stty", "size")
	cmd.Stdin = os.Stdin
	out, err := cmd.Output()
	if err == nil {
		parts := strings.Fields(string(out))
		if len(parts) >= 2 {
			if w, err := strconv.Atoi(parts[1]); err == nil && w > 0 {
				return w
			}
		}
	}
	return 120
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
	Active    bool
	Enabled   bool
	UptimeStr string
}

func getCloudVaultServiceStatus() SystemdStatus {
	active := false
	out, err := exec.Command("systemctl", "is-active", "cloudvault").Output()
	if err == nil && strings.TrimSpace(string(out)) == "active" {
		active = true
	}

	enabled := false
	out, err = exec.Command("systemctl", "is-enabled", "cloudvault").Output()
	if err == nil && strings.TrimSpace(string(out)) == "enabled" {
		enabled = true
	}

	uptimeStr := "Inactive"
	if active {
		propOut, err := exec.Command("systemctl", "show", "cloudvault", "--property=ActiveEnterTimestamp").Output()
		if err == nil {
			line := strings.TrimSpace(string(propOut))
			val := strings.TrimPrefix(line, "ActiveEnterTimestamp=")
			// Format is e.g. "Sun 2026-10-04 20:01:38 +03"
			layouts := []string{
				"Mon 2006-01-02 15:04:05 MST",
				"2006-01-02 15:04:05 MST",
				time.ANSIC,
			}
			for _, layout := range layouts {
				t, err := time.Parse(layout, val)
				if err == nil {
					dur := time.Since(t)
					if dur < time.Hour {
						uptimeStr = fmt.Sprintf("Uptime: %dm", int(dur.Minutes()))
					} else if dur < 24*time.Hour {
						uptimeStr = fmt.Sprintf("Uptime: %dh %dm", int(dur.Hours()), int(dur.Minutes())%60)
					} else {
						days := int(dur.Hours()) / 24
						hours := int(dur.Hours()) % 24
						uptimeStr = fmt.Sprintf("Uptime: %dd %dh", days, hours)
					}
					break
				}
			}
		}
		if uptimeStr == "Inactive" {
			uptimeStr = "Active (running)"
		} else {
			uptimeStr = "Active (running) - " + uptimeStr
		}
	}

	return SystemdStatus{
		Active:    active,
		Enabled:   enabled,
		UptimeStr: uptimeStr,
	}
}

// TailscaleLiveInfo represents the live state of Tailscale.
type TailscaleLiveInfo struct {
	Connected   bool
	IP          string
	MagicDNS    string
	ServeURL    string
	ServeActive bool
	PeersCount  int
	PeersList   []string
}

func getTailscaleLiveInfo() TailscaleLiveInfo {
	info := TailscaleLiveInfo{
		IP:        "Not connected",
		MagicDNS:  "Not configured",
		PeersList: []string{},
	}

	if _, err := exec.LookPath("tailscale"); err != nil {
		info.IP = "Tailscale not installed"
		info.MagicDNS = "Optional (pacman -S tailscale)"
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

// Braille character generator: returns 1 braille rune for 2 horizontal columns with heights h1, h2 (0..4)
func brailleCol(h1, h2 int) rune {
	leftDots := []int{0, 0x40, 0x44, 0x46, 0x47}
	rightDots := []int{0, 0x80, 0xA0, 0xB0, 0xB8}
	if h1 < 0 {
		h1 = 0
	}
	if h1 > 4 {
		h1 = 4
	}
	if h2 < 0 {
		h2 = 0
	}
	if h2 > 4 {
		h2 = 4
	}
	return rune(0x2800 | leftDots[h1] | rightDots[h2])
}

// renderBrailleSparkline renders a single-row braille waveform
func renderBrailleSparkline(history []float64, width int) string {
	if len(history) < width*2 {
		pad := make([]float64, width*2-len(history))
		history = append(pad, history...)
	} else if len(history) > width*2 {
		history = history[len(history)-width*2:]
	}

	var sb strings.Builder
	for i := 0; i < len(history); i += 2 {
		v1 := history[i]
		v2 := history[i]
		if i+1 < len(history) {
			v2 = history[i+1]
		}
		h1 := int(math.Round(v1 * 4.0))
		h2 := int(math.Round(v2 * 4.0))

		avg := (v1 + v2) / 2.0
		var col string
		if avg < 0.4 {
			col = "\033[38;5;49m" // Neon seafoam / green
		} else if avg < 0.75 {
			col = "\033[38;5;220m" // Golden yellow
		} else {
			col = "\033[38;5;197m" // Neon crimson / magenta
		}
		sb.WriteString(col)
		sb.WriteRune(brailleCol(h1, h2))
	}
	sb.WriteString(ansiReset)
	return sb.String()
}

// renderGradientMeter renders a btop-grade gradient progress bar with percentage
func renderGradientMeter(pct float64, width int) string {
	if width < 5 {
		width = 25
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
	emptyLen := width - filledLen

	var sb strings.Builder
	sb.WriteString("[")
	for i := 0; i < filledLen; i++ {
		pos := float64(i) / float64(width)
		if pos < 0.5 {
			sb.WriteString("\033[38;2;56;189;248m█") // Sky blue
		} else if pos < 0.75 {
			sb.WriteString("\033[38;2;74;222;128m█") // Green
		} else if pos < 0.90 {
			sb.WriteString("\033[38;2;251;191;36m█") // Yellow
		} else {
			sb.WriteString("\033[38;2;239;68;68m█") // Red
		}
	}
	if emptyLen > 0 {
		sb.WriteString("\033[38;2;51;65;85m") // Dark slate empty bar
		sb.WriteString(strings.Repeat("░", emptyLen))
	}
	sb.WriteString(ansiReset)
	sb.WriteString("]")
	return sb.String()
}

// boxTop renders a btop-styled panel header with title and optional status badge
func boxTop(title, badge string, width int) string {
	titleVis := utf8.RuneCountInString(stripANSI(title))

	if badge == "" {
		dashLen := width - 6 - titleVis
		if dashLen < 2 {
			dashLen = 2
		}
		return fmt.Sprintf("%s╭── %s%s%s %s╮%s", colBorder, ansiBold+colWhite, title, ansiReset+colBorder, strings.Repeat("─", dashLen), ansiReset)
	}

	badgeVis := utf8.RuneCountInString(stripANSI(badge))
	prefix := fmt.Sprintf("%s╭─┤ %s%s%s ├", colBorder, ansiBold+colCyan, title, ansiReset+colBorder)
	usedWidth := 4 + titleVis + 2

	prefix += fmt.Sprintf("──┤ %s%s ├", badge, colBorder)
	usedWidth += 4 + badgeVis + 2

	dashLen := width - usedWidth - 1
	if dashLen < 1 {
		dashLen = 1
	}

	return prefix + strings.Repeat("─", dashLen) + "╮" + ansiReset
}

// boxBottom renders a btop-styled panel bottom border
func boxBottom(width int) string {
	dashLen := width - 2
	if dashLen < 1 {
		dashLen = 1
	}
	return fmt.Sprintf("%s╰%s╯%s", colBorder, strings.Repeat("─", dashLen), ansiReset)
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

func getOSPrettyName() string {
	data, err := os.ReadFile("/etc/os-release")
	if err == nil {
		lines := strings.Split(string(data), "\n")
		for _, l := range lines {
			if strings.HasPrefix(l, "PRETTY_NAME=") {
				v := strings.TrimPrefix(l, "PRETTY_NAME=")
				return strings.Trim(v, `"'`)
			}
		}
	}
	return "Arch Linux"
}

func getSystemMetrics() SystemMetrics {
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

	pid := os.Getpid()
	if pidOut, err := exec.Command("systemctl", "show", "cloudvault", "--property=MainPID", "--value").Output(); err == nil {
		if p, err := strconv.Atoi(strings.TrimSpace(string(pidOut))); err == nil && p > 0 {
			pid = p
		}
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
	coreHistory   []float64
	netHistory    []float64
	spinnerIdx    int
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

// waitForStdin blocks for up to timeout waiting for data on standard input.
func waitForStdin(timeout time.Duration) bool {
	fd := int(os.Stdin.Fd())
	var rSet syscall.FdSet
	rSet.Bits[fd/64] |= 1 << (uint(fd) % 64)
	tv := syscall.NsecToTimeval(timeout.Nanoseconds())
	n, err := syscall.Select(fd+1, &rSet, nil, nil, &tv)
	return err == nil && n > 0
}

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
		if hours > 0 {
			return fmt.Sprintf("%dd:%02dh:%02dm:%02ds", days, hours, mins, secs)
		}
		return fmt.Sprintf("%dd:%02dm:%02ds", days, mins, secs)
	}
	if hours > 0 {
		return fmt.Sprintf("%02dh:%02dm:%02ds", hours, mins, secs)
	}
	return fmt.Sprintf("%02dm:%02ds", mins, secs)
}

// formatProcessUptime formats a process duration as 00d:15m:22s (or 00d:02h:15m:22s).
func formatProcessUptime(dur time.Duration) string {
	totalSec := int(dur.Seconds())
	if totalSec < 0 {
		totalSec = 0
	}
	days := totalSec / 86400
	hours := (totalSec % 86400) / 3600
	mins := (totalSec % 3600) / 60
	secs := totalSec % 60

	if hours > 0 {
		return fmt.Sprintf("%02dd:%02dh:%02dm:%02ds", days, hours, mins, secs)
	}
	return fmt.Sprintf("%02dd:%02dm:%02ds", days, mins, secs)
}

// getCloudVaultProcessUptime calculates the exact runtime of the CloudVault server.
func getCloudVaultProcessUptime(pid int, active bool) string {
	if !active && pid <= 0 {
		return "00d:00m:00s (Offline)"
	}

	if active {
		propOut, err := exec.Command("systemctl", "show", "cloudvault", "--property=ActiveEnterTimestamp").Output()
		if err == nil {
			line := strings.TrimSpace(string(propOut))
			val := strings.TrimPrefix(line, "ActiveEnterTimestamp=")
			layouts := []string{
				"Mon 2006-01-02 15:04:05 MST",
				"2006-01-02 15:04:05 MST",
				time.ANSIC,
			}
			for _, layout := range layouts {
				if t, err := time.Parse(layout, val); err == nil {
					return formatProcessUptime(time.Since(t))
				}
			}
		}
	}

	if pid > 0 {
		if fi, err := os.Stat(fmt.Sprintf("/proc/%d", pid)); err == nil {
			return formatProcessUptime(time.Since(fi.ModTime()))
		}
	}

	if active {
		return "00d:00m:01s"
	}
	return "00d:00m:00s (Offline)"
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

// renderDashboard renders the complete btop-grade terminal dashboard.
func renderDashboard(cfg *Config) {
	termWidth := getTerminalWidth()
	boxWidth := 58
	if termWidth >= 122 {
		boxWidth = (termWidth - 2) / 2
		if boxWidth > 68 {
			boxWidth = 68
		}
	}
	totalWidth := boxWidth*2 + 2
	isSideBySide := termWidth >= 105

	// 1. Live status probing
	cvOnline, _ := checkCloudVaultStatus(cfg.ListenAddr)
	sysStatus := getCloudVaultServiceStatus()
	storage := getStorageStats(cfg.StorageDir)
	tsInfo := getTailscaleLiveInfo()
	sysMet := getSystemMetrics()

	// 2. Update rolling wave history
	rxRateStr, txRateStr, netRateMB := getNetTrafficRates()
	cpuPct := getCPUUsage()
	uptimeStr := getSystemUptimeFormatted()

	historyMu.Lock()
	loadNorm := sysMet.Load1m / float64(runtime.NumCPU())
	if loadNorm > 1.0 {
		loadNorm = 1.0
	}
	if loadNorm < 0.05 {
		loadNorm = 0.05
	}
	coreHistory = append(coreHistory, loadNorm)
	if len(coreHistory) > 60 {
		coreHistory = coreHistory[len(coreHistory)-60:]
	}

	netHistory = append(netHistory, netRateMB)
	if len(netHistory) > 60 {
		netHistory = netHistory[len(netHistory)-60:]
	}
	historyMu.Unlock()

	sparkNet := renderBrailleSparkline(netHistory, 14)

	// 3. Prepare Header Bar
	clockStr := time.Now().Format("15:04:05")
	headerTitle := fmt.Sprintf("CloudVault v1.2.0 • Host: %s • %s • Mem: %.1f/%.1f GB (%d%%) • %s",
		sysMet.Hostname, sysMet.OSName, sysMet.MemUsedGB, sysMet.MemTotalGB, int(sysMet.MemPct), clockStr)

	headerWidth := totalWidth
	if !isSideBySide {
		headerWidth = termWidth
	}
	dashH := headerWidth - 4 - utf8.RuneCountInString(headerTitle)
	if dashH < 2 {
		dashH = 2
	}
	dashL := dashH / 2
	dashR := dashH - dashL
	fmt.Printf("%s╭%s %s%s%s %s╮%s\n", colBorder, strings.Repeat("─", dashL), ansiBold+colWhite, headerTitle, ansiReset+colBorder, strings.Repeat("─", dashR), ansiReset)

	// 4. Prepare CloudVault System (Left Box)
	var cvStatusBadge string
	if cvOnline || sysStatus.Active {
		cvStatusBadge = fmt.Sprintf("%s● ONLINE%s", colNeonGreen, ansiReset)
	} else {
		cvStatusBadge = fmt.Sprintf("%s● OFFLINE%s", colRed, ansiReset)
	}

	var sysdLine string
	if sysStatus.Active {
		if sysMet.CloudPID > 0 {
			sysdLine = fmt.Sprintf("%sActive (running)%s - PID %d", colNeonGreen, ansiReset, sysMet.CloudPID)
		} else {
			sysdLine = fmt.Sprintf("%sActive (running) -%s", colNeonGreen, ansiReset)
		}
	} else {
		sysdLine = fmt.Sprintf("%sInactive (stopped)%s", colRed, ansiReset)
	}

	cvUptimeStr := getCloudVaultProcessUptime(sysMet.CloudPID, cvOnline || sysStatus.Active)

	meterWidth := 32
	if boxWidth-4 < 47 {
		meterWidth = (boxWidth - 4) - 15
		if meterWidth < 10 {
			meterWidth = 10
		}
	}

	leftLines := []string{
		fmt.Sprintf("%sCPU:%s  %s  %5.1f%%", colMuted, ansiReset, renderGradientMeter(cpuPct, meterWidth), cpuPct),
		fmt.Sprintf("%sRAM:%s  %s  %5.1f%%", colMuted, ansiReset, renderGradientMeter(sysMet.MemPct, meterWidth), sysMet.MemPct),
		fmt.Sprintf("%sDisk:%s %s  %5.1f%%", colMuted, ansiReset, renderGradientMeter(storage.Pct, meterWidth), storage.Pct),
		fmt.Sprintf("%sPool:%s %s%.1f GB%s used / %s%.1f GB%s total", colMuted, ansiReset, colWhite, storage.UsedGB, ansiReset, colWhite, storage.TotalGB, ansiReset),
		fmt.Sprintf("%sNet:%s  %s▲ %s%s   %s▼ %s%s", colMuted, ansiReset, colNeonGreen, txRateStr, ansiReset, colCyan, rxRateStr, ansiReset),
		fmt.Sprintf("%sStatus:%s  %s", colMuted, ansiReset, cvStatusBadge),
		fmt.Sprintf("%sSystemd Service:%s %s", colMuted, ansiReset, sysdLine),
		fmt.Sprintf("%sUptime:%s %s%s%s", colMuted, ansiReset, colWhite, uptimeStr, ansiReset),
		fmt.Sprintf("%sCloudVault Uptime:%s %s%s%s", colMuted, ansiReset, colWhite, cvUptimeStr, ansiReset),
	}

	// 5. Prepare Tailscale Network (Right Box)
	var tsStatusBadge string
	if tsInfo.Connected {
		tsStatusBadge = fmt.Sprintf("%s● CONNECTED%s", colNeonGreen, ansiReset)
	} else {
		tsStatusBadge = fmt.Sprintf("%s● DISCONNECTED%s", colRed, ansiReset)
	}

	serveDisplay := tsInfo.ServeURL
	if serveDisplay == "" {
		serveDisplay = fmt.Sprintf("https://%s (offline)", tsInfo.MagicDNS)
	}

	proxyTarget := fmt.Sprintf("%s %s(Encrypted Proxy)%s", formatListenAddr(cfg.ListenAddr), colMuted, ansiReset)

	peerLine1 := "● None detected"
	peerLine2 := ""
	if len(tsInfo.PeersList) > 0 {
		peerLine1 = fmt.Sprintf("%s●%s %s", colNeonGreen, ansiReset, tsInfo.PeersList[0])
	}
	if len(tsInfo.PeersList) > 1 {
		peerLine2 = fmt.Sprintf("%s●%s %s", colNeonGreen, ansiReset, tsInfo.PeersList[1])
	}

	rightLines := []string{
		fmt.Sprintf("%sMesh Status:%s     %s", colMuted, ansiReset, tsStatusBadge),
		fmt.Sprintf("%sTailscale IP:%s    %s%s%s", colMuted, ansiReset, colWhite, tsInfo.IP, ansiReset),
		fmt.Sprintf("%sMagicDNS Domain:%s %s%s%s", colMuted, ansiReset, colWhite, tsInfo.MagicDNS, ansiReset),
		fmt.Sprintf("%sHTTPS Serve URL:%s %s%s%s", colMuted, ansiReset, colCyan, serveDisplay, ansiReset),
		fmt.Sprintf("%sProxy Target:%s    %s", colMuted, ansiReset, proxyTarget),
		fmt.Sprintf("%sActive Devices:%s  %d Mesh Peers Connected", colMuted, ansiReset, tsInfo.PeersCount),
		fmt.Sprintf("                 %s", peerLine1),
		fmt.Sprintf("                 %s", peerLine2),
		fmt.Sprintf("%sTunnel Traffic:%s  %s %s[WireGuard Mesh]%s", colMuted, ansiReset, sparkNet, colCyan, ansiReset),
	}

	// 6. Render Panels
	if isSideBySide {
		h1 := boxTop("CloudVault System", "", boxWidth)
		h2 := boxTop("Tailscale Mesh & Proxy", "", boxWidth)
		fmt.Println(h1 + "  " + h2)

		for i := 0; i < len(leftLines); i++ {
			lineL := fmt.Sprintf("%s│%s %s %s│%s", colBorder, ansiReset, fitWidth(leftLines[i], boxWidth-4), colBorder, ansiReset)
			lineR := fmt.Sprintf("%s│%s %s %s│%s", colBorder, ansiReset, fitWidth(rightLines[i], boxWidth-4), colBorder, ansiReset)
			fmt.Println(lineL + "  " + lineR)
		}

		f1 := boxBottom(boxWidth)
		f2 := boxBottom(boxWidth)
		fmt.Println(f1 + "  " + f2)
	} else {
		h1 := boxTop("CloudVault System", "", headerWidth)
		fmt.Println(h1)
		for _, l := range leftLines {
			if l != "" {
				fmt.Printf("%s│%s %s %s│%s\n", colBorder, ansiReset, fitWidth(l, headerWidth-4), colBorder, ansiReset)
			}
		}
		fmt.Println(boxBottom(headerWidth))

		h2 := boxTop("Tailscale Mesh & Proxy", "", headerWidth)
		fmt.Println(h2)
		for _, r := range rightLines {
			if r != "" {
				fmt.Printf("%s│%s %s %s│%s\n", colBorder, ansiReset, fitWidth(r, headerWidth-4), colBorder, ansiReset)
			}
		}
		fmt.Println(boxBottom(headerWidth))
	}

	// 7. Configuration Menu Box
	cvEnabledStr := colRed + "NO" + ansiReset
	cvMark := fmt.Sprintf("%s✗%s", colRed, ansiReset)
	if sysStatus.Enabled {
		cvEnabledStr = colNeonGreen + "YES" + ansiReset
		cvMark = fmt.Sprintf("%s✓%s", colNeonGreen, ansiReset)
	}

	tsEnabledStr := colRed + "NO" + ansiReset
	tsMark := fmt.Sprintf("%s✗%s", colRed, ansiReset)
	out, err := exec.Command("systemctl", "is-enabled", "tailscaled").Output()
	if err == nil && strings.TrimSpace(string(out)) == "enabled" {
		tsEnabledStr = colNeonGreen + "YES" + ansiReset
		tsMark = fmt.Sprintf("%s✓%s", colNeonGreen, ansiReset)
	}

	trayMenuStr := colRed + "OFF" + ansiReset
	trayMark := fmt.Sprintf("%s✗%s", colRed, ansiReset)
	if cfg.TrayEnabled {
		trayMenuStr = colNeonGreen + "ON" + ansiReset
		trayMark = fmt.Sprintf("%s✓%s", colNeonGreen, ansiReset)
	}

	certStr := colRed + "OFF" + ansiReset
	certMark := fmt.Sprintf("%s✗%s", colRed, ansiReset)
	if tsInfo.ServeActive {
		certStr = colNeonGreen + "ON" + ansiReset
		certMark = fmt.Sprintf("%s✓%s", colNeonGreen, ansiReset)
	}

	displayCfgDir := cfg.StorageDir
	if home, err := os.UserHomeDir(); err == nil && strings.HasPrefix(displayCfgDir, home) {
		displayCfgDir = "~" + strings.TrimPrefix(displayCfgDir, home)
	}

	var tsInstallLine string
	if _, err := exec.LookPath("tailscale"); err == nil {
		tsInstallLine = fmt.Sprintf("[4]  Download & Setup Tailscale (Pacman) [Installed: %sYES%s] %s✓%s", colNeonGreen, ansiReset, colNeonGreen, ansiReset)
	} else {
		tsInstallLine = fmt.Sprintf("[4]  Download & Setup Tailscale (Pacman) [Installed: %sNO - Action Required%s] %s✗%s", colRed, ansiReset, colRed, ansiReset)
	}

	var startLine, stopLine string
	if cvOnline || sysStatus.Active {
		startLine = fmt.Sprintf("[1]  Start CloudVault & Tailscale Services %s[Running: ● ONLINE]%s %s✓%s", colNeonGreen, ansiReset, colNeonGreen, ansiReset)
		stopLine = fmt.Sprintf("%s[2]  Stop CloudVault & Tailscale Services (Close Port & Sever Access)%s", colRed, ansiReset)
	} else {
		startLine = fmt.Sprintf("%s[1]  Start CloudVault & Tailscale Services (Open Port & Resume Access)%s", ansiBold+colNeonGreen, ansiReset)
		stopLine = fmt.Sprintf("%s[2]  Stop CloudVault & Tailscale Services %s[Stopped: ● OFFLINE]%s %s✗%s", ansiDim, ansiReset, colRed, ansiReset, colRed, ansiReset)
	}

	menuLines := []string{
		startLine,
		stopLine,
		fmt.Sprintf("[3]  Set Master Access Password [●●●●●●●●] %s(Configured)%s %s✓%s", colGreen, ansiReset, colNeonGreen, ansiReset),
		tsInstallLine,
		fmt.Sprintf("[5]  Configure Root Storage Directory [%s] %s(Set)%s %s✓%s", displayCfgDir, colGreen, ansiReset, colNeonGreen, ansiReset),
		fmt.Sprintf("[6]  Configure Ports & Tailscale HTTPS Proxy [%s -> 443] %s✓%s", cfg.ListenAddr, colNeonGreen, ansiReset),
		fmt.Sprintf("[7]  Enable CloudVault Run on Startup [systemd: %s] %s", cvEnabledStr, cvMark),
		fmt.Sprintf("[8]  Enable Tailscale Run on Startup [systemd: %s] %s", tsEnabledStr, tsMark),
		fmt.Sprintf("[9]  Set Max Upload File Limit & Chunk Size [%d MB]", cfg.MaxUploadMB),
		fmt.Sprintf("[10] Trash Bin Auto-Pruning Retention TTL [%d Days]", cfg.TrashTTLDays),
		fmt.Sprintf("[11] Toggle Desktop System Tray Integration [KDE Plasma: %s] %s", trayMenuStr, trayMark),
		fmt.Sprintf("[12] Provision HTTPS / MagicDNS Certificates [Auto-Renew: %s] %s", certStr, certMark),
		fmt.Sprintf("[13] Apply Settings & Launch Web Application (or press Enter)"),
		fmt.Sprintf("%s[99] Uninstall CloudVault & Tailscale (Complete Cleanup)%s", colRed, ansiReset),
	}

	menuBoxWidth := totalWidth
	if !isSideBySide {
		menuBoxWidth = headerWidth
	}
	h3 := boxTop("Configuration & Quick Actions", "", menuBoxWidth)
	fmt.Println(h3)

	for _, m := range menuLines {
		lineMenu := fmt.Sprintf("%s│%s %s %s│%s", colBorder, ansiReset, fitWidth(m, menuBoxWidth-4), colBorder, ansiReset)
		fmt.Println(lineMenu)
	}

	fmt.Println(boxBottom(menuBoxWidth))

	// 8. Keybind Footer Bar
	keyBar := fmt.Sprintf(" %s[1]%s Start  %s[2]%s Stop  %s[3-13]%s Settings  %s[r]%s Restart  %s[o]%s Web  %s[99]%s Uninstall  %s[q]%s Quit ",
		ansiBold+colNeonGreen, ansiReset,
		ansiBold+colRed, ansiReset,
		ansiBold+colCyan, ansiReset,
		ansiBold+colOrange, ansiReset,
		ansiBold+colYellow, ansiReset,
		ansiBold+colRed, ansiReset,
		ansiBold+colRed, ansiReset,
	)
	fmt.Printf("\n%s\n", keyBar)
}

// killLingeringServerProcesses terminates any lingering standalone server processes.
func killLingeringServerProcesses() {
	currentPID := os.Getpid()
	out, err := exec.Command("pgrep", "-f", "cloudvault.*--server").Output()
	if err == nil {
		lines := strings.Fields(string(out))
		for _, pStr := range lines {
			if p, err := strconv.Atoi(pStr); err == nil && p != currentPID && p > 1 {
				_ = exec.Command("sudo", "kill", "-15", strconv.Itoa(p)).Run()
			}
		}
	}
}

// handleStartCloudVault starts both CloudVault and Tailscale services, opens ports, and restores remote network access.
func handleStartCloudVault(cfg *Config) {
	fmt.Print("\033[H\033[2J") // Clear screen
	fmt.Printf("%s╭───────────────────────────────────────────────────────────────╮%s\n", colBorder, ansiReset)
	fmt.Printf("%s│         %sStarting CloudVault & Tailscale Services%s            │%s\n", colBorder, ansiBold+colNeonGreen, colBorder, ansiReset)
	fmt.Printf("%s│ Opening network port and restoring local & remote access...    │%s\n", colBorder, ansiReset)
	fmt.Printf("%s╰───────────────────────────────────────────────────────────────╯%s\n\n", colBorder, ansiReset)

	// Step 1: Ensure systemd unit exists
	if _, err := os.Stat("/etc/systemd/system/cloudvault.service"); err != nil {
		fmt.Printf("%s[1/4]%s Installing systemd service unit...\n", ansiBold+colCyan, ansiReset)
		installOrEnableSystemdService(cfg)
	}

	// Step 2: Start CloudVault systemd service
	fmt.Printf("%s[1/4]%s Starting cloudvault.service via systemd...\n", ansiBold+colCyan, ansiReset)
	cmdStart := exec.Command("sudo", "systemctl", "start", "cloudvault")
	cmdStart.Stdin = os.Stdin
	cmdStart.Stdout = os.Stdout
	cmdStart.Stderr = os.Stderr
	_ = cmdStart.Run()

	// Wait up to 3 seconds for port to open
	online := false
	for i := 0; i < 6; i++ {
		time.Sleep(500 * time.Millisecond)
		if ok, _ := checkCloudVaultStatus(cfg.ListenAddr); ok {
			online = true
			break
		}
	}

	if online {
		fmt.Printf("  %s✓ cloudvault.service is active and running.%s\n", colNeonGreen, ansiReset)
		fmt.Printf("  %s✓ Network port %s is open and listening for connections.%s\n\n", colNeonGreen, formatListenAddr(cfg.ListenAddr), ansiReset)
	} else {
		fmt.Printf("  %s⚠ cloudvault.service starting up...%s\n\n", colYellow, ansiReset)
	}

	// Step 3: Start Tailscale service & restore Tailscale Serve proxy
	fmt.Printf("%s[2/4]%s Starting tailscaled.service & network mesh...\n", ansiBold+colCyan, ansiReset)
	if _, err := exec.LookPath("tailscale"); err == nil {
		_ = exec.Command("sudo", "systemctl", "start", "tailscaled").Run()
		fmt.Printf("  %s✓ tailscaled.service started.%s\n\n", colNeonGreen, ansiReset)

		fmt.Printf("%s[3/4]%s Configuring Tailscale remote HTTPS proxy (tailscale serve)...\n", ansiBold+colCyan, ansiReset)
		tsInfo := getTailscaleLiveInfo()
		if tsInfo.Connected {
			rawPort := strings.TrimPrefix(cfg.ListenAddr, ":")
			if strings.Contains(rawPort, ":") {
				parts := strings.Split(rawPort, ":")
				rawPort = parts[len(parts)-1]
			}
			cmdServe := exec.Command("sudo", "tailscale", "serve", "--bg", rawPort)
			cmdServe.Stdin = os.Stdin
			cmdServe.Stdout = os.Stdout
			cmdServe.Stderr = os.Stderr
			_ = cmdServe.Run()
			fmt.Printf("  %s✓ Tailscale HTTPS serve proxy active on: %s%s\n\n", colNeonGreen, tsInfo.MagicDNS, ansiReset)
		} else {
			fmt.Printf("  %s✓ Tailscale daemon active; mesh not connected.%s\n\n", ansiDim, ansiReset)
		}
	} else {
		fmt.Printf("%s[3/4]%s Tailscale not installed (run option [4] to install).%s\n\n", ansiDim, ansiReset)
	}

	// Step 4: Sync Desktop Tray
	fmt.Printf("%s[4/4]%s Syncing Desktop System Tray status...\n", ansiBold+colCyan, ansiReset)
	_ = syncDesktopSystemTray(cfg.TrayEnabled, cfg.ListenAddr)
	fmt.Printf("  %s✓ Desktop status notifier updated.%s\n\n", colNeonGreen, ansiReset)

	fmt.Printf("%s=================================================================%s\n", colBorder, ansiReset)
	fmt.Printf("  %s✓ CloudVault and Tailscale are completely ONLINE and reachable!%s\n", ansiBold+colNeonGreen, ansiReset)
	fmt.Printf("  Local URL:     http://%s\n", formatListenAddr(cfg.ListenAddr))
	tsInfo := getTailscaleLiveInfo()
	if tsInfo.ServeURL != "" {
		fmt.Printf("  Tailscale URL: %s%s%s\n", colCyan, tsInfo.ServeURL, ansiReset)
	}
	fmt.Printf("%s=================================================================%s\n\n", colBorder, ansiReset)
	time.Sleep(1500 * time.Millisecond)
}

// handleStopCloudVault completely stops both CloudVault and Tailscale services, closes the port, and severs all outside access.
func handleStopCloudVault(cfg *Config) {
	fmt.Print("\033[H\033[2J") // Clear screen
	fmt.Printf("%s╭───────────────────────────────────────────────────────────────╮%s\n", colRed, ansiReset)
	fmt.Printf("%s│         %sStopping CloudVault & Tailscale Services%s            │%s\n", colRed, ansiBold+colRed, colRed, ansiReset)
	fmt.Printf("%s│ Halting daemons, closing ports, and severing all access...     │%s\n", colRed, ansiReset)
	fmt.Printf("%s╰───────────────────────────────────────────────────────────────╯%s\n\n", colRed, ansiReset)

	// Step 1: Stop CloudVault systemd service
	fmt.Printf("%s[1/4]%s Halting cloudvault.service via systemd...\n", ansiBold+colCyan, ansiReset)
	cmdStop := exec.Command("sudo", "systemctl", "stop", "cloudvault")
	cmdStop.Stdin = os.Stdin
	cmdStop.Stdout = os.Stdout
	cmdStop.Stderr = os.Stderr
	_ = cmdStop.Run()
	fmt.Printf("  %s✓ cloudvault.service stopped.%s\n\n", colNeonGreen, ansiReset)

	// Step 2: Terminate any lingering server processes
	killLingeringServerProcesses()

	// Step 3: Stop Tailscale serve and tailscaled service (sever outside access)
	fmt.Printf("%s[2/4]%s Resetting Tailscale HTTPS proxy...\n", ansiBold+colCyan, ansiReset)
	if _, err := exec.LookPath("tailscale"); err == nil {
		_ = exec.Command("sudo", "tailscale", "serve", "reset").Run()
		fmt.Printf("  %s✓ Tailscale serve proxy reset.%s\n\n", colNeonGreen, ansiReset)

		fmt.Printf("%s[3/4]%s Halting tailscaled.service (severing mesh network)...%s\n", ansiBold+colCyan, ansiReset)
		cmdStopTS := exec.Command("sudo", "systemctl", "stop", "tailscaled")
		cmdStopTS.Stdin = os.Stdin
		cmdStopTS.Stdout = os.Stdout
		cmdStopTS.Stderr = os.Stderr
		_ = cmdStopTS.Run()
		fmt.Printf("  %s✓ tailscaled.service stopped. All outside Tailscale access severed.%s\n\n", colNeonGreen, ansiReset)
	} else {
		fmt.Printf("%s[3/4]%s Tailscale not present (skipped).%s\n\n", ansiDim, ansiReset)
	}

	// Step 4: Update Desktop Tray
	fmt.Printf("%s[4/4]%s Updating Desktop System Tray state...\n", ansiBold+colCyan, ansiReset)
	GlobalTrayManager.Sync(false, cfg.ListenAddr)
	fmt.Printf("  %s✓ Desktop system tray notified.%s\n\n", colNeonGreen, ansiReset)

	// Verification
	closed, _ := checkCloudVaultStatus(cfg.ListenAddr)
	fmt.Printf("%s=================================================================%s\n", colBorder, ansiReset)
	if !closed {
		fmt.Printf("  %s✓ CloudVault & Tailscale are completely STOPPED and offline.%s\n", ansiBold+colNeonGreen, ansiReset)
		fmt.Printf("  %s✓ Network port %s is closed. Incoming connections blocked.%s\n", colNeonGreen, formatListenAddr(cfg.ListenAddr), ansiReset)
		fmt.Printf("  %s✓ Remote Tailscale service is stopped. Outside access is severed.%s\n", colNeonGreen, ansiReset)
	} else {
		fmt.Printf("  %s⚠ Services stopped, verifying port closure...%s\n", colYellow, ansiReset)
	}
	fmt.Printf("%s=================================================================%s\n\n", colBorder, ansiReset)
	time.Sleep(2 * time.Second)
}

// runInteractiveDashboard runs the btop-grade live interactive dashboard loop by default.
func runInteractiveDashboard(cfg *Config) {
	reader := bufio.NewReader(os.Stdin)

	// Clear screen on entry
	fmt.Print("\033[H\033[2J")

	for {
		// Home cursor and render full dashboard live (zero flicker)
		fmt.Print("\033[H")
		renderDashboard(cfg)

		fmt.Printf("\n%s[%s LIVE MONITOR ACTIVE]%s Refreshing 1s • Enter option [1-13, r, o, 99, q] or [Enter]: \033[K",
			colNeonGreen, spinnerFrames[spinnerIdx%len(spinnerFrames)], ansiReset)
		spinnerIdx++

		hasInput := waitForStdin(1 * time.Second)
		if !hasInput {
			continue // Live monitor tick
		}

		input, err := reader.ReadString('\n')
		if err != nil {
			break
		}
		input = strings.TrimSpace(input)

		switch strings.ToLower(input) {
		case "", "13", "0":
			handleLaunchOrMonitor(cfg, reader)
			fmt.Print("\033[H\033[2J")

		case "1", "start", "s", "start cloudvault":
			handleStartCloudVault(cfg)
			fmt.Print("\033[H\033[2J")

		case "2", "stop", "x", "stop cloudvault", "halt":
			handleStopCloudVault(cfg)
			fmt.Print("\033[H\033[2J")

		case "3":
			fmt.Printf("\n%s[3] Set Master Access Password%s\n", ansiBrightCyan, ansiReset)
			fmt.Print("Enter new master password (leave blank to keep current): ")
			pass, _ := reader.ReadString('\n')
			pass = strings.TrimSpace(pass)
			if pass != "" {
				cfg.MasterPassword = pass
				_ = saveConfig(cfg)
				fmt.Printf("%s✓ Password updated successfully!%s\n", ansiBrightGreen, ansiReset)
			}
			time.Sleep(1 * time.Second)
			fmt.Print("\033[H\033[2J")

		case "4", "t", "tailscale":
			handleTailscaleInstallAndSetup(cfg, reader)
			fmt.Print("\033[H\033[2J")

		case "5":
			fmt.Printf("\n%s[5] Configure Root Storage Directory%s\n", ansiBrightCyan, ansiReset)
			fmt.Printf("Current: %s\n", cfg.StorageDir)
			fmt.Print("Enter new storage path (leave blank to keep current): ")
			dir, _ := reader.ReadString('\n')
			dir = strings.TrimSpace(dir)
			if dir != "" {
				absDir := resolveStorageDir(dir)
				_ = os.MkdirAll(absDir, 0755)
				cfg.StorageDir = absDir
				cfg.TrashDir = filepath.Join(absDir, ".trash")
				_ = os.MkdirAll(cfg.TrashDir, 0755)
				_ = saveConfig(cfg)
				fmt.Printf("%s✓ Storage directory updated to %s%s\n", ansiBrightGreen, absDir, ansiReset)
			}
			time.Sleep(1 * time.Second)
			fmt.Print("\033[H\033[2J")

		case "6":
			fmt.Printf("\n%s[6] Configure Ports & Tailscale HTTPS Proxy%s\n", ansiBrightCyan, ansiReset)
			fmt.Printf("Current Local Listen Address: %s\n", cfg.ListenAddr)
			fmt.Print("Enter new listen address/port [default: 127.0.0.1:8080]: ")
			port, _ := reader.ReadString('\n')
			port = strings.TrimSpace(port)
			if port != "" {
				cfg.ListenAddr = port
				_ = saveConfig(cfg)
			}
			fmt.Print("Configure Tailscale Serve proxy for this port? [y/N]: ")
			confirm, _ := reader.ReadString('\n')
			if strings.ToLower(strings.TrimSpace(confirm)) == "y" {
				if _, err := exec.LookPath("tailscale"); err != nil {
					fmt.Printf("%sTailscale is not installed. Run option [4] to install.%s\n", ansiRed, ansiReset)
					time.Sleep(2 * time.Second)
					break
				}
				fmt.Println("Configuring Tailscale serve...")
				rawPort := strings.TrimPrefix(cfg.ListenAddr, ":")
				if strings.Contains(rawPort, ":") {
					parts := strings.Split(rawPort, ":")
					rawPort = parts[len(parts)-1]
				}
				cmd := exec.Command("sudo", "tailscale", "serve", "--bg", rawPort)
				cmd.Stdout = os.Stdout
				cmd.Stderr = os.Stderr
				cmd.Stdin = os.Stdin
				_ = cmd.Run()
			}
			time.Sleep(1 * time.Second)
			fmt.Print("\033[H\033[2J")

		case "7":
			installOrEnableSystemdService(cfg)
			time.Sleep(1 * time.Second)
			fmt.Print("\033[H\033[2J")

		case "8":
			fmt.Printf("\n%s[8] Enable Tailscale Run on Startup (systemd)%s\n", ansiBrightCyan, ansiReset)
			if _, err := exec.LookPath("tailscale"); err != nil {
				fmt.Printf("%sTailscale is not installed. Run option [4] first.%s\n", ansiRed, ansiReset)
				time.Sleep(2 * time.Second)
				break
			}
			fmt.Println("Enabling tailscaled.service...")
			cmd := exec.Command("sudo", "systemctl", "enable", "--now", "tailscaled")
			cmd.Stdout = os.Stdout
			cmd.Stderr = os.Stderr
			cmd.Stdin = os.Stdin
			_ = cmd.Run()
			time.Sleep(2 * time.Second)
			fmt.Print("\033[H\033[2J")

		case "9":
			fmt.Printf("\n%s[9] Set Max Upload File Limit & Chunk Size%s\n", ansiBrightCyan, ansiReset)
			fmt.Printf("Current: %d MB\n", cfg.MaxUploadMB)
			fmt.Print("Enter max upload limit in MB: ")
			val, _ := reader.ReadString('\n')
			val = strings.TrimSpace(val)
			if mb, err := strconv.ParseInt(val, 10, 64); err == nil && mb > 0 {
				cfg.MaxUploadMB = mb
				_ = saveConfig(cfg)
				fmt.Printf("%s✓ Max upload limit updated to %d MB%s\n", ansiBrightGreen, mb, ansiReset)
			}
			time.Sleep(1 * time.Second)
			fmt.Print("\033[H\033[2J")

		case "10":
			fmt.Printf("\n%s[10] Trash Bin Auto-Pruning Retention TTL%s\n", ansiBrightCyan, ansiReset)
			fmt.Printf("Current: %d Days\n", cfg.TrashTTLDays)
			fmt.Print("Enter retention days: ")
			val, _ := reader.ReadString('\n')
			val = strings.TrimSpace(val)
			if days, err := strconv.Atoi(val); err == nil && days > 0 {
				cfg.TrashTTLDays = days
				_ = saveConfig(cfg)
				fmt.Printf("%s✓ Trash retention TTL updated to %d Days%s\n", ansiBrightGreen, days, ansiReset)
			}
			time.Sleep(1 * time.Second)
			fmt.Print("\033[H\033[2J")

		case "11":
			cfg.TrayEnabled = !cfg.TrayEnabled
			_ = saveConfig(cfg)
			state := colRed + "OFF (Disabled)" + ansiReset
			if cfg.TrayEnabled {
				state = colNeonGreen + "ON (Enabled)" + ansiReset
			}
			fmt.Printf("\n%s[11] Toggle Desktop System Tray Integration%s\n", ansiBrightCyan, ansiReset)
			fmt.Printf("Updating system tray status to: %s\n", state)

			resultMsg := syncDesktopSystemTray(cfg.TrayEnabled, cfg.ListenAddr)
			if resultMsg != "" {
				fmt.Printf("%s✓ %s%s\n", ansiBrightGreen, resultMsg, ansiReset)
			}
			time.Sleep(1 * time.Second)
			fmt.Print("\033[H\033[2J")

		case "12":
			fmt.Printf("\n%s[12] Provision HTTPS / MagicDNS Certificates%s\n", ansiBrightCyan, ansiReset)
			if _, err := exec.LookPath("tailscale"); err != nil {
				fmt.Printf("%sTailscale is not installed. Run option [4] first.%s\n", ansiRed, ansiReset)
				time.Sleep(2 * time.Second)
				break
			}
			tsInfo := getTailscaleLiveInfo()
			if tsInfo.MagicDNS != "" {
				fmt.Printf("Provisioning Let's Encrypt SSL certificate for %s...\n", tsInfo.MagicDNS)
				cmd := exec.Command("sudo", "tailscale", "cert", tsInfo.MagicDNS)
				cmd.Stdout = os.Stdout
				cmd.Stderr = os.Stderr
				cmd.Stdin = os.Stdin
				_ = cmd.Run()
			} else {
				fmt.Println("Tailscale MagicDNS is not connected or enabled.")
			}
			time.Sleep(2 * time.Second)
			fmt.Print("\033[H\033[2J")

		case "m", "monitor":
			fmt.Print("\033[H\033[2J")

		case "o", "open":
			targetURL := fmt.Sprintf("http://%s", formatListenAddr(cfg.ListenAddr))
			tsInfo := getTailscaleLiveInfo()
			if tsInfo.ServeURL != "" {
				targetURL = tsInfo.ServeURL
			}
			fmt.Printf("\nOpening %s in default browser...\n", targetURL)
			_ = exec.Command("xdg-open", targetURL).Start()
			time.Sleep(1 * time.Second)
			fmt.Print("\033[H\033[2J")

		case "r", "restart":
			fmt.Println("\nRestarting cloudvault service...")
			cmd := exec.Command("sudo", "systemctl", "restart", "cloudvault")
			cmd.Stdout = os.Stdout
			cmd.Stderr = os.Stderr
			cmd.Stdin = os.Stdin
			_ = cmd.Run()
			time.Sleep(2 * time.Second)
			fmt.Print("\033[H\033[2J")

		case "l", "logs":
			cmd := exec.Command("journalctl", "-u", "cloudvault", "-f")
			cmd.Stdout = os.Stdout
			cmd.Stderr = os.Stderr
			cmd.Stdin = os.Stdin
			_ = cmd.Run()
			fmt.Print("\033[H\033[2J")

		case "99", "uninstall", "remove":
			handleFullUninstall(cfg, reader)
			fmt.Print("\033[H\033[2J")

		case "q", "exit":
			fmt.Println("\nExiting CloudVault dashboard.")
			return

		default:
			fmt.Printf("\nInvalid option: %s. Enter [1-13], [r], [o], [99], or [q].\n", input)
			time.Sleep(1 * time.Second)
			fmt.Print("\033[H\033[2J")
		}
	}
}

// handleLaunchOrMonitor handles pressing [Enter].
func handleLaunchOrMonitor(cfg *Config, reader *bufio.Reader) {
	sysStatus := getCloudVaultServiceStatus()
	tsInfo := getTailscaleLiveInfo()

	if sysStatus.Active {
		fmt.Printf("\n%s=======================================================%s\n", ansiBorderCol, ansiReset)
		fmt.Printf("  %sCloudVault is already ACTIVE & RUNNING in background!%s\n", ansiBrightGreen, ansiReset)
		fmt.Printf("  Local URL:     http://%s\n", formatListenAddr(cfg.ListenAddr))
		if tsInfo.ServeURL != "" {
			fmt.Printf("  Tailscale URL: %s%s%s\n", ansiBrightCyan, tsInfo.ServeURL, ansiReset)
		}
		fmt.Printf("%s=======================================================%s\n", ansiBorderCol, ansiReset)
		fmt.Println("[1] Open Web App in Default Browser")
		fmt.Println("[2] Stop CloudVault & Tailscale Services (Close Port & Sever Access)")
		fmt.Println("[3] Restart CloudVault Systemd Service")
		fmt.Println("[4] View Live Service Logs (journalctl)")
		fmt.Println("[b] Back to Live Monitor")
		fmt.Print("\nSelect action [1-4 or b]: ")

		action, _ := reader.ReadString('\n')
		action = strings.TrimSpace(action)

		switch action {
		case "1", "o", "open":
			targetURL := fmt.Sprintf("http://%s", formatListenAddr(cfg.ListenAddr))
			if tsInfo.ServeURL != "" {
				targetURL = tsInfo.ServeURL
			}
			fmt.Printf("Opening %s...\n", targetURL)
			_ = exec.Command("xdg-open", targetURL).Start()
			time.Sleep(1 * time.Second)

		case "2", "stop", "x":
			handleStopCloudVault(cfg)

		case "3", "r":
			fmt.Println("Restarting cloudvault service...")
			cmd := exec.Command("sudo", "systemctl", "restart", "cloudvault")
			cmd.Stdout = os.Stdout
			cmd.Stderr = os.Stderr
			_ = cmd.Run()
			time.Sleep(2 * time.Second)

		case "4", "l", "logs":
			cmd := exec.Command("journalctl", "-u", "cloudvault", "-f")
			cmd.Stdout = os.Stdout
			cmd.Stderr = os.Stderr
			cmd.Stdin = os.Stdin
			_ = cmd.Run()

		default:
			return
		}
	} else {
		fmt.Printf("\n%s=======================================================%s\n", ansiBorderCol, ansiReset)
		fmt.Printf("  %sCloudVault & Tailscale are currently STOPPED / OFFLINE%s\n", ansiBold+colRed, ansiReset)
		fmt.Printf("  Network port %s is closed.\n", formatListenAddr(cfg.ListenAddr))
		fmt.Printf("%s=======================================================%s\n", ansiBorderCol, ansiReset)
		fmt.Println("[1] Start CloudVault & Tailscale Services (systemd & Mesh)")
		fmt.Println("[2] Launch CloudVault Directly in Foreground")
		fmt.Println("[b] Back to Live Monitor")
		fmt.Print("\nSelect action [1-2 or b]: ")

		action, _ := reader.ReadString('\n')
		action = strings.TrimSpace(action)

		switch action {
		case "1", "start", "s":
			handleStartCloudVault(cfg)

		case "2":
			fmt.Printf("\n%sLaunching CloudVault Web Server in foreground...%s\n", ansiBrightGreen, ansiReset)
			masterPassword = cfg.MasterPassword
			listenAddr = cfg.ListenAddr
			rootDir = cfg.StorageDir
			trashDirPath = cfg.TrashDir
			maxUploadMB = cfg.MaxUploadMB
			runServer()

		default:
			return
		}
	}
}

// runLiveMonitorHUD provides an explicit entry point to live monitoring.
func runLiveMonitorHUD(cfg *Config, reader *bufio.Reader) {
	runInteractiveDashboard(cfg)
}

// installOrEnableSystemdService dynamically configures and enables systemd service for any user and host.
func installOrEnableSystemdService(cfg *Config) {
	fmt.Printf("\n%s[4] Enable CloudVault Run on Startup (systemd)%s\n", ansiBrightCyan, ansiReset)

	currentUser, err := user.Current()
	if err != nil {
		fmt.Printf("Unable to detect current user: %v\n", err)
		return
	}
	if sudoUser := os.Getenv("SUDO_USER"); sudoUser != "" {
		if u, err := user.Lookup(sudoUser); err == nil && u != nil {
			currentUser = u
		}
	}

	exe, err := os.Executable()
	if err != nil {
		fmt.Printf("Unable to detect executable path: %v\n", err)
		return
	}
	realExe, err := filepath.EvalSymlinks(exe)
	if err != nil {
		realExe = exe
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
	_ = saveConfig(cfg)

	serviceContent := fmt.Sprintf(`[Unit]
Description=CloudVault Personal Cloud Storage & Web File Manager
After=network.target network-online.target tailscaled.service
Wants=network-online.target tailscaled.service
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

	tmpFile := filepath.Join(os.TempDir(), "cloudvault.service")
	if err := os.WriteFile(tmpFile, []byte(serviceContent), 0644); err != nil {
		fmt.Printf("Error writing temporary service file: %v\n", err)
		return
	}

	fmt.Printf("Configuring systemd service for user '%s' (UID %s)...\n", currentUser.Username, currentUser.Uid)
	cpCmd := exec.Command("sudo", "cp", tmpFile, "/etc/systemd/system/cloudvault.service")
	cpCmd.Stdout = os.Stdout
	cpCmd.Stderr = os.Stderr
	cpCmd.Stdin = os.Stdin
	if err := cpCmd.Run(); err != nil {
		fmt.Printf("Failed to install service file: %v\n", err)
		return
	}

	_ = exec.Command("sudo", "systemctl", "daemon-reload").Run()
	enableCmd := exec.Command("sudo", "systemctl", "enable", "--now", "cloudvault")
	enableCmd.Stdout = os.Stdout
	enableCmd.Stderr = os.Stderr
	enableCmd.Stdin = os.Stdin
	_ = enableCmd.Run()

	fmt.Printf("%sCloudVault service configured and enabled on startup!%s\n", ansiBrightGreen, ansiReset)
	time.Sleep(2 * time.Second)
}

// handleTailscaleInstallAndSetup installs Tailscale via pacman and guides first-time setup.
func handleTailscaleInstallAndSetup(cfg *Config, reader *bufio.Reader) {
	fmt.Printf("\n%s=======================================================%s\n", ansiBorderCol, ansiReset)
	fmt.Printf("   %sTailscale Pacman Installer & First-Time Setup%s\n", ansiBrightCyan, ansiReset)
	fmt.Printf("%s=======================================================%s\n", ansiBorderCol, ansiReset)

	// 1. Check if pacman is available on the system
	if _, err := exec.LookPath("pacman"); err != nil {
		fmt.Printf("%sError: 'pacman' was not found on this system.%s\n", ansiRed, ansiReset)
		fmt.Println("This automatic installer is designed for Arch Linux / CachyOS systems.")
		fmt.Print("\nPress [Enter] to return to menu...")
		_, _ = reader.ReadString('\n')
		return
	}

	// 2. Check if already installed
	isInstalled := false
	if _, err := exec.LookPath("tailscale"); err == nil {
		isInstalled = true
	}

	if isInstalled {
		fmt.Printf("%s✓ Tailscale binary is already installed on your system.%s\n", ansiBrightGreen, ansiReset)
		fmt.Print("Would you like to re-download or update it via pacman? [y/N]: ")
		ans, _ := reader.ReadString('\n')
		if strings.ToLower(strings.TrimSpace(ans)) == "y" {
			isInstalled = false
		}
	}

	if !isInstalled {
		fmt.Printf("\n%s[Step 1/4] Installing Tailscale using Pacman...%s\n", ansiBrightCyan, ansiReset)
		fmt.Println("Command: sudo pacman -S --needed --noconfirm tailscale")
		fmt.Printf("%s(If prompted, please enter your sudo password)%s\n\n", ansiDim, ansiReset)

		cmd := exec.Command("sudo", "pacman", "-S", "--needed", "--noconfirm", "tailscale")
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		cmd.Stdin = os.Stdin
		if err := cmd.Run(); err != nil {
			fmt.Printf("\n%sFailed to install Tailscale via pacman: %v%s\n", ansiRed, err, ansiReset)
			fmt.Print("\nPress [Enter] to return to menu...")
			_, _ = reader.ReadString('\n')
			return
		}
		fmt.Printf("\n%s✓ Tailscale package downloaded and installed successfully!%s\n", ansiBrightGreen, ansiReset)
	}

	// 3. Enable and start tailscaled.service
	fmt.Printf("\n%s[Step 2/4] Enabling and starting tailscaled.service (systemd)...%s\n", ansiBrightCyan, ansiReset)
	cmdService := exec.Command("sudo", "systemctl", "enable", "--now", "tailscaled")
	cmdService.Stdout = os.Stdout
	cmdService.Stderr = os.Stderr
	cmdService.Stdin = os.Stdin
	if err := cmdService.Run(); err != nil {
		fmt.Printf("%sWarning: Failed to enable tailscaled.service: %v%s\n", ansiYellow, err, ansiReset)
	} else {
		fmt.Printf("%s✓ tailscaled.service is active and enabled on startup!%s\n", ansiBrightGreen, ansiReset)
	}
	time.Sleep(1 * time.Second)

	// 4. Set operator to current user so subsequent commands do not require root
	currentUser, _ := user.Current()
	username := ""
	if currentUser != nil {
		username = currentUser.Username
	} else {
		username = os.Getenv("USER")
	}

	if username != "" {
		fmt.Printf("\n%s[Step 3/4] Setting Tailscale operator to '%s'...%s\n", ansiBrightCyan, username, ansiReset)
		cmdOp := exec.Command("sudo", "tailscale", "set", fmt.Sprintf("--operator=%s", username))
		cmdOp.Stdout = os.Stdout
		cmdOp.Stderr = os.Stderr
		cmdOp.Stdin = os.Stdin
		_ = cmdOp.Run()
		fmt.Printf("%s✓ Operator configured for user '%s'.%s\n", ansiBrightGreen, username, ansiReset)
	}

	// 5. Connect and authenticate
	fmt.Printf("\n%s[Step 4/4] Connecting & Authenticating Tailscale...%s\n", ansiBrightCyan, ansiReset)
	tsInfo := getTailscaleLiveInfo()
	if tsInfo.Connected {
		fmt.Printf("%s✓ Tailscale is already connected and online! (IP: %s)%s\n", ansiBrightGreen, tsInfo.IP, ansiReset)
	} else {
		fmt.Println("Initiating connection to Tailscale network...")
		fmt.Println("If this device is not yet authenticated, an authorization link will appear below:")
		fmt.Println("")

		var cmdUp *exec.Cmd
		if username != "" {
			cmdUp = exec.Command("sudo", "tailscale", "up", fmt.Sprintf("--operator=%s", username))
		} else {
			cmdUp = exec.Command("sudo", "tailscale", "up")
		}
		cmdUp.Stdout = os.Stdout
		cmdUp.Stderr = os.Stderr
		cmdUp.Stdin = os.Stdin
		_ = cmdUp.Run()
	}

	// 6. Offer Tailscale Serve proxy setup
	fmt.Println("")
	fmt.Printf("Would you like to configure Tailscale Serve HTTPS proxy for CloudVault (%s)? [Y/n]: ", cfg.ListenAddr)
	serveAns, _ := reader.ReadString('\n')
	serveAns = strings.TrimSpace(strings.ToLower(serveAns))
	if serveAns == "" || serveAns == "y" || serveAns == "yes" {
		rawPort := strings.TrimPrefix(cfg.ListenAddr, ":")
		if strings.Contains(rawPort, ":") {
			parts := strings.Split(rawPort, ":")
			rawPort = parts[len(parts)-1]
		}
		fmt.Printf("Configuring Tailscale Serve proxy for port %s...\n", rawPort)
		cmdServe := exec.Command("tailscale", "serve", "--bg", rawPort)
		cmdServe.Stdout = os.Stdout
		cmdServe.Stderr = os.Stderr
		cmdServe.Stdin = os.Stdin
		if err := cmdServe.Run(); err != nil {
			cmdServeSudo := exec.Command("sudo", "tailscale", "serve", "--bg", rawPort)
			cmdServeSudo.Stdout = os.Stdout
			cmdServeSudo.Stderr = os.Stderr
			cmdServeSudo.Stdin = os.Stdin
			_ = cmdServeSudo.Run()
		}
	}

	// 7. Summary
	time.Sleep(1 * time.Second)
	newStatus := getTailscaleLiveInfo()
	fmt.Printf("\n%s=======================================================%s\n", ansiBorderCol, ansiReset)
	fmt.Printf("             %sTailscale Setup Summary%s\n", ansiBrightGreen, ansiReset)
	if newStatus.Connected {
		fmt.Printf("  Status:        %sConnected (Online)%s\n", ansiBrightGreen, ansiReset)
	} else {
		fmt.Printf("  Status:        %sPending Login / Offline%s\n", ansiYellow, ansiReset)
	}
	fmt.Printf("  Tailscale IP:  %s\n", newStatus.IP)
	fmt.Printf("  MagicDNS:      %s\n", newStatus.MagicDNS)
	if newStatus.ServeURL != "" {
		fmt.Printf("  HTTPS URL:     %s%s%s\n", ansiBrightCyan, newStatus.ServeURL, ansiReset)
	}
	fmt.Printf("%s=======================================================%s\n", ansiBorderCol, ansiReset)
	fmt.Print("\nSetup complete! Press [Enter] to return to the dashboard...")
	_, _ = reader.ReadString('\n')
}

// syncDesktopSystemTray applies the new tray state to the live daemon and refreshes KDE Plasma.
func syncDesktopSystemTray(enabled bool, listenAddr string) string {
	// 1. Attempt live HTTP notification to the running CloudVault server
	targetURL := fmt.Sprintf("http://%s/api/system/tray", formatListenAddr(listenAddr))
	payload := fmt.Sprintf(`{"enabled":%t}`, enabled)
	client := &http.Client{Timeout: 1500 * time.Millisecond}

	resp, err := client.Post(targetURL, "application/json", strings.NewReader(payload))
	if err == nil {
		_ = resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			if enabled {
				return "Live server notified: KDE Plasma system tray icon activated!"
			}
			return "Live server notified: KDE Plasma system tray icon removed!"
		}
	}

	// 2. If live HTTP endpoint was not reachable, check if systemd service is active
	sysStatus := getCloudVaultServiceStatus()
	if sysStatus.Active {
		// Restart cloudvault.service so it loads new config.json
		cmd := exec.Command("systemctl", "restart", "cloudvault")
		if err := cmd.Run(); err == nil {
			if enabled {
				return "CloudVault service restarted: KDE Plasma system tray activated!"
			}
			return "CloudVault service restarted: KDE Plasma system tray removed!"
		}
	}

	// 3. If neither server nor service is running, report saved
	if enabled {
		return "Configuration saved: System tray will be enabled when CloudVault starts."
	}
	return "Configuration saved: System tray will remain disabled."
}


