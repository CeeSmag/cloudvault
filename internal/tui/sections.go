package tui

// Declarative registry of dashboard pages and their sections.
//
// Adding a new page to the dashboard only requires adding a btPage entry to
// dashPages(). Adding a new section to a page only requires returning it in
// that page's sections slice (1, 2, 3, or 4 sections) and picking the desired
// SectionLayoutMode (LayoutColumns, LayoutRows, Layout1Top2Bottom,
// Layout2Top1Bottom, LayoutGrid2x2, or LayoutAuto).
//
// Concrete options for each section are supplied by the add-ons package via
// RegisterSectionBuilder and RegisterAddon, keeping the engine independent of
// individual add-on implementations.

import (
	"fmt"
	"strconv"
	"strings"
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

// dashPages returns the ordered list of pages on the main dashboard.
// When add-ons register pages via RegisterPage, those pages are returned;
// otherwise the default 3-page layout is used.
// Footer hints and Tab page numbers are generated automatically from each
// page's position and interactive sections unless a custom hints callback is
// explicitly provided.
func (m *btModel) dashPages() []btPage {
	if len(m.pages) > 0 {
		return m.pages
	}
	return []btPage{
		{
			id:       btDashMonitor,
			title:    "Monitor",
			layout:   LayoutColumns,
			sections: m.sectionsByID("cv_system", "ts_mesh"),
			fallback: func(m *btModel, cols, body int) []string {
				sh := min(body, len(m.summaryLines(cols-4))+2)
				return btPanel("CloudVault System", m.cvBadge(), "cloudvault.service", cols, sh, m.summaryLines(cols-4))
			},
		},
		{
			id:         btDashSetup,
			title:      "First-Time Setup",
			shortTitle: "Setup",
			layout:     LayoutAuto,
			tabBadge: func(m *btModel) string {
				if fn := m.tabBadges["setup"]; fn != nil {
					return fn(m)
				}
				return ""
			},
			sections: m.sectionsByID("setup", "actions", "settings"),
		},
		{
			id:       btDashTheme,
			title:    "Theme",
			layout:   LayoutAuto,
			sections: m.sectionsByID("theme"),
		},
	}
}

// section builds a section by its ID ("cv_system", "ts_mesh", "setup",
// "actions", "settings", "theme", or any custom registered section ID).
func (m *btModel) section(id string) btSection {
	switch id {
	case "cv_system":
		if fn := m.sectionBuilders[id]; fn != nil {
			return fn(m)
		}
		return m.cvSystemSection()
	case "ts_mesh":
		if fn := m.sectionBuilders[id]; fn != nil {
			return fn(m)
		}
		return m.tsMeshSection()
	case "setup":
		return m.setupSection()
	case "actions":
		return m.actionsSection()
	case "settings":
		return m.settingsSection()
	case "theme":
		return m.themeSection()
	default:
		return m.buildMenuSection(id, id, "↑↓ move • ↵ open", "option", "options")
	}
}

// sectionsByID returns a page sections callback that builds the listed section IDs in order.
func (m *btModel) sectionsByID(ids ...string) func(*btModel) []btSection {
	return func(m *btModel) []btSection {
		out := make([]btSection, 0, len(ids))
		for _, id := range ids {
			out = append(out, m.section(id))
		}
		return out
	}
}

// currentDashPage returns the active btPage definition.
func (m *btModel) currentDashPage() btPage {
	pages := m.dashPages()
	for _, p := range pages {
		if p.id == m.dashPage {
			return p
		}
	}
	return pages[0]
}

// dashSections returns all interactive sections across every dashboard page.
func (m *btModel) dashSections() []btSection {
	var out []btSection
	for _, p := range m.dashPages() {
		out = append(out, m.interactiveSections(m.pageSections(p))...)
	}
	return out
}

// buildMenuSection builds a menu section using its registered section builder
// (if any) and appends any dynamically registered add-ons for its ID.
func (m *btModel) buildMenuSection(id, title, subtitle, singular, plural string) btSection {
	var sec btSection
	if fn := m.sectionBuilders[id]; fn != nil {
		sec = fn(m)
		sec.id = id
		sec = m.withSectionAddons(sec)
	} else {
		sec = m.withSectionAddons(btSection{
			id:       id,
			title:    title,
			subtitle: subtitle,
			oneCol:   true,
		})
	}
	if singular != "" {
		word := plural
		if len(sec.items) == 1 {
			word = singular
		}
		sec.badge = btCount(len(sec.items), word)
	}
	return sec
}

// --- Section builders for Page 1: Monitor ---

// cvSystemSection is the CloudVault System telemetry section on Page 1.
func (m *btModel) cvSystemSection() btSection {
	return btSection{
		id:       "cv_system",
		title:    "CloudVault System",
		badge:    m.cvBadge(),
		subtitle: "cloudvault.service",
		minH:     btStatusPanelH,
		render: func(m *btModel, innerW, innerH int) []string {
			extra := max(innerH+2-btStatusPanelH, 0)
			return m.cvLines(innerW, extra)
		},
	}
}

// tsMeshSection is the Tailscale Mesh & Proxy telemetry section on Page 1.
func (m *btModel) tsMeshSection() btSection {
	return btSection{
		id:       "ts_mesh",
		title:    "Tailscale Mesh & Proxy",
		badge:    m.tsBadge(),
		subtitle: "wireguard mesh",
		minH:     btStatusPanelH,
		render: func(m *btModel, innerW, innerH int) []string {
			gr := btGraphRows(innerW, max(innerH+2-btStatusPanelH, 0))
			return m.tsLines(innerW, gr)
		},
	}
}

// --- Section builders for Page 2 and Page 3 ---

// setupSection is the menu section for First-Time Setup (Page 2, top).
func (m *btModel) setupSection() btSection {
	return m.buildMenuSection("setup", "First-Time Setup", "steps in order • ↑↓ move • ↵ open", "", "")
}

// actionsSection is the menu section for Quick Actions (Page 2, bottom-left).
func (m *btModel) actionsSection() btSection {
	return m.buildMenuSection("actions", "Quick Actions", "↵ open • ←→ switch panel", "tool", "tools")
}

// settingsSection is the menu section for Settings (Page 2, bottom-right).
func (m *btModel) settingsSection() btSection {
	return m.buildMenuSection("settings", "Settings", "↵ open • ←→ switch panel • [99] uninstall", "option", "options")
}

// themeSection is the menu section for Theme (Page 3).
func (m *btModel) themeSection() btSection {
	return m.buildMenuSection("theme", "Theme", "↑↓ move • ↵ open", "option", "options")
}

// --- Monitor Telemetry Rows ---

// storageUsed is what the storage folder holds (files and trash), -1 while
// the first walk is still running.
func (m *btModel) storageUsed() int64 {
	if !m.snap.Vault.Ready {
		return -1
	}
	return m.snap.Vault.VaultBytes + m.snap.Vault.TrashBytes
}

// storageRoom is how much more CloudVault may store: the free disk space
// above the reserve, or less when the storage limit is closer.
func (m *btModel) storageRoom() int64 {
	room := m.snap.Storage.FreeBytes - m.cfg.DiskReserveMB<<20
	if m.cfg.StorageLimitMB > 0 {
		if used := m.storageUsed(); used >= 0 {
			room = min(room, m.cfg.StorageLimitMB<<20-used)
		}
	}
	return max(room, 0)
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
