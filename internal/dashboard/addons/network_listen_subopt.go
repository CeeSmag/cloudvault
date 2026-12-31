package addons

import (
	"github.com/CeeSmag/dashygotui/modal"

	"cloudvault/internal/dashboard"
)

// Who Can Connect: the listen address, this computer only or the local
// network.
var networkListenSubopt = dashboard.Option{
	Label: "Who Can Connect (listen address)",
	Badge: func(c *dashboard.Ctx) string {
		svc := c.State().Snap.Service
		badge := c.Badge(svc.Listen)
		if svc.Pending.Listen {
			badge += " " + c.Theme().Amber.Render("[not applied]")
		}
		return badge
	},
	Modal: func(c *dashboard.Ctx) dashboard.Modal {
		return &modal.Edit[dashboard.State]{
			Title:   "Who Can Connect (listen address)",
			Current: c.State().Snap.Service.Listen,
			Help:    "0.0.0.0:8080 = reachable from your local network (the default); 127.0.0.1:8080 = only from this computer. Restart the service ([8]) to use it.",
			Pending: "Saving the listen address...",
			Save:    c.State().Service.SetListen,
		}
	},
}
