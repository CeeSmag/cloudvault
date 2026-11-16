package addons

import (
	tea "charm.land/bubbletea/v2"

	"cloudvault/internal/dashboard"
)

// [4] Start Automatically at Boot: turns the service's start at boot on or off.
var bootOpt = dashboard.Option{
	Label: "Start Automatically at Boot",
	Badge: func(c *dashboard.Ctx) string {
		th, st := c.Theme(), c.State().Snap.Setup.Boot
		if st.IsDone() {
			return th.Green.Render("[" + th.G.Check + " " + st.Detail + "]")
		}
		return th.Red.Render("[" + th.G.Cross + " " + st.Detail + "]")
	},
	Run: func(c *dashboard.Ctx) tea.Cmd {
		s := c.State()
		pending := "Turning on start at boot..."
		if s.Snap.Service.Unit.Enabled {
			pending = "Turning off start at boot..."
		}
		return s.Privileged(c, "boot", pending, s.Service.ToggleBoot)
	},
}
