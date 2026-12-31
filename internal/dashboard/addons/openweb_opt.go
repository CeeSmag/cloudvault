package addons

import (
	tea "charm.land/bubbletea/v2"

	"github.com/CeeSmag/dashygotui"

	"cloudvault/internal/dashboard"
)

// [7] Open Web App.
var openwebOpt = dashboard.Option{
	Label: "Open Web App",
	Status: func(s dashboard.State) dashygotui.Status {
		switch {
		case !s.Snap.Settings.Webapp:
			return dashygotui.Status{Tone: dashygotui.ToneMuted, Text: "disabled"}
		case !s.Snap.Service.Online:
			return dashygotui.Status{Tone: dashygotui.ToneMuted, Text: "server stopped"}
		}
		return dashygotui.Status{}
	},
	Run: func(c *dashboard.Ctx) tea.Cmd {
		return c.RunTask("open_web", "Opening the web app...", c.State().Service.OpenWeb)
	},
}
