package addons

import (
	tea "charm.land/bubbletea/v2"

	"cloudvault/internal/dashboard"
)

// [3] Start the Server: repairs the installation and starts the service.
var startserverOpt = dashboard.Option{
	Label: "Start the Server",
	Badge: func(c *dashboard.Ctx) string {
		th, st := c.Theme(), c.State().Snap.Setup.Server
		switch {
		case st.IsDone():
			return th.Green.Render("[" + th.G.Check + " " + st.Detail + "]")
		case st.IsWrong():
			return th.Amber.Render("[! " + st.Detail + "]")
		}
		return th.Red.Render("[" + th.G.Cross + " " + st.Detail + "]")
	},
	Run: func(c *dashboard.Ctx) tea.Cmd {
		s := c.State()
		if s.Snap.Service.Online {
			c.Flash("CloudVault is already running. Use [8] Restart Server to restart it.")
			return nil
		}
		return s.Privileged(c, "start", "Starting CloudVault...", s.Service.Start)
	},
}
