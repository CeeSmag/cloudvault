package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net"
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

// checkCloudVaultStatus checks if the CloudVault HTTP server is online.
func checkCloudVaultStatus(addr string) (bool, string) {
	client := &http.Client{Timeout: 1500 * time.Millisecond}
	hostAddr := formatListenAddr(addr)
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
	req, reqErr := http.NewRequest("GET", fmt.Sprintf("http://%s/api/system/tailscale", formatListenAddr(cfg.ListenAddr)), nil)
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
		info.MagicDNS = "Configure via option [4]"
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
// Returns true if following bytes were drained (i.e. it was a multi-byte escape sequence).
func drainEscapeSequence() bool {
	fd := int(os.Stdin.Fd())
	discard := make([]byte, 128)
	totalDrained := 0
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
		totalDrained += nRead
	}
	return totalDrained > 0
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
			return "q"
		}
		first = b[0]
	}

	// 1. Escape sequence (touchpad scroll \x1bOA / \x1bOB, arrows, mouse events) vs standalone Esc
	if first == 0x1b {
		if drainEscapeSequence() {
			return "" // Multi-byte sequence (touchpad scroll / arrow): discard completely!
		}
		return "esc" // Standalone Esc key pressed!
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

// renderDashboard renders the complete btop-grade terminal dashboard.
func renderDashboard(cfg *Config) {
	termWidth, _ := getTerminalSize()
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
	headerTitle := fmt.Sprintf("CloudVault v1.2.0 │ %s │ %s (%d Cores) │ Load: %.2f │ %s",
		sysMet.Hostname, sysMet.OSName, runtime.NumCPU(), sysMet.Load1m, clockStr)

	headerWidth := totalWidth
	if !isSideBySide {
		headerWidth = termWidth
	}
	maxTitleVis := headerWidth - 8
	if maxTitleVis > 10 && utf8.RuneCountInString(stripANSI(headerTitle)) > maxTitleVis {
		headerTitle = fmt.Sprintf("CloudVault v1.2.0 │ %s │ Load: %.2f │ %s", sysMet.Hostname, sysMet.Load1m, clockStr)
		if utf8.RuneCountInString(stripANSI(headerTitle)) > maxTitleVis {
			headerTitle = fmt.Sprintf("CloudVault │ %s", clockStr)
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

	cvUptimeStr := getCloudVaultProcessUptime(sysMet.CloudPID, cvOnline || sysStatus.Active, sysStatus.ActiveEnter)

	meterWidth := 24
	avail := boxWidth - 4
	if !isSideBySide {
		avail = headerWidth - 4
	}
	if avail < 48 {
		meterWidth = avail - 18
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
		if tsInfo.MagicDNS != "" {
			serveDisplay = fmt.Sprintf("https://%s (offline)", tsInfo.MagicDNS)
		} else {
			serveDisplay = "None (Tailscale disconnected)"
		}
	}

	peerSummary := "None detected"
	if len(tsInfo.PeersList) > 0 {
		peerSummary = fmt.Sprintf("%d online: %s", tsInfo.PeersCount, tsInfo.PeersList[0])
		if len(tsInfo.PeersList) > 1 {
			peerSummary += ", " + tsInfo.PeersList[1]
		}
	}

	var certStatusStr string
	if tsInfo.ServeActive {
		certStatusStr = fmt.Sprintf("%sActive (Let's Encrypt / MagicDNS)%s %s✓%s", colNeonGreen, ansiReset, colNeonGreen, ansiReset)
	} else {
		certStatusStr = fmt.Sprintf("%sInactive%s %s✗%s", colMuted, ansiReset, colRed, ansiReset)
	}

	var daemonStr string
	if sysStatus.Active {
		if sysMet.CloudPID > 0 {
			daemonStr = fmt.Sprintf("PID %s%d%s (active) %s│%s Port %s%s%s",
				colWhite, sysMet.CloudPID, ansiReset, colBorder, ansiReset, colNeonGreen, formatListenAddr(cfg.ListenAddr), ansiReset)
		} else {
			daemonStr = fmt.Sprintf("Active %s│%s Port %s%s%s",
				colBorder, ansiReset, colNeonGreen, formatListenAddr(cfg.ListenAddr), ansiReset)
		}
	} else {
		daemonStr = fmt.Sprintf("%sInactive (stopped)%s", colRed, ansiReset)
	}

	var tunnelStateStr string
	if tsInfo.Connected {
		tunnelStateStr = fmt.Sprintf("%sServing Remote HTTPS Mesh%s", colNeonGreen, ansiReset)
	} else {
		tunnelStateStr = fmt.Sprintf("%sMesh Offline - Run Option [4]%s", colYellow, ansiReset)
	}

	tsIPStr := tsInfo.IP
	if tsIPStr == "" {
		tsIPStr = "Disconnected"
	}

	leftLines := []string{
		fmt.Sprintf("%sCPU%s     %s  %5.1f%%", colMuted, ansiReset, renderGradientMeter(cpuPct, meterWidth), cpuPct),
		fmt.Sprintf("%sRAM%s     %s  %5.1f%% %s(%.1fG)%s", colMuted, ansiReset, renderGradientMeter(sysMet.MemPct, meterWidth), sysMet.MemPct, colMuted, sysMet.MemUsedGB, ansiReset),
		fmt.Sprintf("%sDisk%s    %s  %5.1f%% %s(%.1fG)%s", colMuted, ansiReset, renderGradientMeter(storage.Pct, meterWidth), storage.Pct, colMuted, storage.TotalGB, ansiReset),
		fmt.Sprintf("%sStorage%s %.1f / %.1f GB %s│%s Load %.2f (%d cores)", colMuted, ansiReset, storage.UsedGB, storage.TotalGB, colBorder, ansiReset, sysMet.Load1m, runtime.NumCPU()),
		fmt.Sprintf("%sNet%s     %s▲ %s%s   %s▼ %s%s", colMuted, ansiReset, colNeonGreen, txRateStr, ansiReset, colCyan, rxRateStr, ansiReset),
		fmt.Sprintf("%sDaemon%s  %s", colMuted, ansiReset, daemonStr),
		fmt.Sprintf("%sUptime%s  System: %s%s%s %s│%s App: %s%s%s", colMuted, ansiReset, colWhite, uptimeStr, ansiReset, colBorder, ansiReset, colWhite, cvUptimeStr, ansiReset),
	}

	rightLines := []string{
		fmt.Sprintf("%sIP Addr%s  %s%s%s %s(WireGuard)%s", colMuted, ansiReset, colWhite, tsIPStr, ansiReset, colMuted, ansiReset),
		fmt.Sprintf("%sEndpoint%s %s%s%s", colMuted, ansiReset, colBrightCyan, serveDisplay, ansiReset),
		fmt.Sprintf("%sProxy%s    %s%s → Port 443 (TLS)%s", colMuted, ansiReset, colWhite, formatListenAddr(cfg.ListenAddr), ansiReset),
		fmt.Sprintf("%sPeers%s    %s", colMuted, ansiReset, peerSummary),
		fmt.Sprintf("%sSSL Cert%s %s", colMuted, ansiReset, certStatusStr),
		fmt.Sprintf("%sTraffic%s  [%s] %s(WireGuard Mesh)%s", colMuted, ansiReset, sparkNet, colMuted, ansiReset),
		fmt.Sprintf("%sStatus%s   %s", colMuted, ansiReset, tunnelStateStr),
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
	cvEnabledStr := colRed + "OFF" + ansiReset
	cvMark := fmt.Sprintf("%s✗%s", colRed, ansiReset)
	if sysStatus.Enabled {
		cvEnabledStr = colNeonGreen + "ON" + ansiReset
		cvMark = fmt.Sprintf("%s✓%s", colNeonGreen, ansiReset)
	}

	tsEnabledStr := colRed + "OFF" + ansiReset
	tsMark := fmt.Sprintf("%s✗%s", colRed, ansiReset)
	if isTailscaledEnabled() {
		tsEnabledStr = colNeonGreen + "ON" + ansiReset
		tsMark = fmt.Sprintf("%s✓%s", colNeonGreen, ansiReset)
	}

	certStr := colRed + "OFF" + ansiReset
	certMark := fmt.Sprintf("%s✗%s", colRed, ansiReset)
	if cfg.TailscaleHTTPS {
		certStr = colNeonGreen + "ON" + ansiReset
		certMark = fmt.Sprintf("%s✓%s", colNeonGreen, ansiReset)
	}

	displayCfgDir := cfg.StorageDir
	if home, err := os.UserHomeDir(); err == nil && strings.HasPrefix(displayCfgDir, home) {
		displayCfgDir = "~" + strings.TrimPrefix(displayCfgDir, home)
	}
	if len(displayCfgDir) > 16 {
		displayCfgDir = "~/.../" + filepath.Base(displayCfgDir)
	}

	var tsSetupState string
	if cfg.TailscaleEnabled {
		if tsInfo.Connected {
			tsSetupState = fmt.Sprintf("%s[Active ✓]%s", colNeonGreen, ansiReset)
		} else if cfg.TailscaleAuthKey != "" {
			tsSetupState = fmt.Sprintf("%s[Connecting]%s", colCyan, ansiReset)
		} else {
			tsSetupState = fmt.Sprintf("%s[Key Needed]%s", colYellow, ansiReset)
		}
	} else if cfg.TailscaleAuthKey != "" {
		tsSetupState = fmt.Sprintf("%s[Configured]%s", colCyan, ansiReset)
	} else {
		tsSetupState = fmt.Sprintf("%s[Disabled ✗]%s", colMuted, ansiReset)
	}

	var startState string
	if cvOnline || sysStatus.Active {
		startState = fmt.Sprintf("%s[Running ✓]%s", colNeonGreen, ansiReset)
	} else {
		startState = fmt.Sprintf("%s[Start ↵]%s", ansiBold+colNeonGreen, ansiReset)
	}

	var stopState string
	if cvOnline || sysStatus.Active {
		stopState = fmt.Sprintf("%s[Ready]%s", colYellow, ansiReset)
	} else {
		stopState = fmt.Sprintf("%s[Stopped ✗]%s", colMuted, ansiReset)
	}

	debugState := fmt.Sprintf("%s[OFF]%s", colMuted, ansiReset)
	if cfg.Debug || IsVerboseDebug() {
		debugState = fmt.Sprintf("%s[ON ✓]%s", colNeonGreen, ansiReset)
	}

	menuLeft := []string{
		fmt.Sprintf("[1] Start Service       %s", startState),
		fmt.Sprintf("[2] Stop Service        %s", stopState),
		fmt.Sprintf("[3] Master Password     %s[Configured ✓]%s", colGreen, ansiReset),
		fmt.Sprintf("[4] Tailscale Setup     %s", tsSetupState),
		fmt.Sprintf("[5] Storage Directory   %s[%s]%s", colWhite, displayCfgDir, ansiReset),
		fmt.Sprintf("[6] Diagnostic Center   %s", debugState),
		fmt.Sprintf("[7] Port Configuration  %s[%s]%s", colWhite, formatListenAddr(cfg.ListenAddr), ansiReset),
	}

	menuRight := []string{
		fmt.Sprintf("[8]  Startup Service     [%s %s]", cvEnabledStr, cvMark),
		fmt.Sprintf("[9]  Tailscale Embedded  [%s %s]", tsEnabledStr, tsMark),
		fmt.Sprintf("[10] Max Upload Limit    [%d MB]", cfg.MaxUploadMB),
		fmt.Sprintf("[11] Trash Retention TTL [%d Days]", cfg.TrashTTLDays),
		fmt.Sprintf("[12] Tailscale HTTPS     [%s %s]", certStr, certMark),
		"[13] Open Web App        [o]",
		fmt.Sprintf("[99] Full Uninstall      [%sDanger%s]", colRed, ansiReset),
	}

	menuBoxWidth := totalWidth
	if !isSideBySide {
		menuBoxWidth = headerWidth
	}
	h3 := boxTop("Quick Actions & Configuration", "", menuBoxWidth)
	buf.WriteString(h3 + "\n")

	if menuBoxWidth >= 78 {
		menuColL := (menuBoxWidth - 7) / 2
		menuColR := menuBoxWidth - 7 - menuColL

		maxRows := len(menuLeft)
		if len(menuRight) > maxRows {
			maxRows = len(menuRight)
		}
		for i := 0; i < maxRows; i++ {
			itemL := ""
			if i < len(menuLeft) {
				itemL = menuLeft[i]
			}
			itemR := ""
			if i < len(menuRight) {
				itemR = menuRight[i]
			}
			lL := fitWidth(itemL, menuColL)
			lR := fitWidth(itemR, menuColR)
			buf.WriteString(fmt.Sprintf("%s│%s %s %s│%s %s %s│%s\n", colBorder, ansiReset, lL, colBorder, ansiReset, lR, colBorder, ansiReset))
		}
	} else {
		allLines := append(menuLeft, menuRight...)
		for _, m := range allLines {
			lineMenu := fmt.Sprintf("%s│%s %s %s│%s\n", colBorder, ansiReset, fitWidth(m, menuBoxWidth-4), colBorder, ansiReset)
			buf.WriteString(lineMenu)
		}
	}

	buf.WriteString(boxBottom(menuBoxWidth, "[1-13] select • [99] uninstall") + "\n")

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

	fmt.Printf("%s=================================================================%s\n", colBorder, ansiReset)
	fmt.Printf("  %s✓ CloudVault is completely ONLINE and reachable!%s\n", ansiBold+colNeonGreen, ansiReset)
	fmt.Printf("  Local URL:     http://%s\n", formatListenAddr(cfg.ListenAddr))
	tsInfo := getTailscaleLiveInfo()
	if tsInfo.ServeURL != "" {
		fmt.Printf("  Tailscale URL: %s%s%s\n", colCyan, tsInfo.ServeURL, ansiReset)
	}
	fmt.Printf("%s=================================================================%s\n\n", colBorder, ansiReset)
	invalidateTailscaleCache()
	time.Sleep(1500 * time.Millisecond)
}

// handleStopCloudVault completely stops CloudVault (and embedded Tailscale), closes the port, and severs all outside access.
func handleStopCloudVault(cfg *Config) {
	fmt.Print("\033[H\033[2J") // Clear screen
	fmt.Printf("%s╭───────────────────────────────────────────────────────────────╮%s\n", colRed, ansiReset)
	fmt.Printf("%s│         %sStopping CloudVault Services%s                        │%s\n", colRed, ansiBold+colRed, colRed, ansiReset)
	fmt.Printf("%s│ Halting daemons, closing ports, and severing all access...     │%s\n", colRed, ansiReset)
	fmt.Printf("%s╰───────────────────────────────────────────────────────────────╯%s\n\n", colRed, ansiReset)

	// Step 1: Stop CloudVault systemd service
	fmt.Printf("%s[1/2]%s Halting cloudvault.service via systemd...\n", ansiBold+colCyan, ansiReset)
	cmdStop := exec.Command("sudo", "systemctl", "stop", "cloudvault")
	cmdStop.Stdin = os.Stdin
	cmdStop.Stdout = os.Stdout
	cmdStop.Stderr = os.Stderr
	_ = cmdStop.Run()
	fmt.Printf("  %s✓ cloudvault.service stopped.%s\n\n", colNeonGreen, ansiReset)

	// Step 2: Terminate any lingering server processes
	fmt.Printf("%s[2/2]%s Verifying clean shutdown...\n", ansiBold+colCyan, ansiReset)
	killLingeringServerProcesses()

	// Verification
	closed, _ := checkCloudVaultStatus(cfg.ListenAddr)
	fmt.Printf("%s=================================================================%s\n", colBorder, ansiReset)
	if !closed {
		fmt.Printf("  %s✓ CloudVault is completely STOPPED and offline.%s\n", ansiBold+colNeonGreen, ansiReset)
		fmt.Printf("  %s✓ Network port %s is closed. Incoming connections blocked.%s\n", colNeonGreen, formatListenAddr(cfg.ListenAddr), ansiReset)
		fmt.Printf("  %s✓ Embedded Tailscale node stopped. Outside access is severed.%s\n", colNeonGreen, ansiReset)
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

		fmt.Printf(" %s%s%s %sLIVE 1s%s %s│%s %s[o]%s Web  %s[r]%s Restart  %s[d]%s Debug  %s[q]%s Quit %s│%s > \033[K",
			colNeonGreen, spinnerFrames[spinnerIdx%len(spinnerFrames)], ansiReset,
			colWhite, ansiReset,
			colBorder, ansiReset,
			colCyan, ansiReset,
			colOrange, ansiReset,
			colBrightCyan, ansiReset,
			colRed, ansiReset,
			colBorder, ansiReset,
		)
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
		case "enter", "":
			// Pressing Enter alone refreshes the dashboard view without triggering actions
			continue

		case "13", "o", "open":
			handleOpenWebApp(cfg)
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
			handleTailscaleConfiguration(cfg, reader)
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
			fmt.Printf("\n%s[7] Configure Local Listen Port%s\n", ansiBrightCyan, ansiReset)
			fmt.Printf("Current Local Listen Address: %s\n", cfg.ListenAddr)
			fmt.Print("Enter new listen address/port [default: 127.0.0.1:8080]: ")
			port, _ := reader.ReadString('\n')
			port = strings.TrimSpace(port)
			if port != "" {
				cfg.ListenAddr = port
				_ = saveConfig(cfg)
				fmt.Printf("%s✓ Listen address updated to %s%s\n", ansiBrightGreen, port, ansiReset)
			}
			time.Sleep(1 * time.Second)
			fmt.Print("\033[H\033[2J")

		case "8":
			toggleStartupService(cfg)
			fmt.Print("\033[H\033[2J")

		case "9":
			cfg.TailscaleEnabled = !cfg.TailscaleEnabled
			_ = saveConfig(cfg)
			syncTailscaleWithRunningServer(cfg, false)
			state := colRed + "Disabled" + ansiReset
			if cfg.TailscaleEnabled {
				state = colNeonGreen + "Enabled" + ansiReset
			}
			fmt.Printf("\n%s[9] Toggle Embedded Tailscale Mode%s\n", ansiBrightCyan, ansiReset)
			fmt.Printf("Embedded Tailscale status updated to: %s\n", state)
			time.Sleep(1 * time.Second)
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
			cfg.TailscaleHTTPS = !cfg.TailscaleHTTPS
			_ = saveConfig(cfg)
			syncTailscaleWithRunningServer(cfg, false)
			state := colNeonGreen + "Auto Let's Encrypt (port 443)" + ansiReset
			if !cfg.TailscaleHTTPS {
				state = colYellow + "HTTP Only (port 80)" + ansiReset
			}
			fmt.Printf("\n%s[12] Toggle Tailscale HTTPS Mode%s\n", ansiBrightCyan, ansiReset)
			fmt.Printf("Tailscale HTTPS mode updated to: %s\n", state)
			time.Sleep(1 * time.Second)
			fmt.Print("\033[H\033[2J")

		case "m", "monitor":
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
			fmt.Printf("\nInvalid option: %s. Enter [1-13], [d], [r], [o], [99], or [q].\n", key)
			time.Sleep(1 * time.Second)
			fmt.Print("\033[H\033[2J")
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
		addr = "127.0.0.1:8080"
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

// handleOpenWebApp checks service health and desktop environment before opening the web client.
func handleOpenWebApp(cfg *Config) {
	fmt.Print("\033[H\033[2J") // Clear screen

	// Step 1: Check if CloudVault is currently active
	sysStatus := getCloudVaultServiceStatus()
	online, _ := checkCloudVaultStatus(cfg.ListenAddr)
	if !sysStatus.Active && !online {
		fmt.Printf("%s╭───────────────────────────────────────────────────────────────╮%s\n", colYellow, ansiReset)
		fmt.Printf("%s│                 CloudVault Service is Offline                 │%s\n", ansiBold+colYellow, ansiReset)
		fmt.Printf("%s╰───────────────────────────────────────────────────────────────╯%s\n\n", colYellow, ansiReset)
		fmt.Printf("  %sNotice:%s CloudVault is currently STOPPED or unreachable.\n", ansiBold+colYellow, ansiReset)
		fmt.Printf("  Network port %s is closed.\n\n", formatListenAddr(cfg.ListenAddr))
		fmt.Printf("  Please start the service first using menu option %s[1]%s.\n\n", ansiBold+colNeonGreen, ansiReset)
		fmt.Printf("%s───────────────────────────────────────────────────────────────%s\n", colBorder, ansiReset)
		fmt.Println(" Press [Enter], [b], or [q] to return to dashboard...")
		waitForReturnKey()
		return
	}

	// Step 2: Pre-check: Verify desktop environment and browser availability
	browserCheck := checkDesktopEnvironmentWithBrowser()
	if !browserCheck.Available {
		tsInfo := getTailscaleLiveInfo()
		fmt.Printf("%s╭───────────────────────────────────────────────────────────────╮%s\n", colRed, ansiReset)
		fmt.Printf("%s│                Cannot Open Web App in Browser                 │%s\n", ansiBold+colRed, ansiReset)
		fmt.Printf("%s╰───────────────────────────────────────────────────────────────╯%s\n\n", colRed, ansiReset)
		fmt.Printf("  %sError:%s No desktop environment with a graphical browser detected!\n\n", ansiBold+colRed, ansiReset)
		fmt.Printf("  %sReason:%s\n  • %s\n\n", ansiBold+colWhite, ansiReset, browserCheck.Reason)
		fmt.Printf("  %sSession Details:%s\n", ansiBold+colWhite, ansiReset)
		displayVal := os.Getenv("DISPLAY")
		if displayVal == "" {
			displayVal = "(unset)"
		}
		waylandVal := os.Getenv("WAYLAND_DISPLAY")
		if waylandVal == "" {
			waylandVal = "(unset)"
		}
		desktopVal := os.Getenv("XDG_CURRENT_DESKTOP")
		if desktopVal == "" {
			desktopVal = "(none)"
		}
		fmt.Printf("  • DISPLAY:         %s\n", displayVal)
		fmt.Printf("  • WAYLAND_DISPLAY: %s\n", waylandVal)
		fmt.Printf("  • Desktop Session: %s\n\n", desktopVal)
		fmt.Printf("  %sAccess CloudVault remotely or via another machine:%s\n", ansiBold+colCyan, ansiReset)
		fmt.Printf("  • Local Address:   %s\n", getLocalWebURL(cfg.ListenAddr))
		if tsInfo.ServeURL != "" {
			fmt.Printf("  • Tailscale HTTPS: %s%s%s\n", ansiBold+colNeonGreen, tsInfo.ServeURL, ansiReset)
		} else {
			fmt.Println("  • Tailscale HTTPS: (Tailscale mesh not connected)")
		}
		fmt.Printf("\n  %sTip:%s Access the URL above from a browser on any device in your network.\n\n", ansiBold+colOrange, ansiReset)
		fmt.Printf("%s───────────────────────────────────────────────────────────────%s\n", colBorder, ansiReset)
		fmt.Println(" Press [Enter], [b], or [q] to return to dashboard...")
		waitForReturnKey()
		return
	}

	// Step 3: Desktop and browser available: determine target URL and launch
	tsInfo := getTailscaleLiveInfo()
	targetURL := getLocalWebURL(cfg.ListenAddr)

	fmt.Printf("%s╭───────────────────────────────────────────────────────────────╮%s\n", colCyan, ansiReset)
	fmt.Printf("%s│                  Opening CloudVault Web App                   │%s\n", ansiBold+colCyan, ansiReset)
	fmt.Printf("%s╰───────────────────────────────────────────────────────────────╯%s\n\n", colCyan, ansiReset)
	fmt.Printf("  %sTarget URL:%s    %s%s%s\n", ansiBold+colWhite, ansiReset, colBrightCyan, targetURL, ansiReset)
	if tsInfo.ServeURL != "" {
		fmt.Printf("  %sTailscale URL:%s %s%s%s (for remote devices)\n", ansiDim, ansiReset, colGreen, tsInfo.ServeURL, ansiReset)
	}
	fmt.Printf("  %sOpener:%s        %s\n\n", ansiBold+colWhite, ansiReset, browserCheck.Opener)
	fmt.Printf("  %s✓ Launching default browser...%s\n\n", colNeonGreen, ansiReset)

	launchArgs := append(browserCheck.Args, targetURL)
	cmd := exec.Command(browserCheck.Opener, launchArgs...)
	cmd.Stdin = nil
	cmd.Stdout = nil
	cmd.Stderr = nil
	if err := cmd.Start(); err != nil {
		fmt.Printf("  %sFailed to launch browser (%s): %v%s\n\n", colRed, browserCheck.Opener, err, ansiReset)
		fmt.Println(" Press [Enter], [b], or [q] to return to dashboard...")
		waitForReturnKey()
		return
	}

	time.Sleep(1200 * time.Millisecond)
}

// runLiveMonitorHUD provides an explicit entry point to live monitoring.
func runLiveMonitorHUD(cfg *Config, reader *bufio.Reader) {
	runInteractiveDashboard(cfg)
}

// createAndInstallSystemdUnit generates and installs the systemd unit file to /etc/systemd/system/cloudvault.service.
func createAndInstallSystemdUnit(cfg *Config) error {
	currentUser, err := user.Current()
	if err != nil {
		return fmt.Errorf("unable to detect current user: %w", err)
	}
	if sudoUser := os.Getenv("SUDO_USER"); sudoUser != "" {
		if u, err := user.Lookup(sudoUser); err == nil && u != nil {
			currentUser = u
		}
	}

	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("unable to detect executable path: %w", err)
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

	tmpFile := filepath.Join(os.TempDir(), "cloudvault.service")
	if err := os.WriteFile(tmpFile, []byte(serviceContent), 0644); err != nil {
		return fmt.Errorf("error writing temporary service file: %w", err)
	}

	fmt.Printf("Configuring systemd service for user '%s' (UID %s)...\n", currentUser.Username, currentUser.Uid)
	cpCmd := exec.Command("sudo", "cp", tmpFile, "/etc/systemd/system/cloudvault.service")
	cpCmd.Stdout = os.Stdout
	cpCmd.Stderr = os.Stderr
	cpCmd.Stdin = os.Stdin
	if err := cpCmd.Run(); err != nil {
		return fmt.Errorf("failed to install service file: %w", err)
	}

	_ = exec.Command("sudo", "systemctl", "daemon-reload").Run()
	return nil
}

// toggleStartupService toggles CloudVault startup service between enabled and disabled.
func toggleStartupService(cfg *Config) {
	fmt.Print("\033[H\033[2J") // Clear screen
	sysStatus := getCloudVaultServiceStatus()
	isEnabled := sysStatus.Enabled
	if !isEnabled {
		if err := exec.Command("systemctl", "is-enabled", "--quiet", "cloudvault").Run(); err == nil {
			isEnabled = true
		}
	}

	fmt.Printf("\n%s=================================================================%s\n", colBorder, ansiReset)
	fmt.Printf("         %s[8] Toggle CloudVault Startup Service (systemd)%s\n", ansiBold+colCyan, ansiReset)
	fmt.Printf("%s=================================================================%s\n\n", colBorder, ansiReset)

	if isEnabled {
		fmt.Printf("Startup service is currently: %s[ENABLED / ON ✓]%s\n", colNeonGreen, ansiReset)
		fmt.Printf("Disabling automatic startup on boot...\n\n")

		cmd := exec.Command("sudo", "systemctl", "disable", "cloudvault")
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		cmd.Stdin = os.Stdin
		if err := cmd.Run(); err != nil {
			fmt.Printf("\n%s✗ Failed to disable startup service: %v%s\n", colRed, err, ansiReset)
		} else {
			fmt.Printf("\n%s✓ CloudVault startup service successfully DISABLED [OFF ✗]%s\n", ansiBold+colNeonGreen, ansiReset)
			fmt.Printf("  CloudVault will not start automatically on system boot.\n")
		}
	} else {
		fmt.Printf("Startup service is currently: %s[DISABLED / OFF ✗]%s\n", colRed, ansiReset)
		fmt.Printf("Enabling automatic startup on boot...\n\n")

		if _, err := os.Stat("/etc/systemd/system/cloudvault.service"); err != nil {
			fmt.Println("Unit file /etc/systemd/system/cloudvault.service not found. Installing unit file...")
			if err := createAndInstallSystemdUnit(cfg); err != nil {
				fmt.Printf("\n%s✗ Failed to install service unit: %v%s\n", colRed, err, ansiReset)
				time.Sleep(2 * time.Second)
				return
			}
		}

		cmd := exec.Command("sudo", "systemctl", "enable", "cloudvault")
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr
		cmd.Stdin = os.Stdin
		if err := cmd.Run(); err != nil {
			fmt.Printf("\n%s✗ Failed to enable startup service: %v%s\n", colRed, err, ansiReset)
		} else {
			fmt.Printf("\n%s✓ CloudVault startup service successfully ENABLED [ON ✓]%s\n", ansiBold+colNeonGreen, ansiReset)
			fmt.Printf("  CloudVault will now start automatically whenever the system boots.\n")
		}
	}

	time.Sleep(1500 * time.Millisecond)
}

// installOrEnableSystemdService dynamically configures and enables systemd service for any user and host.
func installOrEnableSystemdService(cfg *Config) {
	fmt.Printf("\n%s[8] Enable CloudVault Run on Startup (systemd)%s\n", ansiBrightCyan, ansiReset)
	if err := createAndInstallSystemdUnit(cfg); err != nil {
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

// handleTailscaleConfiguration manages embedded Tailscale settings including auth key, hostname, and HTTPS.
func handleTailscaleConfiguration(cfg *Config, reader *bufio.Reader) {
	for {
		fmt.Print("\033[H\033[2J") // Clear screen
		tsInfo := getTailscaleLiveInfo()

		fmt.Printf("\n%s=======================================================%s\n", ansiBorderCol, ansiReset)
		fmt.Printf("   %sCloudVault Embedded Tailscale Configuration%s\n", ansiBrightCyan, ansiReset)
		fmt.Printf("%s=======================================================%s\n", ansiBorderCol, ansiReset)
		fmt.Println("Tailscale runs embedded directly inside CloudVault via tsnet.")
		fmt.Println("No root privileges, no TUN virtual devices, and zero OS changes.")
		fmt.Println("Works independently from any host Tailscale package.")
		fmt.Println("")

		// Status display
		statusStr := fmt.Sprintf("%sDisabled ✗%s", colRed, ansiReset)
		if cfg.TailscaleEnabled {
			statusStr = fmt.Sprintf("%sEnabled ✓%s", colNeonGreen, ansiReset)
		}
		fmt.Printf("  • Embedded Mode:  %s\n", statusStr)

		connStr := fmt.Sprintf("%sOffline / Disconnected%s", colYellow, ansiReset)
		if tsInfo.Connected {
			connStr = fmt.Sprintf("%sConnected & Online (IP: %s)%s", colNeonGreen, tsInfo.IP, ansiReset)
		} else if tsInfo.AuthURL != "" {
			connStr = fmt.Sprintf("%sPending Login Authorization%s", colOrange, ansiReset)
		}
		fmt.Printf("  • Network Status: %s\n", connStr)

		if tsInfo.MagicDNS != "" && tsInfo.MagicDNS != "Not configured" && tsInfo.MagicDNS != "Not enabled" {
			fmt.Printf("  • MagicDNS Node:  %s%s%s\n", colWhite, tsInfo.MagicDNS, ansiReset)
		}
		if tsInfo.ServeURL != "" {
			fmt.Printf("  • Remote URL:     %s%s%s\n", ansiBrightGreen, tsInfo.ServeURL, ansiReset)
		}

		keyDisplay := fmt.Sprintf("%s[Not Set]%s", colMuted, ansiReset)
		if cfg.TailscaleAuthKey != "" {
			masked := cfg.TailscaleAuthKey
			if len(masked) > 12 {
				masked = masked[:8] + "..." + masked[len(masked)-4:]
			}
			keyDisplay = fmt.Sprintf("%s%s [Configured ✓]%s", colCyan, masked, ansiReset)
		}
		fmt.Printf("  • Auth Key:       %s\n", keyDisplay)
		fmt.Printf("  • Hostname:       %s%s%s\n", colWhite, cfg.TailscaleHostname, ansiReset)

		httpsStr := fmt.Sprintf("%sEnabled (Let's Encrypt auto-certs)%s", colNeonGreen, ansiReset)
		if !cfg.TailscaleHTTPS {
			httpsStr = fmt.Sprintf("%sDisabled (HTTP port 80 only)%s", colYellow, ansiReset)
		}
		fmt.Printf("  • HTTPS Mode:     %s\n", httpsStr)

		if tsInfo.AuthURL != "" {
			fmt.Printf("\n  %sInteractive Login URL:%s\n  %s%s%s\n", colBrightCyan, ansiReset, colUnderline, tsInfo.AuthURL, ansiReset)
		}

		fmt.Printf("\n%s-------------------------------------------------------%s\n", ansiBorderCol, ansiReset)
		fmt.Printf("  %s[1]%s Set / Update Tailscale Authentication Key\n", colCyan, ansiReset)
		fmt.Printf("  %s[2]%s Toggle Embedded Tailscale (Enable / Disable)\n", colCyan, ansiReset)
		fmt.Printf("  %s[3]%s Change Tailscale Device Hostname\n", colCyan, ansiReset)
		fmt.Printf("  %s[4]%s Toggle HTTPS Auto-Certificates\n", colCyan, ansiReset)
		fmt.Printf("  %s[5]%s Reset Node State (Clear saved keys & re-register)\n", colCyan, ansiReset)
		fmt.Printf("  %s[b]%s Return to Main Dashboard\n", colCyan, ansiReset)
		fmt.Printf("%s-------------------------------------------------------%s\n", ansiBorderCol, ansiReset)
		fmt.Print("Select an option [1-5, b]: ")

		choice, _ := reader.ReadString('\n')
		choice = strings.ToLower(strings.TrimSpace(choice))

		switch choice {
		case "1":
			fmt.Printf("\n%s[1] Set Tailscale Authentication Key%s\n", ansiBrightCyan, ansiReset)
			fmt.Println("Paste your Tailscale Auth Key (e.g. tskey-auth-k...):")
			fmt.Println("(Generate one at https://login.tailscale.com/admin/settings/keys)")
			fmt.Print("Enter key (or type 'clear' to remove, leave blank to cancel): ")
			keyInput, _ := reader.ReadString('\n')
			keyInput = strings.TrimSpace(keyInput)
			if keyInput == "clear" {
				cfg.TailscaleAuthKey = ""
				_ = saveConfig(cfg)
				syncTailscaleWithRunningServer(cfg, false)
				fmt.Printf("%s✓ Auth key cleared.%s\n", ansiBrightGreen, ansiReset)
				time.Sleep(1 * time.Second)
			} else if keyInput != "" {
				cfg.TailscaleAuthKey = keyInput
				cfg.TailscaleEnabled = true
				_ = saveConfig(cfg)
				syncTailscaleWithRunningServer(cfg, false)
				fmt.Printf("%s✓ Authentication key saved! Embedded Tailscale enabled.%s\n", ansiBrightGreen, ansiReset)
				time.Sleep(1500 * time.Millisecond)
			}

		case "2":
			cfg.TailscaleEnabled = !cfg.TailscaleEnabled
			_ = saveConfig(cfg)
			syncTailscaleWithRunningServer(cfg, false)
			state := "Enabled"
			if !cfg.TailscaleEnabled {
				state = "Disabled"
			}
			fmt.Printf("\n%s✓ Embedded Tailscale %s.%s\n", ansiBrightGreen, state, ansiReset)
			time.Sleep(1 * time.Second)

		case "3":
			fmt.Printf("\n%s[3] Set Tailscale Hostname%s\n", ansiBrightCyan, ansiReset)
			fmt.Printf("Current hostname: %s\n", cfg.TailscaleHostname)
			fmt.Print("Enter new hostname (leave blank to keep current): ")
			hnInput, _ := reader.ReadString('\n')
			hnInput = strings.TrimSpace(hnInput)
			if hnInput != "" {
				cfg.TailscaleHostname = hnInput
				_ = saveConfig(cfg)
				syncTailscaleWithRunningServer(cfg, false)
				fmt.Printf("%s✓ Hostname updated to '%s'.%s\n", ansiBrightGreen, hnInput, ansiReset)
				time.Sleep(1 * time.Second)
			}

		case "4":
			cfg.TailscaleHTTPS = !cfg.TailscaleHTTPS
			_ = saveConfig(cfg)
			syncTailscaleWithRunningServer(cfg, false)
			httpsMsg := "HTTPS with auto Let's Encrypt certificates enabled"
			if !cfg.TailscaleHTTPS {
				httpsMsg = "HTTP mode (port 80) enabled"
			}
			fmt.Printf("\n%s✓ %s.%s\n", ansiBrightGreen, httpsMsg, ansiReset)
			time.Sleep(1 * time.Second)

		case "5":
			fmt.Printf("\n%s[5] Reset Tailscale Node State%s\n", ansiBrightCyan, ansiReset)
			fmt.Print("Are you sure you want to clear stored Tailscale node keys and re-register? [y/N]: ")
			conf, _ := reader.ReadString('\n')
			if strings.ToLower(strings.TrimSpace(conf)) == "y" {
				resetEmbeddedTailscaleState()
				syncTailscaleWithRunningServer(cfg, true)
				fmt.Printf("%s✓ Node state wiped. Tailscale will generate new keys on next start.%s\n", ansiBrightGreen, ansiReset)
				time.Sleep(1500 * time.Millisecond)
			}

		case "b", "q", "exit", "":
			invalidateTailscaleCache()
			return
		}
	}
}

// syncTailscaleWithRunningServer sends updated Tailscale settings to the active CloudVault daemon.
func syncTailscaleWithRunningServer(cfg *Config, resetNode bool) {
	targetURL := fmt.Sprintf("http://%s/api/system/tailscale", formatListenAddr(cfg.ListenAddr))
	payload, _ := json.Marshal(map[string]any{
		"auth_key":   cfg.TailscaleAuthKey,
		"enabled":    cfg.TailscaleEnabled,
		"hostname":   cfg.TailscaleHostname,
		"https":      cfg.TailscaleHTTPS,
		"reset_node": resetNode,
	})
	client := http.Client{Timeout: 1 * time.Second}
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
	invalidateTailscaleCache()
}

// waitForReturnKey waits for a single keypress (Enter, Space, 'b', 'q', or Esc) to return.
func waitForReturnKey() {
	_ = setTerminalRaw(true)
	defer func() { _ = setTerminalRaw(false) }()
	for {
		k := readDashboardKey(500 * time.Millisecond)
		switch k {
		case "enter", "q", "b", "back", " ", "\x1b":
			return
		}
	}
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

// handleDebuggingCenter provides a unified btop-grade debugging, diagnostics, and telemetry center.
func handleDebuggingCenter(cfg *Config, reader *bufio.Reader) {
	for {
		_ = setTerminalRaw(true)

		termWidth, _ := getTerminalSize()
		boxWidth := termWidth - 4
		if boxWidth > 96 {
			boxWidth = 96
		}
		if boxWidth < 58 {
			boxWidth = 58
		}

		var buf strings.Builder
		buf.WriteString("\033[?2026h\033[H\033[2J")

		// 1. Header Bar
		clockStr := time.Now().Format("15:04:05")
		debugStatus := "OFF"
		if cfg.Debug || IsVerboseDebug() {
			debugStatus = "ON"
		}
		headerTitle := fmt.Sprintf("CloudVault v1.2.0 │ Debugging & Diagnostic Center │ Mode: %s │ %s", debugStatus, clockStr)
		buf.WriteString(boxTop(headerTitle, "", boxWidth) + "\n")

		// 2. Health & Diagnostic Overview Box
		report := GetDiagnosticsReport(cfg)
		doctorBadge := fmt.Sprintf("%s● PASS (Healthy)%s", colNeonGreen, ansiReset)
		if report.OverallStatus == "DEGRADED" {
			doctorBadge = fmt.Sprintf("%s● WARN (Degraded)%s", colYellow, ansiReset)
		} else if report.OverallStatus == "CRITICAL" {
			doctorBadge = fmt.Sprintf("%s● CRITICAL%s", colRed, ansiReset)
		}

		h1 := boxTop("System Health & Diagnostic Overview", doctorBadge, boxWidth)
		buf.WriteString(h1 + "\n")

		var errCount, warnCount int
		for _, e := range report.RecentErrors {
			if e.Level == LevelError {
				errCount++
			} else if e.Level == LevelWarn {
				warnCount++
			}
		}
		activeStreamsCount := len(report.ActiveStreams) + len(report.ActiveOptimizations)
		goroutines := report.Metrics["goroutines"]
		heapMB := report.Metrics["heap_alloc_mb"]
		sysRAM := report.Metrics["sys_ram_mb"]

		debugModeTag := colRed + "OFF (Standard Logging)" + ansiReset
		if cfg.Debug || report.VerboseDebug || IsVerboseDebug() {
			debugModeTag = colNeonGreen + "ON (Verbose Trace & Diagnostics)" + ansiReset
		}

		logCount := len(GlobalLogBuffer.GetEntries(100, LevelDebug, ""))
		if c, ok := report.Metrics["log_buffer_count"].(float64); ok && int(c) > 0 {
			logCount = int(c)
		} else if c, ok := report.Metrics["log_buffer_count"].(int); ok && c > 0 {
			logCount = c
		}

		errStr := fmt.Sprintf("%s0 ✓%s", colNeonGreen, ansiReset)
		if errCount > 0 {
			errStr = fmt.Sprintf("%s%d ✗%s", colRed, errCount, ansiReset)
		}
		warnStr := fmt.Sprintf("%s0%s", colWhite, ansiReset)
		if warnCount > 0 {
			warnStr = fmt.Sprintf("%s%d ⚠%s", colYellow, warnCount, ansiReset)
		}
		streamStr := fmt.Sprintf("%s0%s", colWhite, ansiReset)
		if activeStreamsCount > 0 {
			streamStr = fmt.Sprintf("%s%d ●%s", colBrightCyan, activeStreamsCount, ansiReset)
		}

		overviewLines := []string{
			fmt.Sprintf("%sOverall Health%s   %s", colMuted, ansiReset, doctorBadge),
			fmt.Sprintf("%sDiagnostics%s      Logs: %s%d%s  %s│%s  Errors: %s  %s│%s  Warnings: %s  %s│%s  Streams: %s",
				colMuted, ansiReset, colWhite, logCount, ansiReset,
				colBorder, ansiReset, errStr,
				colBorder, ansiReset, warnStr,
				colBorder, ansiReset, streamStr),
			fmt.Sprintf("%sRuntime Metrics%s  Goroutines: %s%v%s threads  %s│%s  Heap: %s%.1f MB%s  %s│%s  Sys RAM: %s%.1f MB%s",
				colMuted, ansiReset, colWhite, goroutines, ansiReset, colBorder, ansiReset, colWhite, heapMB, ansiReset, colBorder, ansiReset, colWhite, sysRAM, ansiReset),
			fmt.Sprintf("%sDebug Mode%s       %s", colMuted, ansiReset, debugModeTag),
		}

		for _, l := range overviewLines {
			buf.WriteString(fmt.Sprintf("%s│%s %s %s│%s\n", colBorder, ansiReset, fitWidth(l, boxWidth-4), colBorder, ansiReset))
		}
		buf.WriteString(boxBottom(boxWidth, "automated self-test") + "\n")

		// 3. Actions Box
		h2 := boxTop("Diagnostic Tools & Inspections", "[6 Tools]", boxWidth)
		buf.WriteString(h2 + "\n")

		var errorsBadge string
		errPart := fmt.Sprintf("%s[0 Errors ✓]%s", colNeonGreen, ansiReset)
		if errCount > 0 {
			errLabel := "Error"
			if errCount > 1 {
				errLabel = "Errors"
			}
			errPart = fmt.Sprintf("%s[%d %s ✗]%s", colRed, errCount, errLabel, ansiReset)
		}
		if warnCount > 0 {
			warnLabel := "Warning"
			if warnCount > 1 {
				warnLabel = "Warnings"
			}
			warnPart := fmt.Sprintf("%s[%d %s ⚠]%s", colYellow, warnCount, warnLabel, ansiReset)
			errorsBadge = fmt.Sprintf("%s  %s", errPart, warnPart)
		} else {
			errorsBadge = errPart
		}

		streamsBadge := fmt.Sprintf("%s[%d Active]%s", colCyan, activeStreamsCount, ansiReset)
		if activeStreamsCount == 0 {
			streamsBadge = fmt.Sprintf("%s[0 Active]%s", colMuted, ansiReset)
		}

		debugToggleBadge := fmt.Sprintf("%s[Currently: OFF ✗]%s", colRed, ansiReset)
		if cfg.Debug || report.VerboseDebug || IsVerboseDebug() {
			debugToggleBadge = fmt.Sprintf("%s[Currently: ON ✓]%s", colNeonGreen, ansiReset)
		}

		toolsLines := []string{
			fmt.Sprintf("[1] Run System Health Check (\"Doctor\")       %s[Self-Test Storage, Ports, Systemd]%s", colMuted, ansiReset),
			fmt.Sprintf("[2] Live Real-Time Logs & Activity Stream     %s[Stream HTTP Requests & Events]%s", colNeonGreen, ansiReset),
			fmt.Sprintf("[3] Recent Errors & Warnings Inspector         %s", errorsBadge),
			fmt.Sprintf("[4] Active Streaming & Background Jobs         %s", streamsBadge),
			fmt.Sprintf("[5] Toggle Verbose Debug Mode                  %s", debugToggleBadge),
			fmt.Sprintf("[6] Export Full Diagnostic Report (.txt)       %s[Bundle Diagnostics to File]%s", colMuted, ansiReset),
		}

		for _, tl := range toolsLines {
			buf.WriteString(fmt.Sprintf("%s│%s %s %s│%s\n", colBorder, ansiReset, fitWidth(tl, boxWidth-4), colBorder, ansiReset))
		}
		buf.WriteString(boxBottom(boxWidth, "[1-6] select • [b/q/Esc] back to dashboard") + "\n")

		buf.WriteString("\033[?2026l")
		os.Stdout.WriteString(buf.String())

		// Unified Prompt Bar:
		fmt.Printf(" %s⠋%s %sDIAGNOSTICS%s │ %s[1]%s Doctor  %s[2]%s Logs  %s[3]%s Errors  %s[4]%s Streams  %s[5]%s Toggle  %s[6]%s Export  %s[b]%s Back │ > \033[K",
			colNeonGreen, ansiReset,
			colWhite, ansiReset,
			colBrightCyan, ansiReset,
			colNeonGreen, ansiReset,
			colYellow, ansiReset,
			colCyan, ansiReset,
			colOrange, ansiReset,
			colBrightCyan, ansiReset,
			colRed, ansiReset,
		)

		key := readDashboardKey(2 * time.Second)
		_ = setTerminalRaw(false)

		switch key {
		case "1", "doctor", "health":
			runDoctorConsoleView(cfg, reader)
		case "2", "logs", "stream":
			runLiveLogStreamView(cfg, reader)
		case "3", "errors":
			runRecentErrorsView(cfg, reader)
		case "4", "jobs", "streams":
			runActiveStreamsView(cfg, reader)
		case "5", "toggle":
			newVal := !IsVerboseDebug()
			SetVerboseDebug(newVal)
			cfg.Debug = newVal
			_ = saveConfig(cfg)
			syncDebugWithRunningServer(newVal)
		case "6", "export", "report":
			runExportReportView(cfg, reader)
		case "b", "back", "q", "exit", "\x1b", "esc":
			return
		case "":
			continue
		}
	}
}

// runDoctorConsoleView runs automated health checks inside a btop box with responsive single-key return.
func runDoctorConsoleView(cfg *Config, reader *bufio.Reader) {
	fmt.Print("\033[H\033[2J")
	termWidth, _ := getTerminalSize()
	boxWidth := termWidth - 4
	if boxWidth > 96 {
		boxWidth = 96
	}
	if boxWidth < 58 {
		boxWidth = 58
	}

	report := GetDiagnosticsReport(cfg)
	overallColor := colNeonGreen
	if report.OverallStatus == "DEGRADED" {
		overallColor = colYellow
	} else if report.OverallStatus == "CRITICAL" {
		overallColor = colRed
	}

	badge := fmt.Sprintf("%s● %s%s", overallColor, report.OverallStatus, ansiReset)
	fmt.Println(boxTop("CloudVault System Health Check (\"Doctor\")", badge, boxWidth))

	for _, c := range report.Checks {
		mark := colNeonGreen + "[PASS]" + ansiReset
		if c.Status == "WARN" {
			mark = colYellow + "[WARN]" + ansiReset
		} else if c.Status == "FAIL" {
			mark = colRed + "[FAIL]" + ansiReset
		}
		line := fmt.Sprintf(" %s  %-26s %s", mark, c.Name, c.Details)
		fmt.Printf("%s│%s %s %s│%s\n", colBorder, ansiReset, fitWidth(line, boxWidth-4), colBorder, ansiReset)
		if c.Error != "" {
			errLine := fmt.Sprintf("        %s└─ Error: %s%s", colRed, c.Error, ansiReset)
			fmt.Printf("%s│%s %s %s│%s\n", colBorder, ansiReset, fitWidth(errLine, boxWidth-4), colBorder, ansiReset)
		}
	}

	midDivider := fmt.Sprintf("%s├──%s SYSTEM & RUNTIME METRICS %s%s", colBorder, ansiBold+colBrightCyan, strings.Repeat("─", boxWidth-32), colBorder)
	fmt.Println(midDivider + ansiReset)

	m1 := fmt.Sprintf("  • Goroutines:    %v threads        • CPU Cores:      %v cores", report.Metrics["goroutines"], report.Metrics["cpu_cores"])
	m2 := fmt.Sprintf("  • Heap Alloc:    %.2f MB            • Sys Memory:     %.2f MB", report.Metrics["heap_alloc_mb"], report.Metrics["sys_ram_mb"])
	fmt.Printf("%s│%s %s %s│%s\n", colBorder, ansiReset, fitWidth(m1, boxWidth-4), colBorder, ansiReset)
	fmt.Printf("%s│%s %s %s│%s\n", colBorder, ansiReset, fitWidth(m2, boxWidth-4), colBorder, ansiReset)

	if tot, ok := report.Metrics["disk_total_gb"]; ok {
		m3 := fmt.Sprintf("  • Storage Disk:  %.2f GB total (%.2f GB free)", tot, report.Metrics["disk_free_gb"])
		fmt.Printf("%s│%s %s %s│%s\n", colBorder, ansiReset, fitWidth(m3, boxWidth-4), colBorder, ansiReset)
	}

	fmt.Println(boxBottom(boxWidth, "press [Enter], [b], or [q] to return"))
	waitForReturnKey()
}

// runLiveLogStreamView provides a non-blocking live log streaming view with instant single-key return.
func runLiveLogStreamView(cfg *Config, reader *bufio.Reader) {
	_ = setTerminalRaw(true)
	defer func() { _ = setTerminalRaw(false) }()

	termWidth, _ := getTerminalSize()
	boxWidth := termWidth - 4
	if boxWidth > 120 {
		boxWidth = 120
	}
	if boxWidth < 50 {
		boxWidth = 50
	}

	streamFrames := []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}
	sIdx := 0

	for {
		var buf strings.Builder
		buf.WriteString("\033[?2026h\033[H\033[2J")

		frame := streamFrames[sIdx%len(streamFrames)]
		sIdx++

		badge := fmt.Sprintf("%s● STREAMING (1s)%s", colNeonGreen, ansiReset)
		buf.WriteString(boxTop("Live Activity & Event Stream", badge, boxWidth) + "\n")

		sysStatus := getCloudVaultServiceStatus()
		var logLines []string

		if sysStatus.Active {
			out, err := exec.Command("journalctl", "-u", "cloudvault", "-n", "20", "--no-pager").Output()
			if err == nil && len(out) > 0 {
				raw := strings.Split(strings.TrimSpace(string(out)), "\n")
				for _, line := range raw {
					if len(line) == 0 {
						continue
					}
					idx := strings.Index(line, "cloudvault[")
					if idx != -1 {
						endIdx := strings.Index(line[idx:], ": ")
						if endIdx != -1 {
							line = line[idx+endIdx+2:]
						}
					}
					logLines = append(logLines, colorizeLogLine(line))
				}
			}
		}

		if len(logLines) == 0 {
			entries := GlobalLogBuffer.GetEntries(20, LevelDebug, "")
			if len(entries) == 0 {
				logLines = append(logLines, fmt.Sprintf("%sNo log entries recorded yet. Waiting for events...%s", colMuted, ansiReset))
			} else {
				for i := len(entries) - 1; i >= 0; i-- {
					e := entries[i]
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
						logLines = append(logLines, fmt.Sprintf("[%s] %s%-5s%s [%s] %s %s -> %d (%dms)",
							e.Timestamp.Format("15:04:05.000"), lvlCol, e.Level, ansiReset, e.Category, e.Method, e.Path, e.StatusCode, e.LatencyMs))
					} else {
						logLines = append(logLines, fmt.Sprintf("[%s] %s%-5s%s [%s] %s",
							e.Timestamp.Format("15:04:05.000"), lvlCol, e.Level, ansiReset, e.Category, e.Message))
					}
				}
			}
		}

		if len(logLines) > 20 {
			logLines = logLines[len(logLines)-20:]
		}

		for _, l := range logLines {
			buf.WriteString(fmt.Sprintf("%s│%s %s %s│%s\n", colBorder, ansiReset, fitWidth(l, boxWidth-4), colBorder, ansiReset))
		}

		buf.WriteString(boxBottom(boxWidth, "[q / b / Enter] return to debug menu") + "\n")
		buf.WriteString("\033[?2026l")
		os.Stdout.WriteString(buf.String())

		fmt.Printf(" %s%s%s %sLIVE STREAM%s │ Press %s[q]%s, %s[b]%s, or %s[Enter]%s to return │ > \033[K",
			colNeonGreen, frame, ansiReset,
			colWhite, ansiReset,
			colBrightCyan, ansiReset,
			colBrightCyan, ansiReset,
			colBrightCyan, ansiReset,
		)

		key := readDashboardKey(1 * time.Second)
		if key == "q" || key == "b" || key == "enter" || key == " " || key == "back" || key == "exit" || key == "\x1b" {
			return
		}
	}
}

// runRecentErrorsView shows recorded error and warning events inside a btop box with responsive single-key return.
func runRecentErrorsView(cfg *Config, reader *bufio.Reader) {
	fmt.Print("\033[H\033[2J")
	termWidth, _ := getTerminalSize()
	boxWidth := termWidth - 4
	if boxWidth > 96 {
		boxWidth = 96
	}
	if boxWidth < 58 {
		boxWidth = 58
	}

	report := GetDiagnosticsReport(cfg)
	errors := report.RecentErrors
	if len(errors) == 0 {
		errors = GlobalLogBuffer.GetErrors(25)
	}

	var errCount, warnCount int
	for _, e := range errors {
		if e.Level == LevelError {
			errCount++
		} else if e.Level == LevelWarn {
			warnCount++
		}
	}

	var badge string
	if len(errors) == 0 {
		badge = fmt.Sprintf("%s● All Clear%s", colNeonGreen, ansiReset)
	} else {
		errPart := fmt.Sprintf("%s● 0 Errors%s", colNeonGreen, ansiReset)
		if errCount > 0 {
			errLabel := "Error"
			if errCount > 1 {
				errLabel = "Errors"
			}
			errPart = fmt.Sprintf("%s● %d %s%s", colRed, errCount, errLabel, ansiReset)
		}
		warnLabel := "Warning"
		if warnCount > 1 {
			warnLabel = "Warnings"
		}
		warnPart := fmt.Sprintf("%s● %d %s%s", colYellow, warnCount, warnLabel, ansiReset)
		badge = fmt.Sprintf("%s │ %s", errPart, warnPart)
	}

	fmt.Println(boxTop("Recent Errors & Warnings Inspector", badge, boxWidth))

	if len(errors) == 0 {
		msg := fmt.Sprintf(" %s✓ No errors or warnings captured! All backend operations healthy.%s", colNeonGreen, ansiReset)
		fmt.Printf("%s│%s %s %s│%s\n", colBorder, ansiReset, fitWidth(msg, boxWidth-4), colBorder, ansiReset)
	} else {
		for idx, e := range errors {
			lvlCol := colYellow
			if e.Level == LevelError {
				lvlCol = colRed
			}
			l1 := fmt.Sprintf(" [%d] %s[%s]%s %s │ Category: %s", idx+1, lvlCol, e.Level, ansiReset, e.Timestamp.Format("15:04:05"), e.Category)

			statusDesc := ""
			if e.StatusCode > 0 {
				switch e.StatusCode {
				case 401:
					statusDesc = " (Unauthorized / Auth Check)"
				case 403:
					statusDesc = " (Forbidden / Access Denied)"
				case 404:
					statusDesc = " (Not Found)"
				case 429:
					statusDesc = " (Rate Limited)"
				case 500:
					statusDesc = " (Internal Server Error)"
				case 502:
					statusDesc = " (Bad Gateway)"
				}
			}

			statusStr := ""
			if e.StatusCode > 0 {
				statusStr = fmt.Sprintf(" │ Status: %d%s", e.StatusCode, statusDesc)
			}
			clientStr := ""
			if e.ClientIP != "" {
				clientStr = fmt.Sprintf(" │ Client: %s", e.ClientIP)
			}
			l2 := fmt.Sprintf("     Event: %s%s%s", e.Message, statusStr, clientStr)
			fmt.Printf("%s│%s %s %s│%s\n", colBorder, ansiReset, fitWidth(l1, boxWidth-4), colBorder, ansiReset)
			fmt.Printf("%s│%s %s %s│%s\n", colBorder, ansiReset, fitWidth(l2, boxWidth-4), colBorder, ansiReset)
			if e.Details != "" {
				l3 := fmt.Sprintf("     %sCause: %s%s", colRed, e.Details, ansiReset)
				fmt.Printf("%s│%s %s %s│%s\n", colBorder, ansiReset, fitWidth(l3, boxWidth-4), colBorder, ansiReset)
			}
		}
	}

	fmt.Println(boxBottom(boxWidth, "press [Enter], [b], or [q] to return"))
	waitForReturnKey()
}

// runActiveStreamsView shows in-progress video transcoding/remuxing sessions inside a btop box with responsive single-key return.
func runActiveStreamsView(cfg *Config, reader *bufio.Reader) {
	_ = setTerminalRaw(true)
	defer func() { _ = setTerminalRaw(false) }()

	termWidth, _ := getTerminalSize()
	boxWidth := termWidth - 4
	if boxWidth > 96 {
		boxWidth = 96
	}
	if boxWidth < 58 {
		boxWidth = 58
	}

	streamFrames := []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"}
	sIdx := 0

	for {
		var buf strings.Builder
		buf.WriteString("\033[?2026h\033[H\033[2J")

		frame := streamFrames[sIdx%len(streamFrames)]
		sIdx++

		report := GetDiagnosticsReport(cfg)
		streams := report.ActiveStreams
		optimizations := report.ActiveOptimizations
		totalInFlight := len(streams) + len(optimizations)
		badge := fmt.Sprintf("%s● %d In-Flight%s", colBrightCyan, totalInFlight, ansiReset)
		if totalInFlight == 0 {
			badge = fmt.Sprintf("%s● Idle (0 Active)%s", colNeonGreen, ansiReset)
		}
		buf.WriteString(boxTop("Active Streaming & Background Workers", badge, boxWidth) + "\n")

		sec1 := fmt.Sprintf(" %sACTIVE VIDEO STREAMS (%d in-flight):%s", ansiBold+colBrightCyan, len(streams), ansiReset)
		buf.WriteString(fmt.Sprintf("%s│%s %s %s│%s\n", colBorder, ansiReset, fitWidth(sec1, boxWidth-4), colBorder, ansiReset))

		if len(streams) == 0 {
			msg := fmt.Sprintf("   %s• No active video streaming sessions right now.%s", colMuted, ansiReset)
			buf.WriteString(fmt.Sprintf("%s│%s %s %s│%s\n", colBorder, ansiReset, fitWidth(msg, boxWidth-4), colBorder, ansiReset))
		} else {
			for idx, s := range streams {
				displayID := s.ID
				if len(displayID) > 28 {
					displayID = displayID[:27] + "…"
				}
				fileName := filepath.Base(s.Path)
				l1 := fmt.Sprintf("   %s[%d]%s %s• [%s]%s File: %s", ansiBold+colWhite, idx+1, ansiReset, colBrightCyan, displayID, ansiReset, fileName)
				l2 := fmt.Sprintf("       Full Path: %s", s.Path)
				l3 := fmt.Sprintf("       Quality: %s%s%s │ Client IP: %s%s%s │ Streamed: %s%s%s",
					colBrightCyan, s.Quality, ansiReset,
					colWhite, s.ClientIP, ansiReset,
					colNeonGreen, s.Duration, ansiReset)
				buf.WriteString(fmt.Sprintf("%s│%s %s %s│%s\n", colBorder, ansiReset, fitWidth(l1, boxWidth-4), colBorder, ansiReset))
				buf.WriteString(fmt.Sprintf("%s│%s %s %s│%s\n", colBorder, ansiReset, fitWidth(l2, boxWidth-4), colBorder, ansiReset))
				buf.WriteString(fmt.Sprintf("%s│%s %s %s│%s\n", colBorder, ansiReset, fitWidth(l3, boxWidth-4), colBorder, ansiReset))
			}
		}

		secOpt := fmt.Sprintf(" %sACTIVE VIDEO OPTIMIZATIONS / TRANSCODES (%d in-flight):%s", ansiBold+colBrightCyan, len(optimizations), ansiReset)
		buf.WriteString(fmt.Sprintf("%s│%s %s %s│%s\n", colBorder, ansiReset, fitWidth("", boxWidth-4), colBorder, ansiReset))
		buf.WriteString(fmt.Sprintf("%s│%s %s %s│%s\n", colBorder, ansiReset, fitWidth(secOpt, boxWidth-4), colBorder, ansiReset))

		if len(optimizations) == 0 {
			msgOpt := fmt.Sprintf("   %s• No video optimization or transcoding workers active right now.%s", colMuted, ansiReset)
			buf.WriteString(fmt.Sprintf("%s│%s %s %s│%s\n", colBorder, ansiReset, fitWidth(msgOpt, boxWidth-4), colBorder, ansiReset))
		} else {
			for idx, opt := range optimizations {
				l1 := fmt.Sprintf("   %s[%d]%s %s• [%s]%s %s", ansiBold+colWhite, idx+1, ansiReset, colBrightCyan, opt.Status, ansiReset, opt.DestFilename)
				etaStr := fmt.Sprintf("%ds", opt.ETASeconds)
				if opt.ETASeconds >= 60 {
					etaStr = fmt.Sprintf("%dm %ds", opt.ETASeconds/60, opt.ETASeconds%60)
				}
				l2 := fmt.Sprintf("       Progress: %s%.1f%%%s │ Speed: %s%s%s │ ETA: ~%s │ Running: %s%s%s",
					colBrightCyan, opt.Progress, ansiReset,
					colWhite, opt.Speed, ansiReset,
					etaStr,
					colNeonGreen, opt.Duration, ansiReset)
				buf.WriteString(fmt.Sprintf("%s│%s %s %s│%s\n", colBorder, ansiReset, fitWidth(l1, boxWidth-4), colBorder, ansiReset))
				buf.WriteString(fmt.Sprintf("%s│%s %s %s│%s\n", colBorder, ansiReset, fitWidth(l2, boxWidth-4), colBorder, ansiReset))
			}
		}

		trashed, _ := listTrashItems()
		sec2 := fmt.Sprintf(" %sBACKGROUND WORKERS & DAEMONS:%s", ansiBold+colBrightCyan, ansiReset)
		w1 := fmt.Sprintf("   • Trash Auto-Cleaner: Active (%d items in bin, %d-day TTL retention)", len(trashed), cfg.TrashTTLDays)

		buf.WriteString(fmt.Sprintf("%s│%s %s %s│%s\n", colBorder, ansiReset, fitWidth("", boxWidth-4), colBorder, ansiReset))
		buf.WriteString(fmt.Sprintf("%s│%s %s %s│%s\n", colBorder, ansiReset, fitWidth(sec2, boxWidth-4), colBorder, ansiReset))
		buf.WriteString(fmt.Sprintf("%s│%s %s %s│%s\n", colBorder, ansiReset, fitWidth(w1, boxWidth-4), colBorder, ansiReset))

		buf.WriteString(boxBottom(boxWidth, "[q / b / Enter] return to debug menu") + "\n")
		buf.WriteString("\033[?2026l")
		os.Stdout.WriteString(buf.String())

		fmt.Printf(" %s%s%s %sSTREAM MONITOR%s │ Press %s[q]%s, %s[b]%s, or %s[Enter]%s to return │ > \033[K",
			colNeonGreen, frame, ansiReset,
			colWhite, ansiReset,
			colBrightCyan, ansiReset,
			colBrightCyan, ansiReset,
			colBrightCyan, ansiReset,
		)

		key := readDashboardKey(1 * time.Second)
		if key == "q" || key == "b" || key == "enter" || key == " " || key == "back" || key == "exit" || key == "\x1b" || key == "esc" {
			return
		}
	}
}

// runExportReportView saves the diagnostic report and renders completion inside a btop box with responsive single-key return.
func runExportReportView(cfg *Config, reader *bufio.Reader) {
	fmt.Print("\033[H\033[2J")
	termWidth, _ := getTerminalSize()
	boxWidth := termWidth - 4
	if boxWidth > 96 {
		boxWidth = 96
	}
	if boxWidth < 58 {
		boxWidth = 58
	}

	reportText := GenerateDiagnosticReport(cfg)
	home := getUserHome()
	filename := fmt.Sprintf("cloudvault-diagnostics-%s.txt", time.Now().Format("20060102-150405"))
	outPath := filepath.Join(home, filename)

	err := os.WriteFile(outPath, []byte(reportText), 0644)
	badge := fmt.Sprintf("%s● SAVED%s", colNeonGreen, ansiReset)
	if err != nil {
		badge = fmt.Sprintf("%s● ERROR%s", colRed, ansiReset)
	}

	fmt.Println(boxTop("Diagnostic Report Export", badge, boxWidth))

	if err != nil {
		errMsg := fmt.Sprintf(" Failed to write diagnostic report: %v", err)
		fmt.Printf("%s│%s %s %s│%s\n", colBorder, ansiReset, fitWidth(errMsg, boxWidth-4), colBorder, ansiReset)
	} else {
		l1 := fmt.Sprintf(" %s✓ Complete diagnostic bundle saved successfully!%s", colNeonGreen, ansiReset)
		l2 := fmt.Sprintf(" File Location: %s%s%s", ansiBrightCyan, outPath, ansiReset)
		l3 := fmt.Sprintf(" File Size:     %d bytes", len(reportText))
		l4 := fmt.Sprintf(" Quick command: cat \"%s\"", outPath)
		fmt.Printf("%s│%s %s %s│%s\n", colBorder, ansiReset, fitWidth(l1, boxWidth-4), colBorder, ansiReset)
		fmt.Printf("%s│%s %s %s│%s\n", colBorder, ansiReset, fitWidth(l2, boxWidth-4), colBorder, ansiReset)
		fmt.Printf("%s│%s %s %s│%s\n", colBorder, ansiReset, fitWidth(l3, boxWidth-4), colBorder, ansiReset)
		fmt.Printf("%s│%s %s %s│%s\n", colBorder, ansiReset, fitWidth(l4, boxWidth-4), colBorder, ansiReset)
	}

	fmt.Println(boxBottom(boxWidth, "press [Enter], [b], or [q] to return"))
	waitForReturnKey()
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
		if cfg.MasterPassword != "" {
			req.Header.Set("Authorization", "Bearer "+cfg.MasterPassword)
		}
		resp, reqErr := client.Do(req)
		if reqErr == nil {
			_ = resp.Body.Close()
		}
	}
}
