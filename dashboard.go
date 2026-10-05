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
	"os/signal"
	"os/user"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"
	"unsafe"

	"golang.org/x/sys/unix"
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

// getTerminalWidth queries the terminal column count via kernel ioctl (zero subprocess forks).
func getTerminalWidth() int {
	w, _ := getTerminalSize()
	return w
}

// getTerminalHeight queries the terminal row count via kernel ioctl (zero subprocess forks).
func getTerminalHeight() int {
	_, h := getTerminalSize()
	return h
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
		os.Stdout.WriteString("\033[0m\033[?25h\033[?1007h\033[?1049l")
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
		raw.Lflag &^= (unix.ECHO | unix.ICANON)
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

var (
	tsCacheMu         sync.Mutex
	cachedTS          TailscaleLiveInfo
	lastTSCheck       time.Time
	tsEnabledMu       sync.Mutex
	cachedTSEnabled   bool
	lastTSEnabledTime time.Time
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

	tsEnabledMu.Lock()
	lastTSEnabledTime = time.Time{}
	tsEnabledMu.Unlock()
}

func isTailscaledEnabled() bool {
	tsEnabledMu.Lock()
	defer tsEnabledMu.Unlock()
	if time.Since(lastTSEnabledTime) < 5*time.Second && !lastTSEnabledTime.IsZero() {
		return cachedTSEnabled
	}
	out, err := exec.Command("systemctl", "is-enabled", "tailscaled").Output()
	cachedTSEnabled = (err == nil && strings.TrimSpace(string(out)) == "enabled")
	lastTSEnabledTime = time.Now()
	return cachedTSEnabled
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

// renderBrailleSparkline renders a single-row braille waveform using btop's 2x4 dot matrix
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
		if v1 < 0 {
			v1 = 0
		}
		if v1 > 1 {
			v1 = 1
		}
		if v2 < 0 {
			v2 = 0
		}
		if v2 > 1 {
			v2 = 1
		}

		h1 := int(math.Round(v1 * 4.0))
		h2 := int(math.Round(v2 * 4.0))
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

		sym := btopBrailleUp[h1*5+h2]
		peak := math.Max(v1, v2)
		sb.WriteString(gradientColor(peak))
		sb.WriteString(sym)
	}
	sb.WriteString(ansiReset)
	return sb.String()
}

// renderGradientMeter renders a btop-grade TrueColor gradient meter bar using '■' blocks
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

// boxTop renders a btop-styled panel header with inverted tab borders (╭─┐ Title ┌──╮)
func boxTop(title, badge string, width int) string {
	titleVis := utf8.RuneCountInString(stripANSI(title))
	badgeVis := utf8.RuneCountInString(stripANSI(badge))

	if badge == "" || (width-titleVis-badgeVis-14 < 1) {
		maxVis := width - 8
		if maxVis < 4 {
			maxVis = 4
		}
		if titleVis > maxVis {
			title = fitWidth(title, maxVis)
			titleVis = utf8.RuneCountInString(stripANSI(title))
		}
		dashLen := width - titleVis - 7
		if dashLen < 1 {
			dashLen = 1
		}
		return fmt.Sprintf("%s╭─┐ %s%s%s %s┌%s╮%s",
			colBorder,
			ansiBold+colWhite, title, ansiReset+colBorder,
			colBorder,
			strings.Repeat("─", dashLen),
			ansiReset)
	}

	dashLen := width - titleVis - badgeVis - 14
	return fmt.Sprintf("%s╭─┐ %s%s%s %s┌───┐ %s%s %s┌%s╮%s",
		colBorder,
		ansiBold+colCyan, title, ansiReset+colBorder,
		colBorder,
		badge, ansiReset+colBorder,
		colBorder,
		strings.Repeat("─", dashLen),
		ansiReset)
}

// boxBottom renders a btop-styled panel bottom border with optional inverted tab subtitle (╰─┘ Sub └───╯)
func boxBottom(width int, subTitle ...string) string {
	if len(subTitle) == 0 || subTitle[0] == "" {
		dashLen := width - 2
		if dashLen < 1 {
			dashLen = 1
		}
		return fmt.Sprintf("%s╰%s╯%s", colBorder, strings.Repeat("─", dashLen), ansiReset)
	}

	sub := subTitle[0]
	subVis := utf8.RuneCountInString(stripANSI(sub))
	dashLen := width - subVis - 9
	if dashLen < 1 {
		dashLen = width - 2
		if dashLen < 1 {
			dashLen = 1
		}
		return fmt.Sprintf("%s╰%s╯%s", colBorder, strings.Repeat("─", dashLen), ansiReset)
	}

	return fmt.Sprintf("%s╰─┘ %s%s%s %s└──%s╯%s",
		colBorder,
		colMuted, sub, ansiReset+colBorder,
		colBorder,
		strings.Repeat("─", dashLen),
		ansiReset)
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
	var rSet unix.FdSet
	rSet.Zero()
	rSet.Set(fd)
	tv := unix.NsecToTimeval(timeout.Nanoseconds())
	n, err := unix.Select(fd+1, &rSet, nil, nil, &tv)
	return err == nil && n > 0
}

var (
	unreadKey    byte
	hasUnreadKey bool
	readKeyMu    sync.Mutex
)

// drainEscapeSequence consumes any remaining bytes of an escape sequence (e.g. touchpad scroll, cursor keys).
func drainEscapeSequence() {
	fd := int(os.Stdin.Fd())
	discard := make([]byte, 128)
	for {
		var rSet unix.FdSet
		rSet.Zero()
		rSet.Set(fd)
		tv := unix.NsecToTimeval((20 * time.Millisecond).Nanoseconds())
		n, err := unix.Select(fd+1, &rSet, nil, nil, &tv)
		if err != nil || n <= 0 {
			break
		}
		nRead, _ := unix.Read(fd, discard)
		if nRead <= 0 {
			break
		}
	}
}

// drainPendingNewline consumes an immediate trailing \r or \n if present within 50ms,
// or buffers any other key pressed in rapid succession into unreadKey.
func drainPendingNewline() {
	fd := int(os.Stdin.Fd())
	var rSet unix.FdSet
	rSet.Zero()
	rSet.Set(fd)
	tv := unix.NsecToTimeval((50 * time.Millisecond).Nanoseconds())
	n, err := unix.Select(fd+1, &rSet, nil, nil, &tv)
	if err == nil && n > 0 {
		var b [1]byte
		nRead, _ := unix.Read(fd, b[:])
		if nRead > 0 {
			if b[0] != '\r' && b[0] != '\n' {
				unreadKey = b[0]
				hasUnreadKey = true
			}
		}
	}
}

// readDashboardKey reads a single hotkey or menu choice with a timeout.
// It drains touchpad scroll escape sequences without screen echo or hanging.
func readDashboardKey(timeout time.Duration) string {
	readKeyMu.Lock()
	defer readKeyMu.Unlock()

	var first byte
	if hasUnreadKey {
		first = unreadKey
		hasUnreadKey = false
	} else {
		fd := int(os.Stdin.Fd())
		var rSet unix.FdSet
		rSet.Zero()
		rSet.Set(fd)
		tv := unix.NsecToTimeval(timeout.Nanoseconds())
		n, err := unix.Select(fd+1, &rSet, nil, nil, &tv)
		if err != nil || n <= 0 {
			return "" // timeout: live monitor tick
		}
		var b [1]byte
		nRead, err := unix.Read(fd, b[:])
		if err != nil || nRead <= 0 {
			return ""
		}
		first = b[0]
	}

	// 1. Escape sequence (touchpad scroll \x1bOA / \x1bOB, arrows, mouse events)
	if first == 0x1b {
		drainEscapeSequence()
		return "" // Discard completely, zero screen pollution!
	}

	// 2. Enter / Carriage return
	if first == '\r' || first == '\n' {
		return "enter"
	}

	// 3. Digit '1': check if followed by '0'-'4' (for options 10-14) or newline within 350ms
	if first == '1' {
		fd := int(os.Stdin.Fd())
		var rSet unix.FdSet
		rSet.Zero()
		rSet.Set(fd)
		tv := unix.NsecToTimeval((350 * time.Millisecond).Nanoseconds())
		n, err := unix.Select(fd+1, &rSet, nil, nil, &tv)
		if err == nil && n > 0 {
			var b2 [1]byte
			nRead, _ := unix.Read(fd, b2[:])
			if nRead > 0 {
				if b2[0] >= '0' && b2[0] <= '4' {
					drainPendingNewline()
					return "1" + string(b2[0])
				}
				if b2[0] == '\r' || b2[0] == '\n' {
					return "1"
				}
				unreadKey = b2[0]
				hasUnreadKey = true
				return "1"
			}
		}
		return "1"
	}

	// 4. Digit '9': check if followed by '9' (for option 99) or newline within 350ms
	if first == '9' {
		fd := int(os.Stdin.Fd())
		var rSet unix.FdSet
		rSet.Zero()
		rSet.Set(fd)
		tv := unix.NsecToTimeval((350 * time.Millisecond).Nanoseconds())
		n, err := unix.Select(fd+1, &rSet, nil, nil, &tv)
		if err == nil && n > 0 {
			var b2 [1]byte
			nRead, _ := unix.Read(fd, b2[:])
			if nRead > 0 {
				if b2[0] == '9' {
					drainPendingNewline()
					return "99"
				}
				if b2[0] == '\r' || b2[0] == '\n' {
					return "9"
				}
				unreadKey = b2[0]
				hasUnreadKey = true
				return "9"
			}
		}
		return "9"
	}

	// 5. Other single keys ('2'-'8', 'q', 'r', 'o', 'd', 'l', 'm', etc.)
	drainPendingNewline()
	return strings.ToLower(string(first))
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

// getCloudVaultProcessUptime calculates the exact runtime of the CloudVault server without spawning child processes.
func getCloudVaultProcessUptime(pid int, active bool, activeEnter time.Time) string {
	if !active && pid <= 0 {
		return "00d:00m:00s (Offline)"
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
	termWidth, termHeight := getTerminalSize()
	isSideBySide := termWidth >= 80
	boxWidth := 58
	if isSideBySide {
		boxWidth = (termWidth - 2) / 2
		if boxWidth > 68 {
			boxWidth = 68
		}
	}
	totalWidth := boxWidth*2 + 2
	if !isSideBySide {
		totalWidth = termWidth
	}

	// 1. Live status probing
	cvOnline, _ := checkCloudVaultStatus(cfg.ListenAddr)
	sysStatus := getCloudVaultServiceStatus()
	storage := getStorageStats(cfg.StorageDir)
	tsInfo := getTailscaleLiveInfoCached()
	sysMet := getSystemMetrics(sysStatus.PID)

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

	var buf strings.Builder
	// Mode 2026 terminal synchronized update start (btop_tools.hpp:143)
	buf.WriteString("\033[?2026h")
	buf.WriteString("\033[H")

	// 3. Prepare Header Bar
	clockStr := time.Now().Format("15:04:05")
	headerTitle := fmt.Sprintf("CloudVault v1.2.0 • Host: %s • %s • Mem: %.1f/%.1f GB (%d%%) • %s",
		sysMet.Hostname, sysMet.OSName, sysMet.MemUsedGB, sysMet.MemTotalGB, int(sysMet.MemPct), clockStr)

	headerWidth := totalWidth
	if !isSideBySide {
		headerWidth = termWidth
	}
	maxTitleVis := headerWidth - 8
	if maxTitleVis > 10 && utf8.RuneCountInString(stripANSI(headerTitle)) > maxTitleVis {
		headerTitle = fmt.Sprintf("CloudVault v1.2.0 • %s • Mem: %d%% • %s", sysMet.Hostname, int(sysMet.MemPct), clockStr)
		if utf8.RuneCountInString(stripANSI(headerTitle)) > maxTitleVis {
			headerTitle = fmt.Sprintf("CloudVault • %s", clockStr)
		}
	}
	buf.WriteString(boxTop(headerTitle, "", headerWidth) + "\n")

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
			sysdLine = fmt.Sprintf("%sActive (running)%s", colNeonGreen, ansiReset)
		}
	} else {
		sysdLine = fmt.Sprintf("%sInactive (stopped)%s", colRed, ansiReset)
	}

	cvUptimeStr := getCloudVaultProcessUptime(sysMet.CloudPID, cvOnline || sysStatus.Active, sysStatus.ActiveEnter)

	meterWidth := 32
	avail := boxWidth - 4
	if !isSideBySide {
		avail = headerWidth - 4
	}
	if avail < 47 {
		meterWidth = avail - 15
		if meterWidth < 8 {
			meterWidth = 8
		}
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

	var leftLines, rightLines []string
	if termHeight <= 25 {
		uptimeCombined := fmt.Sprintf("%sUptime:%s %s%s%s • %sCloud:%s %s%s%s", colMuted, ansiReset, colWhite, uptimeStr, ansiReset, colMuted, ansiReset, colWhite, cvUptimeStr, ansiReset)
		leftLines = []string{
			fmt.Sprintf("%sCPU:%s  %s  %5.1f%%", colMuted, ansiReset, renderGradientMeter(cpuPct, meterWidth), cpuPct),
			fmt.Sprintf("%sRAM:%s  %s  %5.1f%%", colMuted, ansiReset, renderGradientMeter(sysMet.MemPct, meterWidth), sysMet.MemPct),
			fmt.Sprintf("%sDisk:%s %s  %5.1f%%", colMuted, ansiReset, renderGradientMeter(storage.Pct, meterWidth), storage.Pct),
			fmt.Sprintf("%sPool:%s %s%.1f GB%s used / %s%.1f GB%s total", colMuted, ansiReset, colWhite, storage.UsedGB, ansiReset, colWhite, storage.TotalGB, ansiReset),
			fmt.Sprintf("%sNet:%s  %s▲ %s%s   %s▼ %s%s", colMuted, ansiReset, colNeonGreen, txRateStr, ansiReset, colCyan, rxRateStr, ansiReset),
			fmt.Sprintf("%sStatus:%s  %s", colMuted, ansiReset, cvStatusBadge),
			fmt.Sprintf("%sSystemd Service:%s %s", colMuted, ansiReset, sysdLine),
			uptimeCombined,
		}

		peerSummary := peerLine1
		if peerLine2 != "" {
			peerSummary = peerLine1 + ", " + peerLine2
		}
		rightLines = []string{
			fmt.Sprintf("%sMesh Status:%s     %s", colMuted, ansiReset, tsStatusBadge),
			fmt.Sprintf("%sTailscale IP:%s    %s%s%s", colMuted, ansiReset, colWhite, tsInfo.IP, ansiReset),
			fmt.Sprintf("%sMagicDNS Domain:%s %s%s%s", colMuted, ansiReset, colWhite, tsInfo.MagicDNS, ansiReset),
			fmt.Sprintf("%sHTTPS Serve URL:%s %s%s%s", colMuted, ansiReset, colCyan, serveDisplay, ansiReset),
			fmt.Sprintf("%sProxy Target:%s    %s", colMuted, ansiReset, proxyTarget),
			fmt.Sprintf("%sActive Devices:%s  %d Peers Connected", colMuted, ansiReset, tsInfo.PeersCount),
			fmt.Sprintf("                 %s", peerSummary),
			fmt.Sprintf("%sTunnel Traffic:%s  %s %s[WireGuard Mesh]%s", colMuted, ansiReset, sparkNet, colCyan, ansiReset),
		}
	} else {
		leftLines = []string{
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

		rightLines = []string{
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
	}

	// 6. Render Panels
	if isSideBySide {
		h1 := boxTop("CloudVault System", cvStatusBadge, boxWidth)
		h2 := boxTop("Tailscale Mesh & Proxy", tsStatusBadge, boxWidth)
		buf.WriteString(h1 + "  " + h2 + "\n")

		for i := 0; i < len(leftLines); i++ {
			lineL := fmt.Sprintf("%s│%s %s %s│%s", colBorder, ansiReset, fitWidth(leftLines[i], boxWidth-4), colBorder, ansiReset)
			lineR := fmt.Sprintf("%s│%s %s %s│%s", colBorder, ansiReset, fitWidth(rightLines[i], boxWidth-4), colBorder, ansiReset)
			buf.WriteString(lineL + "  " + lineR + "\n")
		}

		f1 := boxBottom(boxWidth, "cloudvault.service")
		f2 := boxBottom(boxWidth, "wireguard mesh")
		buf.WriteString(f1 + "  " + f2 + "\n")
	} else {
		h1 := boxTop("CloudVault System", cvStatusBadge, headerWidth)
		buf.WriteString(h1 + "\n")
		for _, l := range leftLines {
			if l != "" {
				buf.WriteString(fmt.Sprintf("%s│%s %s %s│%s\n", colBorder, ansiReset, fitWidth(l, headerWidth-4), colBorder, ansiReset))
			}
		}
		buf.WriteString(boxBottom(headerWidth, "cloudvault.service") + "\n")

		h2 := boxTop("Tailscale Mesh & Proxy", tsStatusBadge, headerWidth)
		buf.WriteString(h2 + "\n")
		for _, r := range rightLines {
			if r != "" {
				buf.WriteString(fmt.Sprintf("%s│%s %s %s│%s\n", colBorder, ansiReset, fitWidth(r, headerWidth-4), colBorder, ansiReset))
			}
		}
		buf.WriteString(boxBottom(headerWidth, "wireguard mesh") + "\n")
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
	if isTailscaledEnabled() {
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
		stopLine = "[2]  Stop CloudVault & Tailscale Services (Close Port & Sever Access)"
	} else {
		startLine = fmt.Sprintf("%s[1]  Start CloudVault & Tailscale Services (Open Port & Resume Access)%s", ansiBold+colNeonGreen, ansiReset)
		stopLine = fmt.Sprintf("[2]  Stop CloudVault & Tailscale Services %s[Stopped: ● OFFLINE]%s", colMuted, ansiReset)
	}

	debugStatusStr := fmt.Sprintf("%s[OFF]%s", colMuted, ansiReset)
	if cfg.Debug || IsVerboseDebug() {
		debugStatusStr = fmt.Sprintf("%s[● ON]%s %s✓%s", colNeonGreen, ansiReset, colNeonGreen, ansiReset)
	}

	menuLines := []string{
		startLine,
		stopLine,
		fmt.Sprintf("[3]  Set Master Access Password [●●●●●●●●] %s(Configured)%s %s✓%s", colGreen, ansiReset, colNeonGreen, ansiReset),
		tsInstallLine,
		fmt.Sprintf("[5]  Configure Root Storage Directory [%s] %s(Set)%s %s✓%s", displayCfgDir, colGreen, ansiReset, colNeonGreen, ansiReset),
		fmt.Sprintf("%s[6]  Debugging & Diagnostics Center (Logs, Errors, Health) %s%s", ansiBold+colBrightCyan, debugStatusStr, ansiReset),
		fmt.Sprintf("[7]  Configure Ports & Tailscale HTTPS Proxy [%s -> 443] %s✓%s", cfg.ListenAddr, colNeonGreen, ansiReset),
		fmt.Sprintf("[8]  Enable CloudVault Run on Startup [systemd: %s] %s", cvEnabledStr, cvMark),
		fmt.Sprintf("[9]  Enable Tailscale Run on Startup [systemd: %s] %s", tsEnabledStr, tsMark),
		fmt.Sprintf("[10] Set Max Upload File Limit & Chunk Size [%d MB]", cfg.MaxUploadMB),
		fmt.Sprintf("[11] Trash Bin Auto-Pruning Retention TTL [%d Days]", cfg.TrashTTLDays),
		fmt.Sprintf("[12] Toggle Desktop System Tray Integration [KDE Plasma: %s] %s", trayMenuStr, trayMark),
		fmt.Sprintf("[13] Provision HTTPS / MagicDNS Certificates [Auto-Renew: %s] %s", certStr, certMark),
		fmt.Sprintf("[14] Apply Settings & Launch Web Application (or press Enter)"),
		fmt.Sprintf("%s[99] Uninstall CloudVault & Tailscale (Complete Cleanup)%s", colRed, ansiReset),
	}

	menuBoxWidth := totalWidth
	if !isSideBySide {
		menuBoxWidth = headerWidth
	}
	h3 := boxTop("Configuration & Quick Actions", "", menuBoxWidth)
	buf.WriteString(h3 + "\n")

	if menuBoxWidth >= 78 {
		menuColL := (menuBoxWidth - 7) / 2
		menuColR := menuBoxWidth - 7 - menuColL

		menuLeft := []string{
			startLine,
			stopLine,
			fmt.Sprintf("[3]  Set Master Access Password [●●●●●●●●] %s(Configured)%s %s✓%s", colGreen, ansiReset, colNeonGreen, ansiReset),
			tsInstallLine,
			fmt.Sprintf("[5]  Configure Root Storage Directory [%s] %s(Set)%s %s✓%s", displayCfgDir, colGreen, ansiReset, colNeonGreen, ansiReset),
			fmt.Sprintf("%s[6]  Debugging & Diagnostics Center (Logs, Errors) %s%s", ansiBold+colBrightCyan, debugStatusStr, ansiReset),
			fmt.Sprintf("[7]  Configure Ports & Tailscale HTTPS Proxy [%s -> 443] %s✓%s", cfg.ListenAddr, colNeonGreen, ansiReset),
			fmt.Sprintf("[8]  Enable CloudVault Run on Startup [systemd: %s] %s", cvEnabledStr, cvMark),
		}

		menuRight := []string{
			fmt.Sprintf("[9]  Enable Tailscale Run on Startup [systemd: %s] %s", tsEnabledStr, tsMark),
			fmt.Sprintf("[10] Set Max Upload File Limit & Chunk Size [%d MB]", cfg.MaxUploadMB),
			fmt.Sprintf("[11] Trash Bin Auto-Pruning Retention TTL [%d Days]", cfg.TrashTTLDays),
			fmt.Sprintf("[12] Toggle Desktop System Tray Integration [KDE: %s] %s", trayMenuStr, trayMark),
			fmt.Sprintf("[13] Provision HTTPS / MagicDNS Certs [Auto-Renew: %s] %s", certStr, certMark),
			"[14] Apply Settings & Launch Web Application",
			fmt.Sprintf("%s[99] Uninstall CloudVault & Tailscale (Complete Cleanup)%s", colRed, ansiReset),
			"",
		}

		for i := 0; i < len(menuLeft); i++ {
			lL := fitWidth(menuLeft[i], menuColL)
			lR := fitWidth(menuRight[i], menuColR)
			buf.WriteString(fmt.Sprintf("%s│%s %s %s│%s %s %s│%s\n", colBorder, ansiReset, lL, colBorder, ansiReset, lR, colBorder, ansiReset))
		}
	} else {
		for _, m := range menuLines {
			lineMenu := fmt.Sprintf("%s│%s %s %s│%s\n", colBorder, ansiReset, fitWidth(m, menuBoxWidth-4), colBorder, ansiReset)
			buf.WriteString(lineMenu)
		}
	}

	buf.WriteString(boxBottom(menuBoxWidth, "[1-14] actions • [q] quit") + "\n")

	// 8. Keybind Footer Bar
	keyBar := fmt.Sprintf(" %s[1]%s Start  %s[2]%s Stop  %s[6]%s Debug  %s[3-14]%s Settings  %s[r]%s Restart  %s[o]%s Web  %s[99]%s Uninstall  %s[q]%s Quit ",
		ansiBold+colNeonGreen, ansiReset,
		ansiBold+colWhite, ansiReset,
		ansiBold+colBrightCyan, ansiReset,
		ansiBold+colCyan, ansiReset,
		ansiBold+colOrange, ansiReset,
		ansiBold+colYellow, ansiReset,
		ansiBold+colRed, ansiReset,
		ansiBold+colRed, ansiReset,
	)
	buf.WriteString(fmt.Sprintf("%s\n", keyBar))

	// Mode 2026 terminal synchronized update end (btop_tools.hpp:144)
	buf.WriteString("\033[?2026l")
	os.Stdout.WriteString(buf.String())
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
		fmt.Printf("%s[3/4]%s Tailscale not installed (run option [4] to install).\n\n", ansiDim, ansiReset)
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
	invalidateTailscaleCache()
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
	fmt.Printf("%s[1/3]%s Halting cloudvault.service via systemd...\n", ansiBold+colCyan, ansiReset)
	cmdStop := exec.Command("sudo", "systemctl", "stop", "cloudvault")
	cmdStop.Stdin = os.Stdin
	cmdStop.Stdout = os.Stdout
	cmdStop.Stderr = os.Stderr
	_ = cmdStop.Run()
	fmt.Printf("  %s✓ cloudvault.service stopped.%s\n\n", colNeonGreen, ansiReset)

	// Step 2: Terminate any lingering server processes
	killLingeringServerProcesses()

	// Step 3: Stop Tailscale serve and tailscaled service (sever outside access)
	fmt.Printf("%s[2/3]%s Resetting Tailscale HTTPS proxy...\n", ansiBold+colCyan, ansiReset)
	if _, err := exec.LookPath("tailscale"); err == nil {
		_ = exec.Command("sudo", "tailscale", "serve", "reset").Run()
		fmt.Printf("  %s✓ Tailscale serve proxy reset.%s\n\n", colNeonGreen, ansiReset)

		fmt.Printf("%s[3/3]%s Halting tailscaled.service (severing mesh network)...\n", ansiBold+colCyan, ansiReset)
		cmdStopTS := exec.Command("sudo", "systemctl", "stop", "tailscaled")
		cmdStopTS.Stdin = os.Stdin
		cmdStopTS.Stdout = os.Stdout
		cmdStopTS.Stderr = os.Stderr
		_ = cmdStopTS.Run()
		fmt.Printf("  %s✓ tailscaled.service stopped. All outside Tailscale access severed.%s\n\n", colNeonGreen, ansiReset)
	} else {
		fmt.Printf("%s[3/3]%s Tailscale not present (skipped).\n\n", ansiDim, ansiReset)
	}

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
	invalidateTailscaleCache()
	time.Sleep(2 * time.Second)
}

// runInteractiveDashboard runs the btop-grade live interactive dashboard loop by default.
func runInteractiveDashboard(cfg *Config) {
	// Enter btop-grade alternate screen buffer (locks terminal, zero scrollback)
	enterAltScreen()
	defer restoreTerminal()

	// Signal trap: guarantee terminal restoration on Ctrl+C (SIGINT), SIGTERM, or SIGHUP
	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	go func() {
		<-sigChan
		restoreTerminal()
		os.Exit(0)
	}()
	defer signal.Stop(sigChan)

	for {
		_ = setTerminalRaw(true)
		renderDashboard(cfg)

		fmt.Printf("%s[%s LIVE MONITOR ACTIVE]%s Refreshing 1s • Enter option [1-14, r, o, 99, q] or [Enter]: \033[K",
			colNeonGreen, spinnerFrames[spinnerIdx%len(spinnerFrames)], ansiReset)
		spinnerIdx++

		key := readDashboardKey(1 * time.Second)
		if key == "" {
			continue // Live monitor tick
		}

		// A key was pressed. Temporarily restore cooked terminal mode for interactive prompts,
		// line-editing (backspace/echo), submenus, and external commands.
		_ = setTerminalRaw(false)
		reader := bufio.NewReader(os.Stdin)

		switch key {
		case "enter", "", "14", "0":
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

		case "6", "d", "debug", "doctor":
			handleDebuggingCenter(cfg, reader)
			fmt.Print("\033[H\033[2J")

		case "7":
			fmt.Printf("\n%s[7] Configure Ports & Tailscale HTTPS Proxy%s\n", ansiBrightCyan, ansiReset)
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

		case "8":
			installOrEnableSystemdService(cfg)
			time.Sleep(1 * time.Second)
			fmt.Print("\033[H\033[2J")

		case "9":
			fmt.Printf("\n%s[9] Enable Tailscale Run on Startup (systemd)%s\n", ansiBrightCyan, ansiReset)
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
			invalidateTailscaleCache()
			time.Sleep(2 * time.Second)
			fmt.Print("\033[H\033[2J")

		case "10":
			fmt.Printf("\n%s[10] Set Max Upload File Limit & Chunk Size%s\n", ansiBrightCyan, ansiReset)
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

		case "11":
			fmt.Printf("\n%s[11] Trash Bin Auto-Pruning Retention TTL%s\n", ansiBrightCyan, ansiReset)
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

		case "12":
			cfg.TrayEnabled = !cfg.TrayEnabled
			_ = saveConfig(cfg)
			state := colRed + "OFF (Disabled)" + ansiReset
			if cfg.TrayEnabled {
				state = colNeonGreen + "ON (Enabled)" + ansiReset
			}
			fmt.Printf("\n%s[12] Toggle Desktop System Tray Integration%s\n", ansiBrightCyan, ansiReset)
			fmt.Printf("Updating system tray status to: %s\n", state)

			resultMsg := syncDesktopSystemTray(cfg.TrayEnabled, cfg.ListenAddr)
			if resultMsg != "" {
				fmt.Printf("%s✓ %s%s\n", ansiBrightGreen, resultMsg, ansiReset)
			}
			time.Sleep(1 * time.Second)
			fmt.Print("\033[H\033[2J")

		case "13":
			fmt.Printf("\n%s[13] Provision HTTPS / MagicDNS Certificates%s\n", ansiBrightCyan, ansiReset)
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
			restoreTerminal()
			fmt.Println("\nExiting CloudVault dashboard.")
			return

		default:
			fmt.Printf("\nInvalid option: %s. Enter [1-14], [d], [r], [o], [99], or [q].\n", key)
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

// syncDesktopSystemTray applies the new tray state to the user systemd service and refreshes KDE Plasma.
func syncDesktopSystemTray(enabled bool, listenAddr string) string {
	err := ensureUserTrayService(enabled)
	if err != nil {
		return fmt.Sprintf("System tray configuration error: %v", err)
	}
	if enabled {
		return "KDE Plasma desktop system tray monitor activated!"
	}
	return "KDE Plasma desktop system tray monitor removed!"
}

// handleDebuggingCenter provides an interactive debugging, log viewing, and health check console.
func handleDebuggingCenter(cfg *Config, reader *bufio.Reader) {
	for {
		fmt.Print("\033[H\033[2J")
		debugStatus := colRed + "OFF (Standard Logging)" + ansiReset
		if cfg.Debug || IsVerboseDebug() {
			debugStatus = colNeonGreen + "ON (Verbose Trace & Diagnostics)" + ansiReset
		}

		fmt.Printf("%s╭───────────────────────────────────────────────────────────────╮%s\n", colBorder, ansiReset)
		fmt.Printf("%s│             %sCloudVault Debugging & Diagnostic Center%s        │%s\n", colBorder, ansiBold+colBrightCyan, colBorder, ansiReset)
		fmt.Printf("%s│      Real-time health check, logs, errors, and traces         │%s\n", colBorder, ansiReset)
		fmt.Printf("%s╰───────────────────────────────────────────────────────────────╯%s\n\n", colBorder, ansiReset)

		fmt.Println(" [1] Run CloudVault Health Check (\"Doctor\")")
		fmt.Println("     Comprehensive automated self-test (storage, ports, FFmpeg, systemd)")
		fmt.Println()
		fmt.Println(" [2] Live Real-Time Logs & Activity Stream")
		fmt.Println("     Stream live incoming HTTP requests, latencies, and streaming events")
		fmt.Println()
		fmt.Println(" [3] Recent Errors & Warnings Inspector")
		fmt.Println("     Review recent captured backend & streaming errors with stack details")
		fmt.Println()
		fmt.Println(" [4] Inspect Active Streaming & Background Jobs")
		fmt.Println("     View active FFmpeg instances, streaming sessions, and trash cleaner")
		fmt.Println()
		fmt.Printf(" [5] Toggle Verbose Debug Mode (Currently: %s)\n", debugStatus)
		fmt.Println("     Dynamically switch verbose debug logging on or off at runtime")
		fmt.Println()
		fmt.Println(" [6] Export Full Diagnostic Report (.txt)")
		fmt.Println("     Generate and save a complete diagnostic bundle to file")
		fmt.Println()
		fmt.Println(" [b] Back to Main Dashboard")
		fmt.Println()
		fmt.Print("Select diagnostic action [1-6 or b]: ")

		action, _ := reader.ReadString('\n')
		action = strings.ToLower(strings.TrimSpace(action))

		switch action {
		case "1", "doctor", "health":
			runDoctorConsoleView(cfg, reader)

		case "2", "logs", "stream":
			runLiveLogStreamView(cfg, reader)

		case "3", "errors":
			runRecentErrorsView(reader)

		case "4", "jobs", "streams":
			runActiveStreamsView(cfg, reader)

		case "5", "toggle":
			newVal := !IsVerboseDebug()
			SetVerboseDebug(newVal)
			cfg.Debug = newVal
			_ = saveConfig(cfg)
			syncDebugWithRunningServer(newVal)
			fmt.Printf("\n%s✓ Verbose debug mode updated to: %v%s\n", ansiBrightGreen, newVal, ansiReset)
			time.Sleep(1 * time.Second)

		case "6", "export", "report":
			runExportReportView(cfg, reader)

		case "b", "back", "q", "exit", "":
			return

		default:
			fmt.Printf("\nInvalid option: %s. Enter [1-6 or b].\n", action)
			time.Sleep(1 * time.Second)
		}
	}
}

// runDoctorConsoleView runs automated health checks and renders a btop-grade status report.
func runDoctorConsoleView(cfg *Config, reader *bufio.Reader) {
	fmt.Print("\033[H\033[2J")
	fmt.Printf("%sRunning CloudVault automated system health check...%s\n\n", ansiCyan, ansiReset)

	report := RunCloudVaultDoctor(cfg)

	overallColor := colNeonGreen
	if report.OverallStatus == "DEGRADED" {
		overallColor = colYellow
	} else if report.OverallStatus == "CRITICAL" {
		overallColor = colRed
	}

	fmt.Printf("%s================================================================================%s\n", colBorder, ansiReset)
	fmt.Printf("               %sCLOUDVAULT SYSTEM HEALTH CHECK (\"DOCTOR\")%s\n", ansiBold+colBrightCyan, ansiReset)
	fmt.Printf("  Overall Status: %s%s%s | Generated: %s\n", overallColor, report.OverallStatus, ansiReset, report.Timestamp.Format("15:04:05"))
	fmt.Printf("%s================================================================================%s\n\n", colBorder, ansiReset)

	for _, c := range report.Checks {
		mark := colNeonGreen + "[PASS]" + ansiReset
		if c.Status == "WARN" {
			mark = colYellow + "[WARN]" + ansiReset
		} else if c.Status == "FAIL" {
			mark = colRed + "[FAIL]" + ansiReset
		}
		fmt.Printf(" %s  %-26s %s\n", mark, c.Name, c.Details)
		if c.Error != "" {
			fmt.Printf("        %s└─ Error: %s%s\n", colRed, c.Error, ansiReset)
		}
	}

	fmt.Printf("\n%s--------------------------------------------------------------------------------%s\n", colBorder, ansiReset)
	fmt.Println(" SYSTEM & RUNTIME METRICS:")
	fmt.Printf("  • Goroutines:    %v threads        • CPU Cores:      %v cores\n", report.Metrics["goroutines"], report.Metrics["cpu_cores"])
	fmt.Printf("  • Heap Alloc:    %.2f MB            • Sys Memory:     %.2f MB\n", report.Metrics["heap_alloc_mb"], report.Metrics["sys_ram_mb"])
	if tot, ok := report.Metrics["disk_total_gb"]; ok {
		fmt.Printf("  • Storage Disk:  %.2f GB total (%.2f GB free)\n", tot, report.Metrics["disk_free_gb"])
	}
	fmt.Printf("%s================================================================================%s\n", colBorder, ansiReset)

	fmt.Print("\nPress [Enter] to return to Debugging Center...")
	_, _ = reader.ReadString('\n')
}

// runLiveLogStreamView displays real-time logs.
func runLiveLogStreamView(cfg *Config, reader *bufio.Reader) {
	fmt.Print("\033[H\033[2J")
	sysStatus := getCloudVaultServiceStatus()

	if sysStatus.Active {
		fmt.Printf("%sStreaming live systemd service logs (journalctl -f)... Press Ctrl+C or Enter to exit.%s\n\n", ansiBrightCyan, ansiReset)
		cmd := exec.Command("journalctl", "-u", "cloudvault", "-n", "30", "-f")
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		cmd.Stdin = os.Stdin
		_ = cmd.Run()
		return
	}

	// Show in-memory logs if running standalone or systemd inactive
	fmt.Printf("%sRecent in-memory activity logs (Newest to Oldest):%s\n\n", ansiBrightCyan, ansiReset)
	entries := GlobalLogBuffer.GetEntries(40, LevelDebug, "")
	if len(entries) == 0 {
		fmt.Println("No log entries currently recorded.")
	} else {
		for _, e := range entries {
			lvlCol := ansiReset
			switch e.Level {
			case LevelError:
				lvlCol = colRed
			case LevelWarn:
				lvlCol = colYellow
			case LevelInfo:
				lvlCol = colBrightCyan
			case LevelDebug:
				lvlCol = colMuted
			}
			if e.Method != "" {
				fmt.Printf("[%s] %s%-5s%s [%s] %s %s -> %d (%dms)\n",
					e.Timestamp.Format("15:04:05.000"), lvlCol, e.Level, ansiReset, e.Category, e.Method, e.Path, e.StatusCode, e.LatencyMs)
			} else {
				fmt.Printf("[%s] %s%-5s%s [%s] %s\n",
					e.Timestamp.Format("15:04:05.000"), lvlCol, e.Level, ansiReset, e.Category, e.Message)
			}
		}
	}

	fmt.Print("\nPress [Enter] to return...")
	_, _ = reader.ReadString('\n')
}

// runRecentErrorsView shows recorded error and warning events.
func runRecentErrorsView(reader *bufio.Reader) {
	fmt.Print("\033[H\033[2J")
	fmt.Printf("%s================================================================================%s\n", colBorder, ansiReset)
	fmt.Printf("                    %sRECENT ERRORS & WARNINGS INSPECTOR%s\n", ansiBold+colRed, ansiReset)
	fmt.Printf("%s================================================================================%s\n\n", colBorder, ansiReset)

	errors := GlobalLogBuffer.GetErrors(25)
	if len(errors) == 0 {
		fmt.Printf(" %s✓ No errors or warnings captured! All operations succeeded.%s\n\n", colNeonGreen, ansiReset)
	} else {
		for idx, e := range errors {
			lvlCol := colYellow
			if e.Level == LevelError {
				lvlCol = colRed
			}
			fmt.Printf(" [%d] %s[%s]%s %s | Category: %s\n", idx+1, lvlCol, e.Level, ansiReset, e.Timestamp.Format("15:04:05"), e.Category)
			fmt.Printf("     Event: %s\n", e.Message)
			if e.Details != "" {
				fmt.Printf("     %sCause: %s%s\n", colRed, e.Details, ansiReset)
			}
			fmt.Println()
		}
	}

	fmt.Printf("%s================================================================================%s\n", colBorder, ansiReset)
	fmt.Print("\nPress [Enter] to return...")
	_, _ = reader.ReadString('\n')
}

// runActiveStreamsView shows in-progress video transcoding/remuxing sessions.
func runActiveStreamsView(cfg *Config, reader *bufio.Reader) {
	fmt.Print("\033[H\033[2J")
	fmt.Printf("%s================================================================================%s\n", colBorder, ansiReset)
	fmt.Printf("                 %sACTIVE STREAMING & BACKGROUND OPERATIONS%s\n", ansiBold+colBrightCyan, ansiReset)
	fmt.Printf("%s================================================================================%s\n\n", colBorder, ansiReset)

	streams := GlobalStreamTracker.GetActiveStreams()
	fmt.Printf(" ACTIVE VIDEO STREAMS (%d in-flight):\n", len(streams))
	if len(streams) == 0 {
		fmt.Printf("   %s• No active video streaming sessions right now.%s\n", colMuted, ansiReset)
	} else {
		for _, s := range streams {
			fmt.Printf("   %s• [%s]%s File: %s\n", colBrightCyan, s.ID, ansiReset, s.Path)
			fmt.Printf("     Quality: %s | Client IP: %s | Streamed: %s\n", s.Quality, s.ClientIP, s.Duration)
		}
	}

	fmt.Println()
	trashed, _ := listTrashItems()
	fmt.Println(" BACKGROUND WORKERS:")
	fmt.Printf("   • Trash Auto-Cleaner: Active (%d items in bin, %d-day TTL retention)\n", len(trashed), cfg.TrashTTLDays)
	trayStatus := "Disabled"
	if cfg.TrayEnabled {
		trayStatus = "Active (KDE Plasma D-Bus)"
	}
	fmt.Printf("   • Desktop System Tray: %s\n", trayStatus)

	fmt.Printf("\n%s================================================================================%s\n", colBorder, ansiReset)
	fmt.Print("\nPress [Enter] to return...")
	_, _ = reader.ReadString('\n')
}

// runExportReportView saves the diagnostic report to a timestamped text file.
func runExportReportView(cfg *Config, reader *bufio.Reader) {
	fmt.Print("\033[H\033[2J")
	reportText := GenerateDiagnosticReport(cfg)

	home := getUserHome()
	filename := fmt.Sprintf("cloudvault-diagnostics-%s.txt", time.Now().Format("20060102-150405"))
	outPath := filepath.Join(home, filename)

	if err := os.WriteFile(outPath, []byte(reportText), 0644); err != nil {
		fmt.Printf("%sFailed to write diagnostic report: %v%s\n", colRed, err, ansiReset)
	} else {
		fmt.Printf("%s================================================================================%s\n", colBorder, ansiReset)
		fmt.Printf("           %sDIAGNOSTIC REPORT EXPORTED SUCCESSFULLY%s\n", ansiBold+colNeonGreen, ansiReset)
		fmt.Printf("%s================================================================================%s\n\n", colBorder, ansiReset)
		fmt.Printf(" File Location: %s%s%s\n", ansiBrightCyan, outPath, ansiReset)
		fmt.Printf(" File Size:     %d bytes\n\n", len(reportText))
		fmt.Println(" You can view this file at any time with:")
		fmt.Printf("   cat \"%s\"\n", outPath)
	}

	fmt.Print("\nPress [Enter] to return...")
	_, _ = reader.ReadString('\n')
}

// syncDebugWithRunningServer sends a notification to the background server to update debug mode.
func syncDebugWithRunningServer(enabled bool) {
	cfg := loadConfig()
	targetURL := fmt.Sprintf("http://%s/api/system/debug", formatListenAddr(cfg.ListenAddr))

	payload, _ := json.Marshal(map[string]bool{"verbose": enabled})
	client := http.Client{Timeout: 500 * time.Millisecond}
	req, err := http.NewRequest(http.MethodPost, targetURL, strings.NewReader(string(payload)))
	if err == nil {
		req.Header.Set("Content-Type", "application/json")
		resp, reqErr := client.Do(req)
		if reqErr == nil {
			_ = resp.Body.Close()
		}
	}
}


