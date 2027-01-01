package addons

import (
	tea "charm.land/bubbletea/v2"

	"github.com/CeeSmag/dashygotui"

	"cloudvault/internal/dashboard"
)

// [7] Open Web App.
var openwebOpt = dashboard.Option{
	Label: "Open Web App",
	Help:  "Opens the web app in the default browser of this host. Log in with the master password.",
	Status: func(s dashboard.State) dashygotui.Status {
		switch {
		case !s.Snap.Settings.Webapp:
			return dashygotui.Status{Tone: dashygotui.ToneMuted, Text: "Web app disabled"}
		case !s.Snap.Service.Online:
			return dashygotui.Status{Tone: dashygotui.ToneMuted, Text: "Service stopped"}
		case s.Snap.Service.Web == "":
			return dashygotui.Status{Tone: dashygotui.ToneMuted, Text: "Web app not installed"}
		}
		return dashygotui.Status{}
	},
	Run: func(c *dashboard.Ctx) tea.Cmd {
		return c.RunTask("open_web", "Opening the web app...", c.State().Service.OpenWeb)
	},
}
