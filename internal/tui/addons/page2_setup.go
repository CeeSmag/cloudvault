package addons

// [Page 2] First-Time Setup dashboard tab screen.
//
// Encapsulates Page 2 registration, layout mode, and section attachment.
// Tab badge is decoupled via WithBadgeKey("setup"), looked up dynamically
// from m.tabBadges.

import (
	"cloudvault/internal/tui"
)

func init() {
	RegisterAddonInstaller(func(m *tui.Model) {
		m.RegisterPage(tui.NewPage(
			tui.DashSetup,
			"First-Time Setup",
			"Setup",
			"",
			tui.LayoutAuto,
			m.SectionsByID("setup", "actions", "settings"),
			nil,
			nil,
		).WithOrder(20).WithBadgeKey("setup"))
	})
}
