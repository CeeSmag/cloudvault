package addons

import (
	tea "charm.land/bubbletea/v2"

	"github.com/CeeSmag/dashygotui"

	"cloudvault/internal/dashboard"
)

// [7] Open in the Browser.
var openwebOpt = dashboard.Option{
	Label: "Open in the Browser",
	Help:  "Shows your files in the web browser of this computer (the web app). You log in with the master password.",
	Status: func(s dashboard.State) dashygotui.Status {
		switch {
		case !s.Snap.Settings.Webapp:
			return dashygotui.Status{Tone: dashygotui.ToneMuted, Text: "Browsers are off"}
		case !s.Snap.Service.Online:
			return dashygotui.Status{Tone: dashygotui.ToneMuted, Text: "Stopped"}
		case s.Snap.Service.Web == "":
			return dashygotui.Status{Tone: dashygotui.ToneMuted, Text: "Web app not installed"}
		}
		return dashygotui.Status{}
	},
	Run: func(c *dashboard.Ctx) tea.Cmd {
		return c.RunTask("open_web", "Opening the browser...", c.State().Service.OpenWeb)
	},
}
