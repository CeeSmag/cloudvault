package addons

import (
	tea "charm.land/bubbletea/v2"

	"github.com/CeeSmag/dashygotui"

	"cloudvault/internal/dashboard"
)

// HTTPS (TLS Certificate): HTTPS with automatic Let's Encrypt certificates,
// or plain HTTP on port 80.
var tailscaleHTTPSSubopt = dashboard.Option{
	Label:  "HTTPS (TLS Certificate)",
	Help:   "Serves the Tailscale URL over HTTPS with a TLS certificate from Tailscale (Let's Encrypt). Recommended: on.",
	Status: func(s dashboard.State) dashygotui.Status { return s.OnOff(s.Snap.Tailscale.HTTPS, false) },
	Run: func(c *dashboard.Ctx) tea.Cmd {
		return c.RunTask("ts_https", "Switching HTTPS...", c.State().Tailscale.ToggleHTTPS)
	},
}
