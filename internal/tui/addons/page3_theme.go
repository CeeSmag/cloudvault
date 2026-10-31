package addons

// [Page 3] Theme dashboard tab screen.
//
// Encapsulates Page 3 registration, layout mode, and section attachment.

import (
	"cloudvault/internal/tui"
)

func init() {
	RegisterAddonInstaller(func(m *tui.Model) {
		m.RegisterPage(tui.NewPage(
			tui.DashTheme,
			"Theme",
			"",
			"",
			tui.LayoutAuto,
			m.SectionsByID("theme"),
			nil,
			nil,
		).WithOrder(30))
	})
}
