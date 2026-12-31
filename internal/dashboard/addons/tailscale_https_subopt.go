package addons

import (
	tea "charm.land/bubbletea/v2"

	"github.com/CeeSmag/dashygotui"

	"cloudvault/internal/dashboard"
)

// Safe Address: HTTPS with automatic Let's Encrypt certificates,
// or plain HTTP on port 80.
var tailscaleHTTPSSubopt = dashboard.Option{
	Label:  "Safe Address (HTTPS)",
	Help:   "Gives your cloud an https address with a certificate, so that browsers show the lock and no warning. Leave it on.",
	Status: func(s dashboard.State) dashygotui.Status { return s.OnOff(s.Snap.Tailscale.HTTPS, false) },
	Run: func(c *dashboard.Ctx) tea.Cmd {
		return c.RunTask("ts_https", "Switching the address...", c.State().Tailscale.ToggleHTTPS)
	},
}
