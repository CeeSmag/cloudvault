package addons

import (
	"cmp"
	"context"

	tea "charm.land/bubbletea/v2"

	"github.com/CeeSmag/dashygotui"
	"github.com/CeeSmag/dashygotui/modal"
	"github.com/CeeSmag/dashygotui/stdaddons"

	"cloudvault/internal/dashboard"
)

// Listen Address.
var networkListenSubopt = stdaddons.Pick[dashboard.State]{
	ID: "network.listen", Label: "Listen Address",
	Help: "IP address and port the HTTP server binds to. Does not affect Tailscale.",
	Rows: func(c *dashboard.Ctx) []modal.Item {
		port := ":" + cmp.Or(c.State().Snap.Service.Port, "8080") // one that cannot be read has none
		return []modal.Item{
			{Label: "All interfaces, 0.0.0.0 (recommended)", Value: "0.0.0.0" + port, Detail: "Reachable from the LAN"},
			{Label: "Localhost, 127.0.0.1", Value: "127.0.0.1" + port, Detail: "Not reachable from the LAN"},
		}
	},
	Own: modal.Item{Label: "Custom address:port...", Detail: "Example: 0.0.0.0:8090 if port 8080 is in use"},
	Status: func(s dashboard.State) dashygotui.Status {
		return s.Applied(s.Snap.Service.Listen, s.Snap.Service.Pending.Listen)
	},
	Get: func(s dashboard.State) string { return s.Snap.Service.Listen },
	Save: func(ctx context.Context, s dashboard.State, address string) (string, error) {
		return s.Service.SetListen(ctx, address)
	},
	OnChange: func(c *dashboard.Ctx, _ string) tea.Cmd { return c.State().RestartNow(c, "network.listen") },
}
