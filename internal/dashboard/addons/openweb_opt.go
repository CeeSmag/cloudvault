package addons

import (
	tea "charm.land/bubbletea/v2"

	"cloudvault/internal/dashboard"
)

// [7] Open Web App: opens the web app in the desktop's browser.
var openwebOpt = dashboard.Option{
	Label: "Open Web App",
	Badge: func(c *dashboard.Ctx) string {
		th, s := c.Theme(), c.State().Snap
		switch {
		case !s.Settings.Webapp:
			return th.Muted.Render("[disabled]")
		case !s.Service.Online:
			return th.Muted.Render("[server stopped]")
		}
		return ""
	},
	Run: func(c *dashboard.Ctx) tea.Cmd {
		return c.RunTask("open_web", "Opening the web app...", c.State().Service.OpenWeb)
	},
}
