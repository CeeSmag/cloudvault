package addons

import (
	tea "charm.land/bubbletea/v2"

	"github.com/CeeSmag/dashygotui"

	"cloudvault/internal/dashboard"
)

// Remote Access: CloudVault's own Tailscale node.
var tailscalePowerSubopt = dashboard.Option{
	Label:  "Remote Access",
	Help:   "Switches the way in from outside on or off. At home and on this computer your cloud works either way.",
	Status: func(s dashboard.State) dashygotui.Status { return s.OnOff(s.Snap.Tailscale.Enabled, false) },
	Run: func(c *dashboard.Ctx) tea.Cmd {
		return c.RunTask("ts_power", "Switching remote access...", c.State().Tailscale.Toggle)
	},
}
