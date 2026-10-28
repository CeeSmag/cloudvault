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
// dashPages returns the ordered list of pages on the main dashboard.
// When add-ons register pages via RegisterPage, those pages are returned;
// otherwise a default empty dashboard page is used.
func (m *btModel) dashPages() []btPage {
	if len(m.pages) > 0 {
		return m.pages
	}
	return []btPage{
		{
			id:     btDashMonitor,
			title:  "Dashboard",
			layout: LayoutAuto,
		},
	}
}

// section builds a section by its ID using registered section builders,
// appending dynamically registered add-ons and computing badges automatically.
func (m *btModel) section(id string) btSection {
	if fn := m.sectionBuilders[id]; fn != nil {
		sec := fn(m)
		sec.id = id
		if sec.render == nil {
			sec = m.withSectionAddons(sec)
			if sec.plural != "" {
				word := sec.plural
				if len(sec.items) == 1 && sec.singular != "" {
					word = sec.singular
				}
				sec.badge = btCount(len(sec.items), word)
			}
		}
		return sec
	}
	return m.buildMenuSection(id, id, "↑↓ move • ↵ open", "option", "options")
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
