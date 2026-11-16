package addons

import (
	tea "charm.land/bubbletea/v2"

	"cloudvault/internal/dashboard"
)

// HTTPS Certificate On / Off: HTTPS with automatic Let's Encrypt certificates,
// or plain HTTP on port 80.
var tailscaleHTTPSSubopt = dashboard.Option{
	Label: "HTTPS Certificate On / Off",
	Badge: func(c *dashboard.Ctx) string { return c.OnOff(c.State().Snap.Tailscale.HTTPS) },
	Run: func(c *dashboard.Ctx) tea.Cmd {
		return c.RunTask("ts_https", "Switching HTTPS...", c.State().Tailscale.ToggleHTTPS)
	},
}
