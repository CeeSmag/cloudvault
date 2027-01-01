package addons

import (
	"context"

	"github.com/CeeSmag/dashygotui"
	"github.com/CeeSmag/dashygotui/stdaddons"

	"cloudvault/internal/dashboard"
)

// Tailscale Hostname: the name this node has on the tailnet, always
// cloudvault[-suffix] so VaultDrive finds it.
var tailscaleNameSubopt = stdaddons.Text[dashboard.State]{
	ID: "tailscale.name", Label: "Tailscale Hostname",
	Help:   "Hostname of this node in your tailnet and in its MagicDNS name. The prefix cloudvault is fixed: home becomes cloudvault-home, - resets it to cloudvault.",
	Status: func(s dashboard.State) dashygotui.Status { return dashygotui.Status{Text: s.Snap.Tailscale.Hostname} },
	Get:    func(s dashboard.State) string { return s.Snap.Tailscale.Hostname },
	Save: func(ctx context.Context, s dashboard.State, name string) (string, error) {
		return s.Tailscale.SetName(ctx, name)
	},
}
