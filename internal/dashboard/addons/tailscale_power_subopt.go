package addons

import (
	tea "charm.land/bubbletea/v2"

	"cloudvault/internal/dashboard"
)

// Turn Tailscale On / Off: CloudVault's own Tailscale node.
var tailscalePowerSubopt = dashboard.Option{
	Label: "Turn Tailscale On / Off",
	Badge: func(c *dashboard.Ctx) string { return c.OnOff(c.State().Snap.Tailscale.Enabled) },
	Run: func(c *dashboard.Ctx) tea.Cmd {
		return c.RunTask("ts_power", "Switching Tailscale...", c.State().Tailscale.Toggle)
	},
}
