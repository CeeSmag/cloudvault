package tui

// The main dashboard page: what the server is doing, how far setup has got,
// and the things you can do about it.
//
// Two status panels (the service and the Tailscale mesh) sit above three menu
// panels (First-Time Setup, Quick Actions and Settings). How they are arranged depends
// on the terminal: side by side when there is room, stacked when it is tall
// but narrow, and merged into one summary when it is short.

import (
	"fmt"
	"runtime"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"

	"cloudvault/internal/config"
)

// btLabelW is the width of the label column in a status panel, so values line
// up down the panel.
const btLabelW = 8

// btMeterWidth is how wide a meter may be in a panel of this inner width,
// leaving room for the label and the reading.
func btMeterWidth(inner int) int {
	return min(max(inner-28, 4), 60)
}

// btRow is one status row: a muted label and its value.
func btRow(label, value string) string {
	return stMuted.Render(btPad(label, btLabelW)) + " " + value
}

// header is the strip along the top of every page.
func (m *btModel) header(cols int, segs []btSegment) string {
	return btPanelTop("", btFitSegments(segs, cols-8), cols)
}

// dashHeader names the program, the machine and the time, dropping the least
// useful part first when the terminal narrows.
func (m *btModel) dashHeader(cols int) string {
	met := m.snap.Met
	segs := []btSegment{
		{text: stWhite.Render("CloudVault v" + Version), prio: 100},
		{text: stCyan.Render(met.Hostname), prio: 60},
		{text: stMuted.Render(fmt.Sprintf("%s (%d Cores)", met.OSName, max(met.CloudThreads, 0))), prio: 20},
		{text: stMuted.Render(fmt.Sprintf("Load: %.2f", met.Load1m)), prio: 40},
		{text: stGreen.Render(m.clock()), prio: 80},
	}
	return m.header(cols, segs)
}

// footer is the bottom row: a live spinner, the key hints (or the latest
// result, which takes their place), and the number being typed.
func (m *btModel) footer(cols int, mode string, hints []btHint) string {
	left := " " + stGreen.Render(btSpinner(m.ticks)) + " " + stWhite.Render(mode)
	right := ""
	if m.digits != "" {
		right = stKey.Render("#"+m.digits) + " "
	}
	budget := cols - btWidth(left) - btWidth(right) - 3
	body := btFitHints(hints, budget)
	if m.flash != "" {
		style := stMint
		if m.flashBad {
			style = stAmber
		}
		body = style.Render(btTrunc(m.flash, max(budget, 0)))
	}
	row := left + stBorder.Render(" │ ") + body
	return btFit(btPad(row, cols-btWidth(right))+right, cols)
}

// dashFooter is the dashboard's hint bar. Quit has the highest priority, so
// it is the one hint that never disappears.
func (m *btModel) dashFooter(cols int) string {
	var hints []btHint
	switch m.dashPage {
	case btDashMonitor:
		hints = []btHint{
			{key: "Tab", label: "Page 2/4", style: stKey, prio: 70},
			{key: "d", label: "Diagnostics", style: stKey, prio: 40},
			{key: "o", label: "Web", style: stCyan, prio: 30},
			{key: "r", label: "Restart", style: stOrange, prio: 20},
			{key: "Ctrl+Q", label: "Stop & Exit", style: stRed, prio: 25},
			{key: "q", label: "Quit", style: stRed, prio: 1000},
		}
	case btDashSetup:
		hints = []btHint{
			{key: "↑↓", label: "Move", style: stKey, prio: 60},
			{key: "↵", label: "Open", style: stKey, prio: 55},
			{key: "Tab", label: "Page 3/4", style: stKey, prio: 70},
			{key: "Ctrl+Q", label: "Stop & Exit", style: stRed, prio: 25},
			{key: "q", label: "Quit", style: stRed, prio: 1000},
		}
	case btDashTheme:
		hints = []btHint{
			{key: "↑↓", label: "Move", style: stKey, prio: 60},
			{key: "↵", label: "Open", style: stKey, prio: 55},
			{key: "Tab", label: "Page 1/4", style: stKey, prio: 70},
			{key: "Ctrl+Q", label: "Stop & Exit", style: stRed, prio: 25},
			{key: "q", label: "Quit", style: stRed, prio: 1000},
		}
	default: // btDashActions
		hints = []btHint{
			{key: "↑↓", label: "Move", style: stKey, prio: 60},
			{key: "←→", label: "Panel", style: stKey, prio: 50},
			{key: "↵", label: "Open", style: stKey, prio: 55},
			{key: "Tab", label: "Page 4/4", style: stKey, prio: 70},
			{key: "d", label: "Diagnostics", style: stKey, prio: 40},
			{key: "o", label: "Web", style: stCyan, prio: 30},
			{key: "r", label: "Restart", style: stOrange, prio: 20},
			{key: "Ctrl+Q", label: "Stop & Exit", style: stRed, prio: 25},
			{key: "q", label: "Quit", style: stRed, prio: 1000},
		}
	}
	return m.footer(cols, "LIVE 1s", hints)
}

// cvBadge is the service's state, for the status panel's tab.
func (m *btModel) cvBadge() string {
	if m.snap.CVOnline {
		return stGreen.Render("● ONLINE")
	}
	return stRed.Render("● OFFLINE")
}

// cvLines are the service status rows.
func (m *btModel) cvLines(inner, extra int) []string {
	s := m.snap
	mw := btMeterWidth(inner)
	mem := s.Met
	daemon := stRed.Render("Inactive (stopped)")
	if s.Sys.Active {
		daemon = fmt.Sprintf("%s %s %s", stWhite.Render("PID "+strconv.Itoa(s.Sys.PID)),
			stBorder.Render("│"), stMuted.Render("Port ")+stGreen.Render(m.cfg.ListenAddr))
	}
	rows := []string{
		btRow("CPU", fmt.Sprintf("%s  %5.1f%%", btMeter(s.CPUPct, mw), s.CPUPct)),
		btRow("RAM", fmt.Sprintf("%s  %5.1f%% %s", btMeter(mem.MemPct, mw), mem.MemPct,
			stMuted.Render(fmt.Sprintf("(%.1fG)", mem.MemTotalGB)))),
		btRow("Disk", fmt.Sprintf("%s  %5.1f%% %s", btMeter(s.Storage.Pct, mw), s.Storage.Pct,
			stMuted.Render(fmt.Sprintf("(%.1fG)", s.Storage.TotalGB)))),
	}
	rows = append(rows, m.storageRows()...)
	rows = append(rows,
		btRow("Net", fmt.Sprintf("%s %s   %s %s", stGreen.Render("▲"), btRate(s.TxRate),
			stCyan.Render("▼"), btRate(s.RxRate))),
		btRow("Daemon", daemon),
		btRow("Uptime", fmt.Sprintf("%s %s %s", stMuted.Render("System: ")+s.Uptime,
			stBorder.Render("│"), stMuted.Render("App: ")+s.CVUptime)))
	if extra >= 2 {
		folder := s.Storage.Path
		if folder == "" {
			folder = "default"
		}
		rows = append(rows, btRow("Folder", stMuted.Render(btFit(folder, max(inner-btLabelW-1, 4)))))
		engine := fmt.Sprintf("%s %s %s",
			stWhite.Render(strconv.Itoa(mem.Goroutines)+" routines"),
			stBorder.Render("│"),
			stMuted.Render(strconv.Itoa(max(mem.CloudThreads, 1))+" threads"))
		rows = append(rows, btRow("Engine", engine))
	}
	return rows
}

// btStorageSubW is the width of the second label column in the Storage rows.
const btStorageSubW = 7

// storageRows are the three Storage rows: what the whole disk holds, what
// CloudVault holds and may still use, and what is waiting in the trash.
func (m *btModel) storageRows() []string {
	s := m.snap
	sub := func(label string) string { return stMuted.Render(btPad(label, btStorageSubW)) }
	usedFree := func(used, free int64) string {
		return stWhite.Render(btBytes(used)) + stMuted.Render(" used") + " " + stBorder.Render("│") + " " +
			stGreen.Render(btBytes(free)) + stMuted.Render(" free")
	}

	system := stMuted.Render("not readable")
	if s.Storage.TotalGB > 0 {
		system = usedFree(s.Storage.UsedBytes, s.Storage.FreeBytes)
	}
	// CloudVault may use the free disk space except the reserve it keeps for
	// the system, and no more than the storage limit: what uploads are held to.
	vault := stMuted.Render("measuring…")
	if s.Vault.Ready {
		vault = usedFree(s.Vault.VaultBytes, m.storageRoom())
	}
	trash := stMuted.Render("measuring…")
	switch {
	case s.Vault.Ready && s.Vault.TrashCount == 0:
		trash = stMuted.Render("empty")
	case s.Vault.Ready:
		trash = stWhite.Render(btBytes(s.Vault.TrashBytes)) + stMuted.Render(fmt.Sprintf(" · %d items", s.Vault.TrashCount))
	}
	return []string{
		btRow("Storage", sub("System")+system),
		btRow("", sub("Vault")+vault),
		btRow("", sub("Trash")+trash),
	}
}

// tsBadge is the mesh's state.
func (m *btModel) tsBadge() string {
	if m.snap.TS.Connected {
		return stGreen.Render("● CONNECTED")
	}
	return stRed.Render("● DISCONNECTED")
}

// tsLines are the Tailscale status rows, with the traffic graph taking the
// rows left over when there is room for one.
func (m *btModel) tsLines(inner, graphRows int) []string {
	s := m.snap
	ip := stMuted.Render("Not connected")
	if s.TS.Connected && s.TS.IP != "" {
		ip = s.TS.IP + " " + stMuted.Render("(WireGuard)")
	}
	endpoint := stMuted.Render("None (Tailscale disconnected)")
	switch {
	case s.TS.ServeURL != "":
		endpoint = stCyan.Render(s.TS.ServeURL)
	case btIsHostname(s.TS.MagicDNS):
		endpoint = stMuted.Render("https://" + s.TS.MagicDNS + " (offline)")
	case s.TS.MagicDNS != "":
		// The collector puts a human explanation here when there is no name
		// yet, so it is shown as one rather than turned into a URL.
		endpoint = stMuted.Render(s.TS.MagicDNS)
	}
	peers := stMuted.Render("None detected")
	if s.TS.PeersCount > 0 {
		peers = fmt.Sprintf("%d online: %s", s.TS.PeersCount, strings.Join(s.TS.PeersList, ", "))
	}
	cert := stRed.Render("Inactive ✗")
	if s.TS.ServeActive {
		cert = "Active " + stMuted.Render("(Let's Encrypt / MagicDNS)") + " " + stGreen.Render("✓")
	}
	status := stAmber.Render("Mesh offline - set up with [6] Remote Access")
	if s.TS.Connected && s.TS.ServeActive {
		status = stGreen.Render("Serving Remote HTTPS Mesh")
	}
	rows := []string{
		btRow("IP Addr", ip),
		btRow("Endpoint", endpoint),
		btRow("Proxy", m.cfg.ListenAddr+" "+stMuted.Render("→ Port 443 (TLS)")),
		btRow("Peers", peers),
		btRow("SSL Cert", cert),
	}
	if graphRows >= 2 {
		vals, scale := m.trafficWindow(inner)
		rows = append(rows, btRow("Traffic", stMuted.Render("≤"+btRateShort(scale)+" · 120s (WireGuard Mesh)")))
		rows = append(rows, btBraille(vals, scale, inner, graphRows)...)
	} else {
		// Calculate available width for inline sparkline with styled brackets [···]
		// Overheads: label column (btLabelW = 8) + 1 space between label and value + brackets (2) + 1 space before text
		approxLabelW := 12
		cells := max(inner-btLabelW-approxLabelW-4, 4)
		vals, scale := m.trafficWindow(cells)
		label := "≤" + btRateShort(scale) + " · 120s"
		actualCells := max(inner-btLabelW-btWidth(label)-4, 4)
		if actualCells != cells {
			cells = actualCells
			vals, scale = m.trafficWindow(cells)
			label = "≤" + btRateShort(scale) + " · 120s"
		}
		spark := btBraille(vals, scale, cells, 1)
		sparkWidget := stBorder.Render("[") + spark[0] + stBorder.Render("]")
		rows = append(rows, btRow("Traffic", sparkWidget+" "+stMuted.Render(label)))
	}
	return append(rows, btRow("Status", status))
}

// btIsHostname reports whether s is a name a URL can be built from, rather
// than one of the explanations the collector puts in the same field.
func btIsHostname(s string) bool {
	return s != "" && strings.Contains(s, ".") && !strings.ContainsAny(s, " \t[]")
}

// trafficWindow resamples the last two minutes of traffic to the width of the
// graph, two samples per cell, and picks the scale to draw it against.
func (m *btModel) trafficWindow(cells int) ([]float64, float64) {
	vals := btResample(m.net, m.now(), btGraphWindow, max(cells, 1)*2)
	return vals, btGraphScale(vals)
}

// summaryLines are the most important rows of both panels, for a terminal too
// short to show either in full.
func (m *btModel) summaryLines(inner int) []string {
	s := m.snap
	mw := btMeterWidth(inner)
	return []string{
		btRow("CPU", fmt.Sprintf("%s  %5.1f%%", btMeter(s.CPUPct, mw), s.CPUPct)),
		btRow("RAM", fmt.Sprintf("%s  %5.1f%%", btMeter(s.Met.MemPct, mw), s.Met.MemPct)),
		btRow("Disk", fmt.Sprintf("%s  %5.1f%%", btMeter(s.Storage.Pct, mw), s.Storage.Pct)),
		btRow("Net", fmt.Sprintf("%s %s   %s %s", stGreen.Render("▲"), btRate(s.TxRate),
			stCyan.Render("▼"), btRate(s.RxRate))),
		btRow("Remote", m.tsBadge()),
	}
}

// dashScreen draws the active dashboard page with header, tab bar, body, and footer.
func (m *btModel) dashScreen(cols, rows int) []string {
	body := rows - 3 // 1 header, 1 tab bar, 1 footer
	if body < 1 {
		body = 1
	}
	tabBar := m.dashTabBar(cols)
	var lines []string
	switch m.dashPage {
	case btDashMonitor:
		lines = m.dashMonitorScreen(cols, body)
	case btDashSetup:
		lines = m.dashSetupScreen(cols, body)
	case btDashActions:
		lines = m.dashActionsScreen(cols, body)
	case btDashTheme:
		lines = m.dashThemeScreen(cols, body)
	default:
		lines = m.dashMonitorScreen(cols, body)
	}

	out := append([]string{m.dashHeader(cols), tabBar}, btFrame(lines, cols, body)...)
	return append(out, m.dashFooter(cols))
}

// dashTabBar renders the tab navigation bar across the top of the dashboard pages.
func (m *btModel) dashTabBar(cols int) string {
	active := m.dashPage

	tab := func(page btDashPage, num, label string) string {
		if page == active {
			return stBorder.Render("[") + stWhite.Render(num) + " " + stGreen.Render("●") + " " + stTitle.Render(label) + stBorder.Render("]")
		}
		return stMuted.Render(num + " " + label)
	}

	setupLabel := "First-Time Setup"
	if active == btDashSetup {
		if steps := m.btSetupSteps(); steps != nil {
			setupLabel = "Setup " + btSetupBadge(steps)
		}
	} else if cols < 100 {
		setupLabel = "Setup"
	}

	actionsLabel := "Quick Actions & Settings"
	if cols < 100 {
		actionsLabel = "Actions & Settings"
	}
	if cols < 75 {
		actionsLabel = "Actions"
	}

	t1 := tab(btDashMonitor, "1", "Monitor")
	t2 := tab(btDashSetup, "2", setupLabel)
	t3 := tab(btDashActions, "3", actionsLabel)
	t4 := tab(btDashTheme, "4", "Theme")

	sep := stBorder.Render(" │ ")
	tabs := " " + t1 + sep + t2 + sep + t3 + sep + t4
	hint := stKey.Render("[Tab]") + " " + stMuted.Render("Next Page") + " "

	if btWidth(tabs)+btWidth(hint)+2 <= cols {
		return btPad(tabs, cols-btWidth(hint)) + hint
	}
	hint = stKey.Render("[Tab]") + " "
	if btWidth(tabs)+btWidth(hint)+1 <= cols {
		return btPad(tabs, cols-btWidth(hint)) + hint
	}
	return btFit(tabs, cols)
}

// dashMonitorScreen draws Page 1: CloudVault System and Tailscale Mesh & Proxy.
func (m *btModel) dashMonitorScreen(cols, body int) []string {
	if body <= 0 {
		return nil
	}
	if cols >= btTightCols && body >= 8 {
		pad := m.sectionGap()
		avail := max(cols-pad, 0)
		lw := avail / 2
		rw := avail - lw
		gr := btGraphRows(rw-4, max(body-btStatusPanelH, 0))
		ph := body
		left := btPanel("CloudVault System", m.cvBadge(), "cloudvault.service", lw, ph, m.cvLines(lw-4, gr))
		right := btPanel("Tailscale Mesh & Proxy", m.tsBadge(), "wireguard mesh", rw, ph, m.tsLines(rw-4, gr))
		return btHJoin(pad, left, right)
	}

	if body >= 2*btStatusPanelH {
		topH := min(btStatusPanelH+2, body/2)
		botH := body - topH
		gr := btGraphRows(cols-4, max(botH-btStatusPanelH, 0))
		cv := btPanel("CloudVault System", m.cvBadge(), "cloudvault.service", cols, topH, m.cvLines(cols-4, 2))
		ts := btPanel("Tailscale Mesh & Proxy", m.tsBadge(), "wireguard mesh", cols, botH, m.tsLines(cols-4, gr))
		return btVStack(cv, ts)
	}

	sh := min(body, len(m.summaryLines(cols-4))+2)
	return btPanel("CloudVault System", m.cvBadge(), "cloudvault.service", cols, sh, m.summaryLines(cols-4))
}

// dashSetupScreen draws Page 2: First-Time Setup.
func (m *btModel) dashSetupScreen(cols, body int) []string {
	if body <= 0 {
		return nil
	}
	sec := m.setupSection()
	sec.oneCol = true
	return m.btMenuPanel(sec, 0, cols, body)
}

// dashActionsScreen draws Page 3: Quick Actions & Settings.
func (m *btModel) dashActionsScreen(cols, body int) []string {
	if body <= 0 {
		return nil
	}
	secs := []btSection{m.actionsSection(), m.settingsSection()}
	for i := range secs {
		secs[i].oneCol = true
	}
	if cols >= btTightCols && body >= 8 {
		pad := m.sectionGap()
		avail := max(cols-pad, 0)
		lw := avail / 2
		rw := avail - lw
		actions := m.btMenuPanel(secs[0], 0, lw, body)
		settings := m.btMenuPanel(secs[1], 1, rw, body)
		return btHJoin(pad, actions, settings)
	}

	h1 := min(btMenuRows(secs[0], cols), max(body/2, 3))
	h2 := max(body-h1, 3)
	actions := m.btMenuPanel(secs[0], 0, cols, h1)
	settings := m.btMenuPanel(secs[1], 1, cols, h2)
	return btVStack(actions, settings)
}

// dashThemeScreen draws Page 4: Theme.
func (m *btModel) dashThemeScreen(cols, body int) []string {
	if body <= 0 {
		return nil
	}
	sec := m.themeSection()
	sec.oneCol = true
	return m.btMenuPanel(sec, 0, cols, body)
}

// setupSection is the menu for First-Time Setup.
func (m *btModel) setupSection() btSection {
	steps := m.btSetupSteps()
	setup := btSection{
		title:    "First-Time Setup",
		badge:    btSetupBadge(steps),
		subtitle: "steps in order • ↑↓ move • ↵ open",
	}
	openers := []func(*btModel) tea.Cmd{
		func(m *btModel) tea.Cmd { return m.openPasswordEdit() },
		func(m *btModel) tea.Cmd { return m.openStorageEdit() },
		func(m *btModel) tea.Cmd { return m.startServer() },
		func(m *btModel) tea.Cmd { return m.toggleStartup() },
		func(m *btModel) tea.Cmd { m.setView(btViewNet); return nil },
		func(m *btModel) tea.Cmd { m.setView(btViewTS); return nil },
	}
	for i, step := range steps {
		badge := step.badge()
		setup.items = append(setup.items, btItem{
			num:   i + 1,
			label: step.label,
			badge: func(*btModel) string { return badge },
			run:   openers[i],
		})
	}
	return setup
}

// actionsSection is the menu for Quick Actions.
func (m *btModel) actionsSection() btSection {
	return btSection{
		title:    "Quick Actions",
		badge:    stMuted.Render("[5 tools]"),
		subtitle: "↵ open • ←→ switch panel",
		items: []btItem{
			{num: 7, label: "Open Web App", badge: (*btModel).webBadge, run: (*btModel).openWeb},
			{num: 8, label: "Restart Server", badge: (*btModel).restartBadge, run: (*btModel).restartServer},
			{num: 9, label: "Stop Server", badge: (*btModel).stopBadge, run: (*btModel).stopServer},
			{num: 12, label: "Trash", badge: (*btModel).trashSizeBadge, run: (*btModel).openTrash},
			{num: 16, label: "Diagnostics & Logs", badge: (*btModel).debugBadge,
				run: func(m *btModel) tea.Cmd { m.setView(btViewDiag); return nil }},
		},
	}
}

// settingsSection is the menu for Settings.
func (m *btModel) settingsSection() btSection {
	return btSection{
		title:    "Settings",
		badge:    stMuted.Render("[7 options]"),
		subtitle: "↵ open • ←→ switch panel • [99] uninstall",
		items: []btItem{
			{num: 10, label: "Storage Limits", badge: func(m *btModel) string {
				return m.withNotApplied(m.storageBadge(), setStorageLimit, setDiskReserve)
			}, run: (*btModel).openStorageSettings},
			{num: 11, label: "Keep Deleted Files", badge: (*btModel).trashBadge, run: (*btModel).openTrashEdit},
			{num: 13, label: "Video Transcoding", badge: func(m *btModel) string {
				return m.withNotApplied(m.hwAccelBadge(), setHardwareAccel)
			}, run: (*btModel).openHwAccel},
			{num: 14, label: "Junk File Filter", badge: func(m *btModel) string {
				return m.withNotApplied(m.junkBadge(), setIgnoreJunk)
			}, run: (*btModel).openJunkFilter},
			{num: 18, label: "Upload Workers", badge: func(m *btModel) string {
				return m.withNotApplied(m.uploadWorkersBadge(), setUploadWorkers)
			}, run: (*btModel).openUploadWorkers},
			{num: 17, label: "Reset All Settings", badge: func(*btModel) string { return stAmber.Render("[Caution]") },
				run: (*btModel).openResetAll},
			{num: 99, label: "Uninstall CloudVault", badge: func(*btModel) string { return stRed.Render("[Danger]") },
				run: (*btModel).openUninstall},
		},
	}
}

// themeSection is the menu for the Theme page.
func (m *btModel) themeSection() btSection {
	return btSection{
		title:    "Theme",
		badge:    stMuted.Render("[1 option]"),
		subtitle: "↑↓ move • ↵ open",
		items: []btItem{
			{num: 19, label: "Section Gap", badge: (*btModel).sectionGapBadge, run: (*btModel).openSectionGap},
		},
	}
}

// dashSections is all sections across the dashboard.
func (m *btModel) dashSections() []btSection {
	return []btSection{m.setupSection(), m.actionsSection(), m.settingsSection(), m.themeSection()}
}

// sectionGapBadge shows the configured horizontal padding between adjacent sections.
func (m *btModel) sectionGapBadge() string {
	gap := m.sectionGap()
	if gap == 1 {
		return stWhite.Render("[1 space]")
	}
	return stWhite.Render(fmt.Sprintf("[%d spaces]", gap))
}

// webBadge shows the shortcut, or why the web app cannot be opened.
func (m *btModel) webBadge() string {
	if !m.snap.CVOnline {
		return stMuted.Render("[server stopped]")
	}
	return stCyan.Render("[o]")
}

// stopBadge shows the shortcut, or that there is nothing to stop.
func (m *btModel) stopBadge() string {
	if !m.snap.CVOnline && !m.snap.Sys.Active {
		return stMuted.Render("[already stopped]")
	}
	return stAmber.Render("[x]")
}

// trashBadge is how long deleted files are kept.
func (m *btModel) trashBadge() string {
	return stWhite.Render(fmt.Sprintf("[%d days]", m.cfg.TrashTTLDays))
}

// hwAccelBadge shows the video transcoding mode and the short GPU/CPU name in green.
func (m *btModel) hwAccelBadge() string {
	mode := normalizeHardwareAccel(m.cfg.HardwareAccel)
	name := hardwareAccelShortName(mode)
	prefix := "Auto"
	if mode != "auto" {
		prefix = "Manual"
	}
	return stWhite.Render("["+prefix+" - ") + stGreen.Render(name) + stWhite.Render("]")
}

// junkBadge says whether desktop junk files are filtered.
func (m *btModel) junkBadge() string {
	if m.cfg.IgnoreOSJunk {
		return stGreen.Render("[ON]")
	}
	return stMuted.Render("[OFF]")
}

// debugBadge says whether verbose logging is on.
func (m *btModel) debugBadge() string {
	if m.cfg.Debug || IsVerboseDebug() {
		return stGreen.Render("[d · debug log ON]")
	}
	return stMuted.Render("[d · debug log OFF]")
}

// uploadWorkersBadge shows the parallel upload worker count and system CPU threads.
func (m *btModel) uploadWorkersBadge() string {
	threads := max(runtime.NumCPU(), 1)
	val := normalizeUploadWorkers(m.cfg.UploadWorkers)
	mode := config.NormalizeUploadWorkersMode(m.cfg.UploadWorkersMode)
	if mode == config.UploadWorkersModeAuto {
		return stWhite.Render("[Auto - ") + stGreen.Render(fmt.Sprintf("%d", val)) + stWhite.Render(fmt.Sprintf(" / %d threads]", threads))
	}
	return stWhite.Render(fmt.Sprintf("[%d / %d threads]", val, threads))
}

// --- the actions themselves ---

// openPasswordEdit asks for a new master password.
func (m *btModel) openPasswordEdit() tea.Cmd {
	return m.openEdit(&btEdit{
		key:    setPassword,
		title:  "Set Master Password",
		secret: true,
		help:   "The password for the web app (any length, not empty). The running server uses it after a restart ([8] Restart Server).",
	})
}

// openStorageEdit asks where the files should live.
func (m *btModel) openStorageEdit() tea.Cmd {
	return m.openEdit(&btEdit{
		key:     setStorage,
		title:   "Choose Storage Folder",
		current: m.cfg.StorageDir,
		help:    "Folder where CloudVault keeps the files, e.g. ~/VaultStorage. Existing files are not moved.",
	})
}

// startServer starts the service, or explains that it is already up.
func (m *btModel) startServer() tea.Cmd {
	if m.snap.CVOnline {
		m.setFlash("The server is already running. [8] restarts it, [9] stops it.", false, btFlashHint)
		return nil
	}
	return m.do(actStart, "", "Starting CloudVault…")
}

// toggleStartup turns start-at-boot on or off.
func (m *btModel) toggleStartup() tea.Cmd {
	return m.do(actStartup, "", "Changing start at boot…")
}

// openWeb opens the web app in the desktop browser.
func (m *btModel) openWeb() tea.Cmd {
	return m.do(actOpenWeb, "", "Opening the web app…")
}

// restartServer restarts the service.
func (m *btModel) restartServer() tea.Cmd {
	return m.do(actRestart, "", "Restarting CloudVault…")
}

// stopServer stops the service but leaves the dashboard open.
func (m *btModel) stopServer() tea.Cmd {
	return m.do(actStop, "", "Stopping CloudVault…")
}

// openTrashEdit asks how long deleted files are kept.
func (m *btModel) openTrashEdit() tea.Cmd {
	return m.openEdit(&btEdit{
		key:     setTrashTTL,
		title:   "Keep Deleted Files (days)",
		current: strconv.Itoa(m.cfg.TrashTTLDays),
		help:    "Deleted files stay in the trash this many days, then they are removed for good.",
	})
}

// followJournal hands the terminal to the live service log until the user
// quits it.
func (m *btModel) followJournal() tea.Cmd {
	if !m.snap.Sys.Active {
		m.setFlash("The service is not running, so it has no live log. [2] in Diagnostics shows the app's own log.", false, btFlashResult)
		return nil
	}
	return m.exec("journal", func() error {
		m.b.FollowJournal()
		return nil
	}, func(error) tea.Msg { return btJournalMsg{} })
}
