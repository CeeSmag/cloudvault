package addons

import (
	"context"

	"github.com/CeeSmag/dashygotui"
	"github.com/CeeSmag/dashygotui/stdaddons"

	"cloudvault/internal/dashboard"
)

// Name of This Server: the name this server has on the tailnet, always
// cloudvault[-suffix] so VaultDrive finds it.
var tailscaleNameSubopt = stdaddons.Text[dashboard.State]{
	ID: "tailscale.name", Label: "Name of This Server",
	Help:   "The name your cloud has in Tailscale, and in its address. Change it when you have two of them. It always starts with cloudvault: typing home makes cloudvault-home, and - makes cloudvault again.",
	Status: func(s dashboard.State) dashygotui.Status { return dashygotui.Status{Text: s.Snap.Tailscale.Hostname} },
	Get:    func(s dashboard.State) string { return s.Snap.Tailscale.Hostname },
	Save: func(ctx context.Context, s dashboard.State, name string) (string, error) {
		return s.Tailscale.SetName(ctx, name)
	},
}
