package addons

import (
	tea "charm.land/bubbletea/v2"

	"github.com/CeeSmag/dashygotui"

	"cloudvault/internal/dashboard"
)

// Tailscale Node: CloudVault's own Tailscale node.
var tailscalePowerSubopt = dashboard.Option{
	Label:  "Tailscale Node",
	Help:   "Turns the built-in Tailscale node on or off. LAN and localhost access are not affected.",
	Status: func(s dashboard.State) dashygotui.Status { return s.OnOff(s.Snap.Tailscale.Enabled, false) },
	Run: func(c *dashboard.Ctx) tea.Cmd {
		return c.RunTask("ts_power", "Switching the Tailscale node...", c.State().Tailscale.Toggle)
	},
}
