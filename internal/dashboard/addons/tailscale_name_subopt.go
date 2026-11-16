package addons

import (
	"github.com/CeeSmag/dashygotui/modal"

	"cloudvault/internal/dashboard"
)

// Device Name: the name this server has on the tailnet, always
// cloudvault[-suffix] so VaultDrive finds it.
var tailscaleNameSubopt = dashboard.Option{
	Label: "Device Name",
	Badge: func(c *dashboard.Ctx) string { return c.Badge(c.State().Snap.Tailscale.Hostname) },
	Modal: func(c *dashboard.Ctx) dashboard.Modal {
		return &modal.Edit[dashboard.State]{
			Title:   "Device Name",
			Current: c.State().Snap.Tailscale.Hostname,
			Help:    "The name this server has on your tailnet. It always starts with cloudvault, so typing a word makes cloudvault-<word>. Blank keeps the current name; - resets it to cloudvault.",
			Pending: "Saving the device name...",
			Save:    c.State().Tailscale.SetName,
		}
	},
}
