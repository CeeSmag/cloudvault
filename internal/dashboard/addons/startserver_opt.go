package addons

import (
	tea "charm.land/bubbletea/v2"

	"github.com/CeeSmag/dashygotui/modal"

	"cloudvault/internal/dashboard"
)

// [3] Start the Server: repairs the installation and starts the service.
var startserverOpt = dashboard.Option{
	Label: "Start the Server",
	Badge: func(c *dashboard.Ctx) string { return c.State().StepBadge(c, c.State().Snap.Setup.Server) },
	Run: func(c *dashboard.Ctx) tea.Cmd {
		s := c.State()
		if s.Snap.Service.Online {
			c.Flash("CloudVault is already running. Use [8] Restart Server to restart it.")
			return nil
		}
		if gone := s.Snap.Service.StorageGone; gone != "" {
			c.OpenModal(&modal.Notice[dashboard.State]{Title: "Is the Disk Connected?", Lines: []string{gone}})
			return nil
		}
		return s.Privileged(c, "start", "Starting CloudVault...", s.Service.Start)
	},
}
