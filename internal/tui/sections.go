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

// section builds a section by its ID using registered section builders,
// built-in menu section definitions, or dynamic option add-ons.
func (m *btModel) section(id string) btSection {
	switch id {
	case "setup":
		return m.setupSection()
	case "actions":
		return m.actionsSection()
	case "settings":
		return m.settingsSection()
	case "theme":
		return m.themeSection()
	default:
		if fn := m.sectionBuilders[id]; fn != nil {
			return fn(m)
		}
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

// tsBadge is the mesh's state.
func (m *btModel) tsBadge() string {
	if m.snap.TS.Connected {
		return stGreen.Render("● CONNECTED")
	}
	return stRed.Render("● DISCONNECTED")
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
