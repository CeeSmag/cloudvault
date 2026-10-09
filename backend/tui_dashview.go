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
		hint("d", "Diagnostics", colBrightCyan, 40),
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
		tunnelStateStr = fmt.Sprintf("%sMesh offline - set up with [6] Remote Access%s", colYellow, ansiReset)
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
// First-Time Setup and Quick Actions menus
// ---------------------------------------------------------------------------

type menuItem struct {
	label string // "[1] Set Master Password"
	state string // coloured status badge
}

func onOff(on bool) (string, string) {
	if on {
		return colNeonGreen + "ON" + ansiReset, fmt.Sprintf("%s✓%s", colNeonGreen, ansiReset)
	}
	return colRed + "OFF" + ansiReset, fmt.Sprintf("%s✗%s", colRed, ansiReset)
}

// stepStatus is a First-Time Setup step's indicator.
type stepStatus int

const (
	stepDone     stepStatus = iota // set (green)
	stepTodo                       // needs to be set (red)
	stepWrong                      // set, but something is wrong (red)
	stepOptional                   // optional and not used (grey)
)

type setupStep struct {
	label  string
	status stepStatus
	detail string // a few words shown with the indicator
}

// badge renders the step's indicator, e.g. "[✓ Set]" or "[✗ Not set]".
func (st setupStep) badge() string {
	switch st.status {
	case stepDone:
		return state(colNeonGreen, "✓ "+st.detail)
	case stepTodo:
		return state(colRed, "✗ "+st.detail)
	case stepWrong:
		return state(colRed, "⚠ "+st.detail)
	}
	return state(colMuted, "○ "+st.detail)
}

// setupSteps are the first-time setup steps [1]-[7] in the order they are
// best done, each with its live status.
func setupSteps(s dashSnapshot, cfg *Config) []setupStep {
	steps := make([]setupStep, 0, 7)
	add := func(label string, status stepStatus, detail string) {
		steps = append(steps, setupStep{label, status, detail})
	}

	// [1] Master password.
	switch {
	case cfg.MasterPassword == "":
		add("Set Master Password", stepTodo, "Not set")
	case s.TSSErr == errStalePassword.Error():
		add("Set Master Password", stepWrong, "Server uses old one · [r]")
	default:
		add("Set Master Password", stepDone, "Set")
	}

	// [2] Storage folder.
	switch p := s.StoreErr; p {
	case "":
		add("Choose Storage Folder", stepDone, shortPath(cfg.StorageDir, 18))
	case "not set", "folder missing":
		add("Choose Storage Folder", stepTodo, capitalize(p))
	default:
		add("Choose Storage Folder", stepWrong, capitalize(p))
	}

	// [3] Server running.
	switch {
	case s.CVOnline:
		add("Start the Server", stepDone, "Running")
	case s.Sys.Active:
		add("Start the Server", stepWrong, "Not responding")
	default:
		add("Start the Server", stepTodo, "Stopped")
	}

	// [4] Start at boot.
	if s.Sys.Enabled {
		add("Start Automatically at Boot", stepDone, "On")
	} else {
		add("Start Automatically at Boot", stepTodo, "Off")
	}

	// [5] Local network: listen address and firewall.
	port := listenPort(cfg.ListenAddr)
	switch {
	case !listensOnNetwork(cfg.ListenAddr):
		add("Local Network Access", stepOptional, "This PC only")
	case s.FW.Installed && s.FW.Enabled && len(s.FW.Allowed) == 0:
		add("Local Network Access", stepWrong, "Firewall blocks "+port)
	default:
		add("Local Network Access", stepDone, "Port "+port+" open")
	}

	// [6] Remote access through Tailscale.
	tsLoggedIn := s.TSSErr == "" && s.TSS.loggedIn()
	switch {
	case !cfg.TailscaleEnabled:
		add("Remote Access (Tailscale)", stepOptional, "Off · optional")
	case s.TSSErr != "" && !s.CVOnline:
		add("Remote Access (Tailscale)", stepTodo, "Start server first")
	case s.TSS.LoginActive || s.TSS.AuthURL != "":
		add("Remote Access (Tailscale)", stepTodo, "Approve login")
	case !tsLoggedIn && !s.TS.Connected:
		add("Remote Access (Tailscale)", stepTodo, "Log in needed")
	case cfg.TailscaleHTTPS && !s.TS.ServeActive:
		add("Remote Access (Tailscale)", stepWrong, "HTTPS not active")
	default:
		add("Remote Access (Tailscale)", stepDone, "Connected")
	}

	// [7] App passwords for VaultDrive / WebDAV.
	if n := len(cfg.AppPasswords); n > 0 {
		add("Drive App Passwords", stepDone, fmt.Sprintf("%d saved", n))
	} else {
		add("Drive App Passwords", stepTodo, "None yet")
	}
	return steps
}

// setupProgress counts the steps that need nothing more (done or optional).
func setupProgress(steps []setupStep) (ok, total int) {
	for _, st := range steps {
		if st.status == stepDone || st.status == stepOptional {
			ok++
		}
	}
	return ok, len(steps)
}

func capitalize(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// shortPath shows path with ~ for the home folder, shortened to about n columns.
func shortPath(path string, n int) string {
	if home, err := os.UserHomeDir(); err == nil && home != "" && strings.HasPrefix(path, home) {
		path = "~" + strings.TrimPrefix(path, home)
	}
	if len(path) > n {
		path = "…/" + filepath.Base(path)
	}
	return path
}

// menuItems returns the First-Time Setup steps ([1]-[7]) and the Quick
// Actions & Settings ([8]-[14], [99]). No option appears in both.
func menuItems(s dashSnapshot, cfg *Config) (setup, actions []menuItem) {
	for i, st := range setupSteps(s, cfg) {
		setup = append(setup, menuItem{fmt.Sprintf("[%d] %s", i+1, st.label), st.badge()})
	}

	webState := state(colCyan, "o")
	if !s.CVOnline {
		webState = state(colMuted, "server stopped")
	}
	stopState := state(colMuted, "already stopped")
	if s.CVOnline || s.Sys.Active {
		stopState = state(colYellow, "x")
	}
	debugState := state(colMuted, "d · debug log OFF")
	if cfg.Debug || IsVerboseDebug() {
		debugState = state(colNeonGreen, "d · debug log ON")
	}
	actions = []menuItem{
		{"[8]  Open Web App", webState},
		{"[9]  Restart Server", state(colOrange, "r")},
		{"[10] Stop Server", stopState},
		{"[11] Max Upload Size", state(colWhite, fmt.Sprintf("%d MB", cfg.MaxUploadMB))},
		{"[12] Keep Deleted Files", state(colWhite, fmt.Sprintf("%d days", cfg.TrashTTLDays))},
		{"[13] Diagnostics & Logs", debugState},
		{"[14] Reset All Settings", state(colYellow, "Caution")},
		{"[99] Uninstall CloudVault", state(colRed, "Danger")},
	}
	return setup, actions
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

// halves splits items into two columns, the left one the longer.
func halves(items []menuItem) (left, right []menuItem) {
	n := (len(items) + 1) / 2
	return items[:n], items[n:]
}

// menuPanel renders one menu with two columns when twoCol (items run down
// the left column, then the right), otherwise one; h is the panel height.
// Items that don't fit are replaced by an "enlarge" hint (the numbers keep
// working).
func menuPanel(title, badge, sub string, items []menuItem, w, h int, twoCol bool) []string {
	var body []string
	if twoCol {
		left, right := halves(items)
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
		body = renderMenuItems(items, w-4)
	}
	if room := h - 2; room < len(body) && room >= 1 {
		body = append(body[:room-1], colYellow+"… enlarge the window (numbers still work)"+ansiReset)
	}
	return Panel(title, badge, sub, w, h, body)
}

// menuRows is the height a menu panel needs to show every item.
func menuRows(items []menuItem, twoCol bool) int {
	if twoCol {
		return (len(items)+1)/2 + 2
	}
	return len(items) + 2
}

// menuBlock stacks First-Time Setup above Quick Actions & Settings in
// exactly h rows. When space is short, a finished setup list shrinks to one
// summary line first; otherwise both panels give up rows.
func menuBlock(s dashSnapshot, cfg *Config, w, h int, twoCol bool) []string {
	if h <= 0 {
		return nil
	}
	steps := setupSteps(s, cfg)
	setup, actions := menuItems(s, cfg)
	ok, total := setupProgress(steps)
	badge := fmt.Sprintf("%s● %d/%d ready%s", colYellow, ok, total, ansiReset)
	if ok == total {
		badge = fmt.Sprintf("%s● %d/%d ready%s", colNeonGreen, ok, total, ansiReset)
	}
	const setupTitle, setupSub = "First-Time Setup", "steps in order • [1-7] open a step"
	const actTitle, actSub = "Quick Actions & Settings", "[8-14] select • [99] uninstall"

	// One column reads best (the steps in a single list); use two only
	// where one does not fit, the actions first.
	twoS, twoA := false, false
	if twoCol && menuRows(setup, false)+menuRows(actions, false) > h {
		twoA = true
		twoS = menuRows(setup, false)+menuRows(actions, true) > h
	}
	needS, needA := menuRows(setup, twoS), menuRows(actions, twoA)
	if needS+needA > h && ok == total {
		setup = []menuItem{{colNeonGreen + "✓ All steps done" + ansiReset + " · [1-7] still open each step", ""}}
		needS, twoS = 3, false
	}
	sh := needS
	if needS+needA > h {
		sh = min(needS, max(h-needA, (h+1)/2))
	}
	return VStack(
		menuPanel(setupTitle, badge, setupSub, setup, w, sh, twoS),
		menuPanel(actTitle, "", actSub, actions, w, h-sh, twoA))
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
	menuH2       = 12 // two-column menus: setup 4 rows + actions 4 rows + borders
	menuH1       = 19 // one-column menus: setup 7 rows + actions 8 rows + borders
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
		return VStack(top, menuBlock(s, a.cfg, cols, h-ph, true))
	case layoutStacked:
		mh := menuH1
		if twoCol {
			mh = menuH2
		}
		extra := graphRows(cols, h-2*statusPanelH-mh)
		cv := Panel("CloudVault System", badgeOnline(s), "cloudvault.service", cols, statusPanelH, cvLines(s, a.cfg, cols-4))
		return VStack(cv, a.tsPanel(s, cols, extra), menuBlock(s, a.cfg, cols, h-2*statusPanelH-extra, twoCol))
	}
	// Compact: one summary panel plus as much of the menu as fits.
	mh := menuH1
	if twoCol {
		mh = menuH2
	}
	mh = min(mh, max(h-summaryMinH, 3))
	sh := h - mh
	if sh < summaryMinH { // not even a summary fits: give everything to the menu
		return menuBlock(s, a.cfg, cols, h, twoCol)
	}
	return VStack(Panel("CloudVault System", badgeOnline(s), "cloudvault.service", cols, sh, a.summaryLines(s, cols-4)),
		menuBlock(s, a.cfg, cols, mh, twoCol))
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
