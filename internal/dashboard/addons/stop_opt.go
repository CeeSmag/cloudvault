package addons

import (
	tea "charm.land/bubbletea/v2"

	"github.com/CeeSmag/dashygotui/modal"

	"cloudvault/internal/dashboard"
)

// [9] Stop Server: stops the service, after asking, and leaves the dashboard
// open; start at boot is unchanged. Before the first look nobody knows whether
// it runs, so then it asks too.
var stopOpt = dashboard.Option{
	Label: "Stop Server",
	Badge: func(c *dashboard.Ctx) string {
		if c.Ready() && !c.State().Snap.Service.Online {
			return c.Theme().Muted.Render("[already stopped]")
		}
		return ""
	},
	Modal: func(c *dashboard.Ctx) dashboard.Modal {
		if svc := c.State().Snap.Service; c.Ready() && !svc.Online && !svc.Unit.Active {
			c.Flash("CloudVault is stopped already. Start it with [3] Start the Server.")
			return nil // nothing to ask
		}
		return &modal.Confirm[dashboard.State]{
			Title: "Stop CloudVault?",
			Lines: []string{
				"This stops the CloudVault service for everybody. Your files are untouched.",
				"",
				"- The web app stops working on every device.",
				"- VaultDrive disconnects and uploads in progress fail.",
				"- Remote access over Tailscale stops.",
				"",
				"The dashboard stays open, and start at boot stays as it is set. To start CloudVault again, use [3] Start the Server.",
			},
			Accept: "Stop",
			OnAccept: func(c *dashboard.Ctx) tea.Cmd {
				s := c.State()
				return s.Privileged(c, "stop", "Stopping CloudVault...", s.Service.Stop)
			},
			OnCancel: func(c *dashboard.Ctx) tea.Cmd { c.Flash("Cancelled. CloudVault keeps running."); return nil },
		}
	},
}
