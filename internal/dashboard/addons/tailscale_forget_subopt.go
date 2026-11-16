package addons

import (
	tea "charm.land/bubbletea/v2"

	"github.com/CeeSmag/dashygotui/modal"

	"cloudvault/internal/dashboard"
)

// Forget This Device: deletes the node's Tailscale identity, so it logs in
// fresh.
var tailscaleForgetSubopt = dashboard.Option{
	Label: "Forget This Device (log in fresh)",
	Modal: func(*dashboard.Ctx) dashboard.Modal {
		return &modal.Confirm[dashboard.State]{
			Title: "Forget This Device?",
			Lines: []string{
				"This deletes the Tailscale identity this server logged in with, so it",
				"has to log in again and may appear under a new name in your tailnet.",
				"",
				"VaultDrive clients lose remote access until the new login is done.",
			},
			Accept: "Forget it",
			OnAccept: func(c *dashboard.Ctx) tea.Cmd {
				return c.RunTask("ts_forget", "Resetting the node...", c.State().Tailscale.Forget)
			},
		}
	},
}
