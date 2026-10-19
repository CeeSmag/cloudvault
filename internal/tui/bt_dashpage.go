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
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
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
	hints := []btHint{
		{key: "↑↓", label: "Move", style: stKey, prio: 60},
		{key: "↵", label: "Open", style: stKey, prio: 55},
		{key: "Tab", label: "Panel", style: stKey, prio: 35},
		{key: "d", label: "Diagnostics", style: stKey, prio: 40},
		{key: "o", label: "Web", style: stCyan, prio: 30},
		{key: "r", label: "Restart", style: stOrange, prio: 20},
		{key: "Ctrl+Q", label: "Stop & Exit", style: stRed, prio: 25},
		{key: "q", label: "Quit", style: stRed, prio: 1000},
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
	// the system, which is what uploads are held to.
	vault := stMuted.Render("measuring…")
	if s.Vault.Ready {
		free := max(s.Storage.FreeBytes-m.cfg.DiskReserveMB*1024*1024, 0)
		vault = usedFree(s.Vault.VaultBytes, free)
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

// dashScreen draws the whole dashboard.
func (m *btModel) dashScreen(cols, rows int) []string {
	body := rows - 2
	secs := m.dashSections()
	menuH := btMenuHeight(secs, cols, false)
	// One item per row reads better and never truncates a state badge, so
	// take it whenever the status panels can still be shown in full.
	if oneCol := btMenuHeight(secs, cols, true); body-oneCol >= btStatusPanelH {
		for i := range secs {
			secs[i].oneCol = true
		}
		menuH = oneCol
	}
	var lines []string

	switch btChooseLayout(cols, body) {
	case btLayoutWide:
		lw := (cols - 2) / 2
		rw := cols - 2 - lw
		spare := max(body-menuH-btStatusPanelH, 0)
		gr := btGraphRows(rw-4, spare)
		ph := btStatusPanelH + gr
		left := btPanel("CloudVault System", m.cvBadge(), "cloudvault.service", lw, ph, m.cvLines(lw-4, gr))
		right := btPanel("Tailscale Mesh & Proxy", m.tsBadge(), "wireguard mesh", rw, ph,
			m.tsLines(rw-4, gr))
		lines = btHJoin(2, left, right)
		lines = append(lines, m.menuBlock(cols, body-len(lines), secs)...)
	case btLayoutStacked:
		gr := btGraphRows(cols-4, max(body-menuH-2*btStatusPanelH, 0))
		cv := btPanel("CloudVault System", m.cvBadge(), "cloudvault.service", cols, btStatusPanelH, m.cvLines(cols-4, 0))
		ts := btPanel("Tailscale Mesh & Proxy", m.tsBadge(), "wireguard mesh", cols, btStatusPanelH+gr,
			m.tsLines(cols-4, gr))
		lines = btVStack(cv, ts)
		lines = append(lines, m.menuBlock(cols, body-len(lines), secs)...)
	default:
		sh := min(max(body-menuH, 3), len(m.summaryLines(cols-4))+2)
		lines = btPanel("CloudVault System", m.cvBadge(), "cloudvault.service", cols, sh, m.summaryLines(cols-4))
		lines = append(lines, m.menuBlock(cols, body-len(lines), secs)...)
	}

	out := append([]string{m.dashHeader(cols)}, btFrame(lines, cols, body)...)
	return append(out, m.dashFooter(cols))
}

// btMenuSplit reports whether the two action panels sit side by side under
// First-Time Setup. Narrower terminals stack all three panels instead.
func btMenuSplit(cols int) bool { return cols >= btWideCols }

// btMenuHeight is how many rows the menu panels need to show every item, with
// one item per row when oneCol is set.
func btMenuHeight(secs []btSection, cols int, oneCol bool) int {
	rows := func(sec btSection, w int) int {
		if oneCol {
			return len(sec.items) + 2
		}
		return btMenuRows(sec, w)
	}
	if !btMenuSplit(cols) {
		h := 0
		for _, sec := range secs {
			h += rows(sec, cols)
		}
		return h
	}
	lw := (cols - 2) / 2
	return rows(secs[0], cols) + max(rows(secs[1], lw), rows(secs[2], cols-2-lw))
}

// btShareRows divides h rows between menu blocks. The block the cursor is in
// keeps its rows; the others scroll, so moving the cursor never pushes it out
// of sight. No block gets fewer than three rows (two borders and one item).
func btShareRows(want []int, focus, h int) []int {
	total := 0
	for _, w := range want {
		total += w
	}
	if total <= h {
		return want
	}
	out := append([]int(nil), want...)
	others := len(want) - 1
	out[focus] = min(want[focus], h-3*others)
	left := h - out[focus]
	for i := range want {
		if i == focus {
			continue
		}
		others--
		out[i] = min(want[i], left-3*others)
		left -= out[i]
	}
	return out
}

// menuBlock draws the menu panels, sharing whatever height is left. When
// there is only room for one, it shows the one the cursor is in, so every
// item is still reachable by moving or by typing its number.
func (m *btModel) menuBlock(cols, h int, secs []btSection) []string {
	if h < 3 {
		return m.shortMenuNote(cols, h)
	}
	if h < 7 {
		idx := min(max(m.sect, 0), len(secs)-1)
		return m.btMenuPanel(secs[idx], idx, cols, h)
	}
	if !btMenuSplit(cols) {
		want := make([]int, len(secs))
		for i, sec := range secs {
			want[i] = btMenuRows(sec, cols)
		}
		heights := btShareRows(want, min(max(m.sect, 0), len(secs)-1), h)
		blocks := make([][]string, len(secs))
		for i, sec := range secs {
			blocks[i] = m.btMenuPanel(sec, i, cols, heights[i])
		}
		return btVStack(blocks...)
	}
	lw := (cols - 2) / 2
	rw := cols - 2 - lw
	pairH := max(btMenuRows(secs[1], lw), btMenuRows(secs[2], rw))
	heights := btShareRows([]int{btMenuRows(secs[0], cols), pairH}, min(m.sect, 1), h)
	setup := m.btMenuPanel(secs[0], 0, cols, heights[0])
	actions := m.btMenuPanel(secs[1], 1, lw, heights[1])
	settings := m.btMenuPanel(secs[2], 2, rw, heights[1])
	return btVStack(setup, btHJoin(2, actions, settings))
}

// shortMenuNote replaces the menus when there is no room for them at all.
func (m *btModel) shortMenuNote(cols, h int) []string {
	if h <= 0 {
		return nil
	}
	return btFrame([]string{stAmber.Render(btCenter("enlarge the window to see the menu", cols))}, cols, h)
}

// dashSections is the dashboard's menu: the setup steps, then the quick
// actions and the settings.
func (m *btModel) dashSections() []btSection {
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

	actions := btSection{
		title:    "Quick Actions",
		badge:    stMuted.Render("[6 tools]"),
		subtitle: "↵ open • Tab next panel",
		items: []btItem{
			{num: 7, label: "Open Web App", badge: (*btModel).webBadge, run: (*btModel).openWeb},
			{num: 8, label: "Restart Server", badge: func(*btModel) string { return stOrange.Render("[r]") },
				run: (*btModel).restartServer},
			{num: 9, label: "Stop Server", badge: (*btModel).stopBadge, run: (*btModel).stopServer},
			{num: 12, label: "Trash", badge: (*btModel).trashSizeBadge, run: (*btModel).openTrash},
			{num: 15, label: "Integrity Check", badge: (*btModel).scrubBadge, run: (*btModel).openScrub},
			{num: 16, label: "Diagnostics & Logs", badge: (*btModel).debugBadge,
				run: func(m *btModel) tea.Cmd { m.setView(btViewDiag); return nil }},
		},
	}
	settings := btSection{
		title:    "Settings",
		badge:    stMuted.Render("[6 options]"),
		subtitle: "↵ open • [99] uninstall",
		items: []btItem{
			{num: 10, label: "Max Upload Size", badge: (*btModel).uploadBadge, run: (*btModel).openMaxUploadEdit},
			{num: 11, label: "Keep Deleted Files", badge: (*btModel).trashBadge, run: (*btModel).openTrashEdit},
			{num: 13, label: "Video Transcoding", badge: (*btModel).hwAccelBadge, run: (*btModel).openHwAccel},
			{num: 14, label: "Junk File Filter", badge: (*btModel).junkBadge, run: (*btModel).openJunkFilter},
			{num: 17, label: "Reset All Settings", badge: func(*btModel) string { return stAmber.Render("[Caution]") },
				run: (*btModel).openResetAll},
			{num: 99, label: "Uninstall CloudVault", badge: func(*btModel) string { return stRed.Render("[Danger]") },
				run: (*btModel).openUninstall},
		},
	}
	return []btSection{setup, actions, settings}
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

// uploadBadge is the configured upload limit.
func (m *btModel) uploadBadge() string {
	cfg := m.cfg
	return stWhite.Render("[" + describeConfiguredUpload(&cfg) + "]")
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

// openMaxUploadEdit asks for the largest upload the server accepts.
func (m *btModel) openMaxUploadEdit() tea.Cmd {
	cfg := m.cfg
	help := "Largest single upload, in megabytes. 0 means no limit of its own."
	if cfg.DiskReserveMB > 0 {
		help += fmt.Sprintf(" Uploads always leave %s of free disk space.", describeMB(cfg.DiskReserveMB))
	}
	return m.openEdit(&btEdit{
		key:     setMaxUpload,
		title:   "Max Upload Size (MB)",
		current: strconv.FormatInt(cfg.MaxUploadMB, 10),
		help:    help,
		submit:  (*btModel).saveMaxUpload,
	})
}

// saveMaxUpload saves the limit and restarts the server, which is what makes
// the new limit take effect.
func (m *btModel) saveMaxUpload(value string) tea.Cmd {
	if value == "" || value == strconv.FormatInt(m.cfg.MaxUploadMB, 10) {
		m.closeModal()
		m.setFlash("Nothing was changed.", false, btFlashHint)
		return nil
	}
	m.edit.token = m.token + 1
	return m.set(setMaxUpload, value)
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
