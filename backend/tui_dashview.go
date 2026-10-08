package main

// Main dashboard view: content builders (identical fields, labels and badges
// to the original dashboard) and the layout that arranges them.

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

const (
	minCols = 40 // below this (or minRows) only the "too small" notice is shown
	minRows = 10
)

// ---------------------------------------------------------------------------
// Header / footer
// ---------------------------------------------------------------------------

type stripSeg struct {
	text     string
	priority int // higher survives longer
}

// fitSegments joins segments with sep, dropping the lowest-priority ones
// until the result fits in width columns (original order is preserved).
func fitSegments(segs []stripSeg, sep string, width int) string {
	keep := make([]bool, len(segs))
	for i := range keep {
		keep[i] = segs[i].text != ""
	}
	join := func() string {
		var parts []string
		for i, s := range segs {
			if keep[i] {
				parts = append(parts, s.text)
			}
		}
		return strings.Join(parts, sep)
	}
	for TextWidth(join()) > width {
		low := -1
		for i, s := range segs {
			if keep[i] && (low < 0 || s.priority < segs[low].priority) {
				low = i
			}
		}
		if low < 0 || countTrue(keep) == 1 {
			break
		}
		keep[low] = false
	}
	return join()
}

func countTrue(b []bool) int {
	n := 0
	for _, v := range b {
		if v {
			n++
		}
	}
	return n
}

// renderHeader draws the top strip: ╭─┐ CloudVault v1.2.0 │ host │ OS │ Load │ clock ┌──╮
func (a *dashApp) renderHeader(s dashSnapshot, cols int) string {
	segs := []stripSeg{
		{"CloudVault v" + Version, 100},
		{s.Met.Hostname, 60},
		{osSegment(s.Met.OSName), 20},
		{fmt.Sprintf("Load: %.2f", s.Met.Load1m), 40},
		{a.now().Format("15:04:05"), 80},
	}
	return panelTop(fitSegments(segs, " │ ", cols-8), "", cols)
}

func osSegment(name string) string {
	if name == "" {
		return ""
	}
	return fmt.Sprintf("%s (%d Cores)", name, runtime.NumCPU())
}

// renderFooter draws the LIVE / hints / command-prompt line. Quit and the
// prompt always survive; other hints are dropped by priority.
func (a *dashApp) renderFooter(cols int, mode string, hints []stripSeg) string {
	spinner := spinnerFrames[a.spin%len(spinnerFrames)]
	prompt := fmt.Sprintf("%s│%s > %s%s%s", colBorder, ansiReset, colWhite, a.cmd, ansiReset) + ansiBold + "▏" + ansiReset
	if a.flash != "" && a.now().Before(a.flashUntil) {
		col := colGreen
		if a.flashBad {
			col = colYellow
		}
		msg := fmt.Sprintf(" %s%s%s ", col, a.flash, ansiReset)
		return FitWidth(msg, cols-TextWidth(prompt)) + prompt
	}
	room := cols - TextWidth(prompt) - 2
	status := fmt.Sprintf("%s%s%s %s%s%s", colNeonGreen, spinner, ansiReset, colWhite, mode, ansiReset)
	sep := " " + colBorder + "│" + ansiReset + " "
	quitW := 0
	for _, h := range hints {
		if h.priority >= 1000 {
			quitW += TextWidth(h.text)
		}
	}
	var left string
	if hintsRoom := room - TextWidth(status) - 3; hintsRoom >= quitW {
		left = status + sep + fitSegments(hints, "", hintsRoom)
	} else {
		left = fitSegments(hints, "", room)
	}
	return FitWidth(" "+left+" ", cols-TextWidth(prompt)) + prompt
}

func hint(key, label, col string, priority int) stripSeg {
	return stripSeg{fmt.Sprintf("%s[%s]%s %s ", col, key, ansiReset, label), priority}
}

func (a *dashApp) dashFooter(cols int) string {
	return a.renderFooter(cols, "LIVE 1s", []stripSeg{
		hint("o", "Web", colCyan, 30),
		hint("r", "Restart", colOrange, 20),
		hint("d", "Debug", colBrightCyan, 40),
		hint("Ctrl+Q", "Stop & Exit", colRed, 25),
		hint("q", "Quit", colRed, 1000),
	})
}

// ---------------------------------------------------------------------------
// Panel content
// ---------------------------------------------------------------------------

func badgeOnline(s dashSnapshot) string {
	if s.CVOnline || s.Sys.Active {
		return fmt.Sprintf("%s● ONLINE%s", colNeonGreen, ansiReset)
	}
	return fmt.Sprintf("%s● OFFLINE%s", colRed, ansiReset)
}

func badgeTailscale(s dashSnapshot) string {
	if s.TS.Connected {
		return fmt.Sprintf("%s● CONNECTED%s", colNeonGreen, ansiReset)
	}
	return fmt.Sprintf("%s● DISCONNECTED%s", colRed, ansiReset)
}

// meterWidthFor sizes the gradient meters to the panel's inner width.
func meterWidthFor(inner int) int {
	return min(max(inner-28, 4), 60)
}

// cvLines are the CloudVault System panel rows.
func cvLines(s dashSnapshot, cfg *Config, inner int) []string {
	mw := meterWidthFor(inner)
	var daemonStr string
	if s.Sys.Active {
		if s.Met.CloudPID > 0 {
			daemonStr = fmt.Sprintf("PID %s%d%s (active) %s│%s Port %s%s%s",
				colWhite, s.Met.CloudPID, ansiReset, colBorder, ansiReset, colNeonGreen, formatListenAddr(cfg.ListenAddr), ansiReset)
		} else {
			daemonStr = fmt.Sprintf("Active %s│%s Port %s%s%s",
				colBorder, ansiReset, colNeonGreen, formatListenAddr(cfg.ListenAddr), ansiReset)
		}
	} else {
		daemonStr = fmt.Sprintf("%sInactive (stopped)%s", colRed, ansiReset)
	}
	return []string{
		fmt.Sprintf("%sCPU%s     %s  %5.1f%%", colMuted, ansiReset, renderGradientMeter(s.CPUPct, mw), s.CPUPct),
		fmt.Sprintf("%sRAM%s     %s  %5.1f%% %s(%.1fG)%s", colMuted, ansiReset, renderGradientMeter(s.Met.MemPct, mw), s.Met.MemPct, colMuted, s.Met.MemUsedGB, ansiReset),
		fmt.Sprintf("%sDisk%s    %s  %5.1f%% %s(%.1fG)%s", colMuted, ansiReset, renderGradientMeter(s.Storage.Pct, mw), s.Storage.Pct, colMuted, s.Storage.TotalGB, ansiReset),
		fmt.Sprintf("%sStorage%s %.1f / %.1f GB %s│%s Load %.2f (%d cores)", colMuted, ansiReset, s.Storage.UsedGB, s.Storage.TotalGB, colBorder, ansiReset, s.Met.Load1m, runtime.NumCPU()),
		fmt.Sprintf("%sNet%s     %s▲ %s%s   %s▼ %s%s", colMuted, ansiReset, colNeonGreen, s.TxRateStr, ansiReset, colCyan, s.RxRateStr, ansiReset),
		fmt.Sprintf("%sDaemon%s  %s", colMuted, ansiReset, daemonStr),
		fmt.Sprintf("%sUptime%s  System: %s%s%s %s│%s App: %s%s%s", colMuted, ansiReset, colWhite, s.Uptime, ansiReset, colBorder, ansiReset, colWhite, s.CVUptime, ansiReset),
	}
}

// tsLines are the Tailscale Mesh & Proxy panel rows; traffic is the
// rendered Traffic row value (graph label or inline sparkline).
func tsLines(s dashSnapshot, cfg *Config, traffic string) []string {
	ts := s.TS
	serveDisplay := ts.ServeURL
	if serveDisplay == "" {
		if ts.MagicDNS != "" {
			serveDisplay = fmt.Sprintf("https://%s (offline)", ts.MagicDNS)
		} else {
			serveDisplay = "None (Tailscale disconnected)"
		}
	}
	peerSummary := "None detected"
	if len(ts.PeersList) > 0 {
		peerSummary = fmt.Sprintf("%d online: %s", ts.PeersCount, ts.PeersList[0])
		if len(ts.PeersList) > 1 {
			peerSummary += ", " + ts.PeersList[1]
		}
	}
	var certStatusStr string
	if ts.ServeActive {
		certStatusStr = fmt.Sprintf("%sActive (Let's Encrypt / MagicDNS)%s %s✓%s", colNeonGreen, ansiReset, colNeonGreen, ansiReset)
	} else {
		certStatusStr = fmt.Sprintf("%sInactive%s %s✗%s", colMuted, ansiReset, colRed, ansiReset)
	}
	var tunnelStateStr string
	if ts.Connected {
		tunnelStateStr = fmt.Sprintf("%sServing Remote HTTPS Mesh%s", colNeonGreen, ansiReset)
	} else {
		tunnelStateStr = fmt.Sprintf("%sMesh Offline - Run Option [4]%s", colYellow, ansiReset)
	}
	tsIPStr := ts.IP
	if tsIPStr == "" {
		tsIPStr = "Disconnected"
	}
	return []string{
		fmt.Sprintf("%sIP Addr%s  %s%s%s %s(WireGuard)%s", colMuted, ansiReset, colWhite, tsIPStr, ansiReset, colMuted, ansiReset),
		fmt.Sprintf("%sEndpoint%s %s%s%s", colMuted, ansiReset, colBrightCyan, serveDisplay, ansiReset),
		fmt.Sprintf("%sProxy%s    %s%s → Port 443 (TLS)%s", colMuted, ansiReset, colWhite, formatListenAddr(cfg.ListenAddr), ansiReset),
		fmt.Sprintf("%sPeers%s    %s", colMuted, ansiReset, peerSummary),
		fmt.Sprintf("%sSSL Cert%s %s", colMuted, ansiReset, certStatusStr),
		fmt.Sprintf("%sTraffic%s  %s", colMuted, ansiReset, traffic),
		fmt.Sprintf("%sStatus%s   %s", colMuted, ansiReset, tunnelStateStr),
	}
}

// ---------------------------------------------------------------------------
// Quick Actions menu
// ---------------------------------------------------------------------------

type menuItem struct {
	label string // "[1] Start Service"
	state string // coloured status badge
}

func onOff(on bool) (string, string) {
	if on {
		return colNeonGreen + "ON" + ansiReset, fmt.Sprintf("%s✓%s", colNeonGreen, ansiReset)
	}
	return colRed + "OFF" + ansiReset, fmt.Sprintf("%s✗%s", colRed, ansiReset)
}

// menuItems returns the two Quick Actions columns ([1]-[7] and [8]-[99]).
func menuItems(s dashSnapshot, cfg *Config) (left, right []menuItem) {
	running := s.CVOnline || s.Sys.Active
	startState := fmt.Sprintf("%s[Start ↵]%s", ansiBold+colNeonGreen, ansiReset)
	stopState := fmt.Sprintf("%s[Stopped ✗]%s", colMuted, ansiReset)
	if running {
		startState = fmt.Sprintf("%s[Running ✓]%s", colNeonGreen, ansiReset)
		stopState = fmt.Sprintf("%s[Ready]%s", colYellow, ansiReset)
	}

	var tsSetupState string
	switch {
	case cfg.TailscaleEnabled && s.TS.Connected:
		tsSetupState = fmt.Sprintf("%s[Active ✓]%s", colNeonGreen, ansiReset)
	case cfg.TailscaleEnabled && cfg.TailscaleAuthKey != "":
		tsSetupState = fmt.Sprintf("%s[Connecting]%s", colCyan, ansiReset)
	case cfg.TailscaleEnabled && s.TS.AuthURL != "":
		tsSetupState = fmt.Sprintf("%s[Login Pending]%s", colOrange, ansiReset)
	case cfg.TailscaleEnabled:
		tsSetupState = fmt.Sprintf("%s[Not Logged In]%s", colYellow, ansiReset)
	case cfg.TailscaleAuthKey != "":
		tsSetupState = fmt.Sprintf("%s[Configured]%s", colCyan, ansiReset)
	default:
		tsSetupState = fmt.Sprintf("%s[Disabled ✗]%s", colMuted, ansiReset)
	}

	debugState := fmt.Sprintf("%s[OFF]%s", colMuted, ansiReset)
	if cfg.Debug || IsVerboseDebug() {
		debugState = fmt.Sprintf("%s[ON ✓]%s", colNeonGreen, ansiReset)
	}

	displayCfgDir := cfg.StorageDir
	if home, err := os.UserHomeDir(); err == nil && strings.HasPrefix(displayCfgDir, home) {
		displayCfgDir = "~" + strings.TrimPrefix(displayCfgDir, home)
	}
	if len(displayCfgDir) > 16 {
		displayCfgDir = "~/.../" + filepath.Base(displayCfgDir)
	}

	cvOn, cvMark := onOff(s.Sys.Enabled)
	tsOn, tsMark := onOff(s.TSEnabled)
	certOn, certMark := onOff(cfg.TailscaleHTTPS)

	left = []menuItem{
		{"[1] Start Service", startState},
		{"[2] Stop Service", stopState},
		{"[3] Master Password", fmt.Sprintf("%s[Configured ✓]%s", colGreen, ansiReset)},
		{"[4] Tailscale Setup", tsSetupState},
		{"[5] Storage Directory", fmt.Sprintf("%s[%s]%s", colWhite, displayCfgDir, ansiReset)},
		{"[6] Diagnostic Center", debugState},
		{"[7] Port Configuration", fmt.Sprintf("%s[%s]%s", colWhite, formatListenAddr(cfg.ListenAddr), ansiReset)},
	}
	right = []menuItem{
		{"[8]  Startup Service", fmt.Sprintf("[%s %s]", cvOn, cvMark)},
		{"[9]  Tailscale Embedded", fmt.Sprintf("[%s %s]", tsOn, tsMark)},
		{"[10] Max Upload Limit", fmt.Sprintf("[%d MB]", cfg.MaxUploadMB)},
		{"[11] Trash Retention TTL", fmt.Sprintf("[%d Days]", cfg.TrashTTLDays)},
		{"[12] Tailscale HTTPS", fmt.Sprintf("[%s %s]", certOn, certMark)},
		{"[13] Open Web App", "[o]"},
		{"[14] Drive Access", fmt.Sprintf("[%d app passwords]", len(cfg.AppPasswords))},
		{"[99] Full Uninstall", fmt.Sprintf("[%sDanger%s]", colRed, ansiReset)},
	}
	return left, right
}

// renderMenuItems lays items out in a column of width w with the states
// aligned; when space is short the label is truncated before the state.
func renderMenuItems(items []menuItem, w int) []string {
	labelW := 0
	for _, it := range items {
		labelW = max(labelW, TextWidth(it.label))
	}
	out := make([]string, len(items))
	for i, it := range items {
		sw, tw := TextWidth(it.state), TextWidth(it.label)
		var lw int
		switch {
		case tw+1+sw <= w: // full label + state: align states, shift left if needed
			lw = max(min(labelW+2, w-sw), tw+1)
		case w-sw >= min(tw+1, w*3/5): // keep the state, truncate the label a little
			lw = w - sw
		default: // too narrow for both: label first
			out[i] = FitWidth(it.label+" "+it.state, w)
			continue
		}
		out[i] = FitWidth(FitWidth(it.label, lw)+it.state, w)
	}
	return out
}

// menuNeed is the width a column needs to show every label and state in full.
func menuNeed(items []menuItem) int {
	n := 0
	for _, it := range items {
		n = max(n, TextWidth(it.label)+1+TextWidth(it.state))
	}
	return n
}

// splitColumns returns the left column width for a two-column menu whose
// columns share total columns: content-proportional, spare split evenly.
func splitColumns(left, right []menuItem, total int) int {
	nl, nr := menuNeed(left), menuNeed(right)
	if nl+nr <= total {
		return nl + (total-nl-nr)/2
	}
	return total * nl / (nl + nr)
}

// menuPanel renders Quick Actions & Configuration with two columns when
// twoCol, otherwise one; h is the panel height. Items that don't fit are
// replaced by an "enlarge" hint (the numbers keep working).
func menuPanel(left, right []menuItem, w, h int, twoCol bool) []string {
	const title, sub = "Quick Actions & Configuration", "[1-14] select • [99] uninstall"
	inner := w - 4
	var body []string
	if twoCol {
		colL := splitColumns(left, right, w-7)
		colR := w - 7 - colL
		l, r := renderMenuItems(left, colL), renderMenuItems(right, colR)
		for i := 0; i < max(len(l), len(r)); i++ {
			li, ri := strings.Repeat(" ", colL), strings.Repeat(" ", colR)
			if i < len(l) {
				li = l[i]
			}
			if i < len(r) {
				ri = r[i]
			}
			body = append(body, li+" "+colBorder+"│"+ansiReset+" "+ri)
		}
	} else {
		body = renderMenuItems(append(append([]menuItem{}, left...), right...), inner)
	}
	if room := h - 2; room < len(body) && room >= 1 {
		body = append(body[:room-1], colYellow+"… enlarge the window (numbers still work)"+ansiReset)
	}
	return Panel(title, "", sub, w, h, body)
}

// ---------------------------------------------------------------------------
// Layout
// ---------------------------------------------------------------------------

func (a *dashApp) renderDashboard(cols, rows int) []string {
	if cols < minCols || rows < minRows {
		return tooSmall(cols, rows)
	}
	s := a.b.Snapshot()
	header := a.renderHeader(s, cols)
	footer := a.dashFooter(cols)
	body := a.dashBody(s, cols, rows-2)
	return VStack([]string{header}, body, []string{footer})
}

// Layout heights.
const (
	statusPanelH = 9  // 7 rows + borders
	menuH2       = 9  // two-column menu: 7 rows + borders
	menuH1       = 16 // one-column menu: 14 rows + borders
	wideCols     = 100
	tightCols    = 80 // side by side even below wideCols when stacking can't fit
	menu2Cols    = 76 // two-column menu needs this many columns
	summaryMinH  = 5
)

type dashLayout int

const (
	layoutWide    dashLayout = iota // panels side by side + 2-col menu
	layoutStacked                   // panels stacked + 1/2-col menu
	layoutCompact                   // summary panel + menu
)

// chooseLayout picks the richest layout that fits cols × h (h excludes the
// header and footer rows).
func chooseLayout(cols, h int) dashLayout {
	stackMenu := menuH1
	if cols >= menu2Cols {
		stackMenu = menuH2
	}
	switch {
	case cols >= wideCols && h >= statusPanelH+menuH2:
		return layoutWide
	case h >= 2*statusPanelH+stackMenu:
		return layoutStacked
	case cols >= tightCols && h >= statusPanelH+menuH2:
		return layoutWide
	}
	return layoutCompact
}

// dashBody arranges the status panels and the menu in exactly h rows.
func (a *dashApp) dashBody(s dashSnapshot, cols, h int) []string {
	left, right := menuItems(s, a.cfg)
	twoCol := cols >= menu2Cols
	switch chooseLayout(cols, h) {
	case layoutWide:
		lw := (cols - 2) / 2
		rw := cols - 2 - lw
		extra := graphRows(rw, h-statusPanelH-menuH2)
		ph := statusPanelH + extra
		top := HJoin(2,
			Panel("CloudVault System", badgeOnline(s), "cloudvault.service", lw, ph, cvLines(s, a.cfg, lw-4)),
			a.tsPanel(s, rw, extra))
		return VStack(top, menuPanel(left, right, cols, h-ph, true))
	case layoutStacked:
		mh := menuH1
		if twoCol {
			mh = menuH2
		}
		extra := graphRows(cols, h-2*statusPanelH-mh)
		cv := Panel("CloudVault System", badgeOnline(s), "cloudvault.service", cols, statusPanelH, cvLines(s, a.cfg, cols-4))
		return VStack(cv, a.tsPanel(s, cols, extra), menuPanel(left, right, cols, h-2*statusPanelH-extra, twoCol))
	}
	// Compact: one summary panel plus as much of the menu as fits.
	mh := menuH1
	if twoCol {
		mh = menuH2
	}
	mh = min(mh, max(h-summaryMinH, 3))
	sh := h - mh
	if sh < summaryMinH { // not even a summary fits: give everything to the menu
		return menuPanel(left, right, cols, h, twoCol)
	}
	return VStack(Panel("CloudVault System", badgeOnline(s), "cloudvault.service", cols, sh, a.summaryLines(s, cols-4)),
		menuPanel(left, right, cols, mh, twoCol))
}

// summaryLines is the compact panel body: the most important fields of both
// status panels, in priority order (the panel keeps as many as fit).
func (a *dashApp) summaryLines(s dashSnapshot, inner int) []string {
	cv := cvLines(s, a.cfg, inner)
	ts := tsLines(s, a.cfg, a.inlineTraffic(inner))
	mesh := fmt.Sprintf("%sMesh%s    %s %s%s%s", colMuted, ansiReset, badgeTailscale(s), colWhite, s.TS.IP, ansiReset)
	// cv: CPU RAM Disk Storage Net Daemon Uptime; ts: IP Endpoint Proxy Peers SSL Traffic Status
	return []string{cv[0], cv[1], cv[2], mesh, cv[5], cv[4], ts[1], ts[5], cv[6], cv[3], ts[6], ts[3], ts[2], ts[4]}
}

// tsPanel renders the Tailscale panel with `extra` graph rows under Traffic.
func (a *dashApp) tsPanel(s dashSnapshot, w, extra int) []string {
	inner := w - 4
	var lines []string
	if extra >= 2 {
		t := a.traffic(inner)
		base := tsLines(s, a.cfg, fmt.Sprintf("%s %s(WireGuard Mesh)%s", t.label(), colMuted, ansiReset))
		lines = append(lines, base[:6]...) // ... Traffic
		lines = append(lines, brailleGraph(t.vals, t.scale, inner, extra)...)
		lines = append(lines, base[6:]...) // Status
	} else {
		lines = tsLines(s, a.cfg, a.inlineTraffic(inner))
	}
	return Panel("Tailscale Mesh & Proxy", badgeTailscale(s), "wireguard mesh", w, statusPanelH+extra, lines)
}

// tooSmall is the centred notice shown when the terminal is below minCols×minRows.
func tooSmall(cols, rows int) []string {
	msg := []string{
		colYellow + "Terminal too small" + ansiReset,
		fmt.Sprintf("%dx%d, need %dx%d", cols, rows, minCols, minRows),
		colMuted + "q quits" + ansiReset,
	}
	out := BlankBlock(cols, rows)
	top := max((rows-len(msg))/2, 0)
	for i, m := range msg {
		if top+i < rows {
			out[top+i] = padCenter(m, cols)
		}
	}
	return out
}
