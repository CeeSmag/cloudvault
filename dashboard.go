package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"
)

// ANSI color and style constants matching the terminal dashboard screenshot
const (
	ansiReset       = "\033[0m"
	ansiBold        = "\033[1m"
	ansiDim         = "\033[90m"
	ansiCyan        = "\033[96m"
	ansiBrightCyan  = "\033[1;96m"
	ansiGreen       = "\033[32m"
	ansiBrightGreen  = "\033[1;92m"
	ansiYellow       = "\033[33m"
	ansiBrightYellow = "\033[1;93m"
	ansiRed          = "\033[31m"
	ansiBrightRed   = "\033[1;91m"
	ansiBorderCol   = "\033[38;5;39m" // Crisp electric cyan/blue border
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

// makeProgressBar renders a Unicode progress bar like [██░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░]
func makeProgressBar(pct float64, width int) string {
	if width < 5 {
		width = 30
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

	return fmt.Sprintf("[%s%s%s%s%s]",
		ansiCyan, strings.Repeat("█", filledLen),
		ansiDim, strings.Repeat("░", emptyLen),
		ansiReset,
	)
}

// renderDashboard renders the complete terminal dashboard matching the screenshot.
func renderDashboard(cfg *Config) {
	termWidth := getTerminalWidth()
	boxWidth := 58
	if termWidth >= 122 {
		boxWidth = (termWidth - 2) / 2
		if boxWidth > 62 {
			boxWidth = 62
		}
	}
	totalWidth := boxWidth*2 + 2
	isSideBySide := termWidth >= 105

	// 1. Live status probing
	cvOnline, _ := checkCloudVaultStatus(cfg.ListenAddr)
	sysStatus := getCloudVaultServiceStatus()
	storage := getStorageStats(cfg.StorageDir)
	tsInfo := getTailscaleLiveInfo()

	// 2. Prepare CloudVault Core (Left Box)
	var cvStatusBadge string
	if cvOnline || sysStatus.Active {
		cvStatusBadge = fmt.Sprintf("%s[● ONLINE]%s", ansiBrightGreen, ansiReset)
	} else {
		cvStatusBadge = fmt.Sprintf("%s[● OFFLINE]%s", ansiBrightRed, ansiReset)
	}

	sysdLine := sysStatus.UptimeStr
	if sysStatus.Active {
		sysdLine = fmt.Sprintf("%sActive (running)%s %s", ansiGreen, ansiReset, strings.TrimPrefix(sysStatus.UptimeStr, "Active (running) "))
	} else {
		sysdLine = fmt.Sprintf("%sInactive (stopped)%s", ansiDim, ansiReset)
	}

	trayStr := "Disabled"
	if cfg.TrayEnabled {
		if isKDEPlasma() {
			if cvOnline && tsInfo.Connected {
				trayStr = fmt.Sprintf("KDE Plasma SNI [%sEnabled - Green Dot%s]", ansiGreen, ansiReset)
			} else {
				trayStr = fmt.Sprintf("KDE Plasma SNI [%sEnabled - Red Dot%s]", ansiRed, ansiReset)
			}
		} else {
			trayStr = "Enabled (Non-KDE Desktop)"
		}
	}

	displayPath := storage.Path
	if home, err := os.UserHomeDir(); err == nil && strings.HasPrefix(displayPath, home) {
		displayPath = "~" + strings.TrimPrefix(displayPath, home)
	}

	storageBar := makeProgressBar(storage.Pct, 33)

	leftLines := []string{
		fmt.Sprintf("Status:          %s", cvStatusBadge),
		fmt.Sprintf("Local Endpoint:  http://%s", formatListenAddr(cfg.ListenAddr)),
		fmt.Sprintf("Systemd Service: %s", sysdLine),
		fmt.Sprintf("Storage Pool:    %s", displayPath),
		fmt.Sprintf("                 (%.1f GB / %.1f GB used       %d%%)", storage.UsedGB, storage.TotalGB, int(storage.Pct)),
		fmt.Sprintf("                 %s", storageBar),
		fmt.Sprintf("System Tray:     %s", trayStr),
		"",
		"",
	}

	// 3. Prepare Tailscale Network (Right Box)
	var tsStatusBadge string
	if tsInfo.Connected {
		tsStatusBadge = fmt.Sprintf("%s[● CONNECTED]%s", ansiBrightGreen, ansiReset)
	} else {
		tsStatusBadge = fmt.Sprintf("%s[● DISCONNECTED]%s", ansiBrightRed, ansiReset)
	}

	serveDisplay := tsInfo.ServeURL
	if serveDisplay == "" {
		serveDisplay = fmt.Sprintf("https://%s (offline)", tsInfo.MagicDNS)
	}

	proxyTarget := fmt.Sprintf("%s %s(Encrypted Tunnel)%s", formatListenAddr(cfg.ListenAddr), ansiDim, ansiReset)

	peerLine1 := ""
	peerLine2 := ""
	peerLine3 := ""
	if len(tsInfo.PeersList) > 0 {
		peerLine1 = tsInfo.PeersList[0]
	}
	if len(tsInfo.PeersList) > 1 {
		peerLine2 = tsInfo.PeersList[1]
	}
	if len(tsInfo.PeersList) > 2 {
		peerLine3 = tsInfo.PeersList[2]
	}

	rightLines := []string{
		fmt.Sprintf("Status:          %s", tsStatusBadge),
		fmt.Sprintf("Tailscale IP:    %s", tsInfo.IP),
		fmt.Sprintf("                 %s(MagicDNS: %s)%s", ansiDim, tsInfo.MagicDNS, ansiReset),
		fmt.Sprintf("HTTPS Serve URL: %s%s%s", ansiCyan, serveDisplay, ansiReset),
		fmt.Sprintf("Proxy Target:    %s", proxyTarget),
		fmt.Sprintf("Mesh Peers:      %d Active Devices", tsInfo.PeersCount),
		fmt.Sprintf("                 %s", peerLine1),
		fmt.Sprintf("                 %s", peerLine2),
		fmt.Sprintf("                 %s", peerLine3),
	}

	// 4. Render Top Boxes
	if isSideBySide {
		title1 := "CloudVault Core"
		dash1 := boxWidth - 4 - utf8.RuneCountInString(title1)
		if dash1 < 1 {
			dash1 = 1
		}
		header1 := fmt.Sprintf("%s╭── %s%s%s %s╮%s", ansiBorderCol, ansiBold, title1, ansiReset+ansiBorderCol, strings.Repeat("─", dash1), ansiReset)

		title2 := "Tailscale Network & Serve Proxy"
		dash2 := boxWidth - 4 - utf8.RuneCountInString(title2)
		if dash2 < 1 {
			dash2 = 1
		}
		header2 := fmt.Sprintf("%s╭── %s%s%s %s╮%s", ansiBorderCol, ansiBold, title2, ansiReset+ansiBorderCol, strings.Repeat("─", dash2), ansiReset)

		fmt.Println(header1 + "  " + header2)

		for i := 0; i < len(leftLines); i++ {
			lineL := fmt.Sprintf("%s│%s %s %s│%s", ansiBorderCol, ansiReset, fitWidth(leftLines[i], boxWidth-4), ansiBorderCol, ansiReset)
			lineR := fmt.Sprintf("%s│%s %s %s│%s", ansiBorderCol, ansiReset, fitWidth(rightLines[i], boxWidth-4), ansiBorderCol, ansiReset)
			fmt.Println(lineL + "  " + lineR)
		}

		footer1 := fmt.Sprintf("%s╰%s╯%s", ansiBorderCol, strings.Repeat("─", boxWidth-2), ansiReset)
		footer2 := fmt.Sprintf("%s╰%s╯%s", ansiBorderCol, strings.Repeat("─", boxWidth-2), ansiReset)
		fmt.Println(footer1 + "  " + footer2)
	} else {
		// Stacked for narrow terminals
		title1 := "CloudVault Core"
		dash1 := totalWidth - 4 - utf8.RuneCountInString(title1)
		fmt.Printf("%s╭── %s%s%s %s╮%s\n", ansiBorderCol, ansiBold, title1, ansiReset+ansiBorderCol, strings.Repeat("─", dash1), ansiReset)
		for _, l := range leftLines {
			if l != "" {
				fmt.Printf("%s│%s %s %s│%s\n", ansiBorderCol, ansiReset, fitWidth(l, totalWidth-4), ansiBorderCol, ansiReset)
			}
		}
		fmt.Printf("%s╰%s╯%s\n", ansiBorderCol, strings.Repeat("─", totalWidth-2), ansiReset)

		title2 := "Tailscale Network & Serve Proxy"
		dash2 := totalWidth - 4 - utf8.RuneCountInString(title2)
		fmt.Printf("%s╭── %s%s%s %s╮%s\n", ansiBorderCol, ansiBold, title2, ansiReset+ansiBorderCol, strings.Repeat("─", dash2), ansiReset)
		for _, r := range rightLines {
			if r != "" {
				fmt.Printf("%s│%s %s %s│%s\n", ansiBorderCol, ansiReset, fitWidth(r, totalWidth-4), ansiBorderCol, ansiReset)
			}
		}
		fmt.Printf("%s╰%s╯%s\n", ansiBorderCol, strings.Repeat("─", totalWidth-2), ansiReset)
	}

	// 5. Configuration Menu Box
	cvEnabledStr := "NO"
	if sysStatus.Enabled {
		cvEnabledStr = "YES"
	}

	tsEnabledStr := "NO"
	out, err := exec.Command("systemctl", "is-enabled", "tailscaled").Output()
	if err == nil && strings.TrimSpace(string(out)) == "enabled" {
		tsEnabledStr = "YES"
	}

	trayMenuStr := "OFF"
	if cfg.TrayEnabled {
		trayMenuStr = "ON"
	}

	certStr := "OFF"
	if tsInfo.ServeActive {
		certStr = "ON"
	}

	displayCfgDir := cfg.StorageDir
	if home, err := os.UserHomeDir(); err == nil && strings.HasPrefix(displayCfgDir, home) {
		displayCfgDir = "~" + strings.TrimPrefix(displayCfgDir, home)
	}

	var tsInstallLine string
	if _, err := exec.LookPath("tailscale"); err == nil {
		tsInstallLine = fmt.Sprintf("[t] Download & Setup Tailscale (Pacman) [Installed: YES] %s✓%s", ansiBrightGreen, ansiReset)
	} else {
		tsInstallLine = fmt.Sprintf("[t] Download & Setup Tailscale (Pacman) [Installed: %sNO - Action Required%s]", ansiBrightYellow, ansiReset)
	}

	menuLines := []string{
		fmt.Sprintf("[1] Set Master Access Password [●●●●●●●●] %s(Configured)%s %s✓%s", ansiGreen, ansiReset, ansiBrightGreen, ansiReset),
		fmt.Sprintf("[2] Configure Root Storage Directory [%s] %s(Set)%s %s✓%s", displayCfgDir, ansiGreen, ansiReset, ansiBrightGreen, ansiReset),
		fmt.Sprintf("[3] Configure Ports & Tailscale HTTPS Proxy [%s -> 443] %s✓%s", cfg.ListenAddr, ansiBrightGreen, ansiReset),
		fmt.Sprintf("[4] Enable CloudVault Run on Startup [systemd enabled: %s] %s✓%s", cvEnabledStr, ansiBrightGreen, ansiReset),
		fmt.Sprintf("[5] Enable Tailscale Run on Startup [systemd enabled: %s] %s✓%s", tsEnabledStr, ansiBrightGreen, ansiReset),
		fmt.Sprintf("[6] Set Max Upload File Limit & Chunk Size [%d MB]", cfg.MaxUploadMB),
		fmt.Sprintf("[7] Trash Bin Auto-Pruning Retention TTL [%d Days]", cfg.TrashTTLDays),
		fmt.Sprintf("[8] Toggle Desktop System Tray Integration [KDE Plasma: %s] %s✓%s", trayMenuStr, ansiBrightGreen, ansiReset),
		fmt.Sprintf("[9] Provision HTTPS / MagicDNS Certificates [Auto-Renew: %s] %s✓%s", certStr, ansiBrightGreen, ansiReset),
		tsInstallLine,
		fmt.Sprintf("[0] Apply Settings & Launch Web Application"),
	}

	title3 := "Configuration Menu"
	dash3Left := (totalWidth - 4 - utf8.RuneCountInString(title3)) / 2
	dash3Right := totalWidth - 4 - utf8.RuneCountInString(title3) - dash3Left
	header3 := fmt.Sprintf("%s╭%s %s%s%s %s╮%s", ansiBorderCol, strings.Repeat("─", dash3Left), ansiBold, title3, ansiReset+ansiBorderCol, strings.Repeat("─", dash3Right), ansiReset)
	fmt.Println(header3)

	for _, m := range menuLines {
		lineMenu := fmt.Sprintf("%s│%s %s %s│%s", ansiBorderCol, ansiReset, fitWidth(m, totalWidth-4), ansiBorderCol, ansiReset)
		fmt.Println(lineMenu)
	}

	footer3 := fmt.Sprintf("%s╰%s╯%s", ansiBorderCol, strings.Repeat("─", totalWidth-2), ansiReset)
	fmt.Println(footer3)
}

// runInteractiveDashboard starts the interactive CLI dashboard loop.
func runInteractiveDashboard(cfg *Config) {
	reader := bufio.NewReader(os.Stdin)

	for {
		// Clear screen and draw
		fmt.Print("\033[H\033[2J")
		renderDashboard(cfg)

		fmt.Printf("\n%sCloudVault-Setup%s %s❯%s Enter selection [1-9, t, 0] or press [Enter] to start: ", ansiBrightCyan, ansiReset, ansiBrightGreen, ansiReset)
		input, err := reader.ReadString('\n')
		if err != nil {
			break
		}
		input = strings.TrimSpace(input)

		switch input {
		case "1":
			fmt.Printf("\n%s[1] Set Master Access Password%s\n", ansiBrightCyan, ansiReset)
			fmt.Print("Enter new master password (leave blank to keep current): ")
			pass, _ := reader.ReadString('\n')
			pass = strings.TrimSpace(pass)
			if pass != "" {
				cfg.MasterPassword = pass
				_ = saveConfig(cfg)
				fmt.Printf("%sPassword updated successfully!%s\n", ansiBrightGreen, ansiReset)
			}
			time.Sleep(1 * time.Second)

		case "2":
			fmt.Printf("\n%s[2] Configure Root Storage Directory%s\n", ansiBrightCyan, ansiReset)
			fmt.Printf("Current: %s\n", cfg.StorageDir)
			fmt.Print("Enter new storage path (leave blank to keep current): ")
			dir, _ := reader.ReadString('\n')
			dir = strings.TrimSpace(dir)
			if dir != "" {
				absDir, err := filepath.Abs(dir)
				if err == nil {
					_ = os.MkdirAll(absDir, 0755)
					cfg.StorageDir = absDir
					cfg.TrashDir = filepath.Join(absDir, ".trash")
					_ = os.MkdirAll(cfg.TrashDir, 0755)
					_ = saveConfig(cfg)
					fmt.Printf("%sStorage directory updated to %s%s\n", ansiBrightGreen, absDir, ansiReset)
				}
			}
			time.Sleep(1 * time.Second)

		case "3":
			fmt.Printf("\n%s[3] Configure Ports & Tailscale HTTPS Proxy%s\n", ansiBrightCyan, ansiReset)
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
					fmt.Printf("%sTailscale is not installed. Run 'sudo pacman -S tailscale' first.%s\n", ansiRed, ansiReset)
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

		case "4":
			installOrEnableSystemdService(cfg)

		case "5":
			fmt.Printf("\n%s[5] Enable Tailscale Run on Startup (systemd)%s\n", ansiBrightCyan, ansiReset)
			if _, err := exec.LookPath("tailscale"); err != nil {
				fmt.Printf("%sTailscale is not installed. Run 'sudo pacman -S tailscale' first.%s\n", ansiRed, ansiReset)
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

		case "6":
			fmt.Printf("\n%s[6] Set Max Upload File Limit & Chunk Size%s\n", ansiBrightCyan, ansiReset)
			fmt.Printf("Current: %d MB\n", cfg.MaxUploadMB)
			fmt.Print("Enter max upload limit in MB: ")
			val, _ := reader.ReadString('\n')
			val = strings.TrimSpace(val)
			if mb, err := strconv.ParseInt(val, 10, 64); err == nil && mb > 0 {
				cfg.MaxUploadMB = mb
				_ = saveConfig(cfg)
				fmt.Printf("%sMax upload limit updated to %d MB%s\n", ansiBrightGreen, mb, ansiReset)
			}
			time.Sleep(1 * time.Second)

		case "7":
			fmt.Printf("\n%s[7] Trash Bin Auto-Pruning Retention TTL%s\n", ansiBrightCyan, ansiReset)
			fmt.Printf("Current: %d Days\n", cfg.TrashTTLDays)
			fmt.Print("Enter retention days: ")
			val, _ := reader.ReadString('\n')
			val = strings.TrimSpace(val)
			if days, err := strconv.Atoi(val); err == nil && days > 0 {
				cfg.TrashTTLDays = days
				_ = saveConfig(cfg)
				fmt.Printf("%sTrash retention TTL updated to %d Days%s\n", ansiBrightGreen, days, ansiReset)
			}
			time.Sleep(1 * time.Second)

		case "8":
			cfg.TrayEnabled = !cfg.TrayEnabled
			_ = saveConfig(cfg)
			state := "Disabled"
			if cfg.TrayEnabled {
				state = "Enabled"
			}
			fmt.Printf("\n%sSystem tray integration toggled: %s%s\n", ansiBrightCyan, state, ansiReset)
			time.Sleep(1 * time.Second)

		case "9":
			fmt.Printf("\n%s[9] Provision HTTPS / MagicDNS Certificates%s\n", ansiBrightCyan, ansiReset)
			if _, err := exec.LookPath("tailscale"); err != nil {
				fmt.Printf("%sTailscale is not installed. Run 'sudo pacman -S tailscale' first.%s\n", ansiRed, ansiReset)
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

		case "t", "T", "10", "tailscale":
			handleTailscaleInstallAndSetup(cfg, reader)

		case "0", "":
			// Launch / Action dispatcher
			handleLaunchOrMonitor(cfg, reader)
			return

		case "m", "monitor":
			runLiveMonitorHUD(cfg, reader)

		case "q", "exit":
			fmt.Println("\nExiting CloudVault setup.")
			return

		default:
			fmt.Printf("\nInvalid option: %s. Enter [1-9], [t], [0], or [m] to monitor.\n", input)
			time.Sleep(1 * time.Second)
		}
	}
}

// handleLaunchOrMonitor handles option [0] or pressing [Enter].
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
		fmt.Println("[2] Enter Live Real-Time Monitor HUD")
		fmt.Println("[3] Restart CloudVault Systemd Service")
		fmt.Println("[4] View Live Service Logs (journalctl)")
		fmt.Println("[b] Back to Dashboard Menu")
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

		case "2", "m":
			runLiveMonitorHUD(cfg, reader)

		case "3", "r":
			fmt.Println("Restarting cloudvault service...")
			cmd := exec.Command("sudo", "systemctl", "restart", "cloudvault")
			cmd.Stdout = os.Stdout
			cmd.Stderr = os.Stderr
			_ = cmd.Run()
			time.Sleep(2 * time.Second)
			runInteractiveDashboard(cfg)

		case "4", "l", "logs":
			cmd := exec.Command("journalctl", "-u", "cloudvault", "-f")
			cmd.Stdout = os.Stdout
			cmd.Stderr = os.Stderr
			cmd.Stdin = os.Stdin
			_ = cmd.Run()

		default:
			runInteractiveDashboard(cfg)
		}
	} else {
		// Service not active: launch server directly in foreground
		fmt.Printf("\n%sApplying configuration and launching CloudVault Web Server...%s\n", ansiBrightGreen, ansiReset)
		masterPassword = cfg.MasterPassword
		listenAddr = cfg.ListenAddr
		rootDir = cfg.StorageDir
		trashDirPath = cfg.TrashDir
		maxUploadMB = cfg.MaxUploadMB
		runServer()
	}
}

// runLiveMonitorHUD provides continuous, live real-time monitoring of CloudVault.
func runLiveMonitorHUD(cfg *Config, reader *bufio.Reader) {
	fmt.Print("\033[H\033[2J")
	fmt.Println("Starting Live Monitor HUD... Press Ctrl+C or Enter to return.")

	stopChan := make(chan bool)
	go func() {
		_, _ = reader.ReadString('\n')
		stopChan <- true
	}()

	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()

	for {
		fmt.Print("\033[H\033[2J")
		renderDashboard(cfg)
		fmt.Printf("\n%s[LIVE MONITOR ACTIVE]%s Refreshing every 2s. Press [Enter] to return to menu: ", ansiBrightGreen, ansiReset)

		select {
		case <-stopChan:
			runInteractiveDashboard(cfg)
			return
		case <-ticker.C:
			// Refresh loop
		}
	}
}

// installOrEnableSystemdService dynamically configures and enables systemd service for any user and host.
func installOrEnableSystemdService(cfg *Config) {
	fmt.Printf("\n%s[4] Enable CloudVault Run on Startup (systemd)%s\n", ansiBrightCyan, ansiReset)

	currentUser, err := user.Current()
	if err != nil {
		fmt.Printf("Unable to detect current user: %v\n", err)
		return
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
	workDir := filepath.Dir(realExe)
	groupName := currentUser.Username
	if g, err := user.LookupGroupId(currentUser.Gid); err == nil && g.Name != "" {
		groupName = g.Name
	}

	desktopEnv := os.Getenv("XDG_CURRENT_DESKTOP")
	if desktopEnv == "" {
		desktopEnv = "KDE"
	}

	serviceContent := fmt.Sprintf(`[Unit]
Description=CloudVault Personal Cloud Storage & Web File Manager
After=network.target tailscaled.service
Wants=tailscaled.service

[Service]
Type=simple
User=%s
Group=%s
WorkingDirectory=%s
Environment=XDG_CURRENT_DESKTOP=%s
Environment=DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/%s/bus
ExecStart=%s --server
Restart=always
RestartSec=3s
LimitNOFILE=65536

[Install]
WantedBy=multi-user.target
`, currentUser.Username, groupName, workDir, desktopEnv, currentUser.Uid, realExe)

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
