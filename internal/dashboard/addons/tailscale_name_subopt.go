package addons

import (
	"context"

	"github.com/CeeSmag/dashygotui/stdaddons"

	"cloudvault/internal/dashboard"
)

// Device Name: the name this server has on the tailnet, always
// cloudvault[-suffix] so VaultDrive finds it.
var tailscaleNameSubopt = stdaddons.Text[dashboard.State]{
	ID: "tailscale.name", Label: "Device Name",
	Help: "The name this server has on your tailnet. It always starts with cloudvault, so typing a word makes cloudvault-<word>; - resets it to cloudvault.",
	Get:  func(s dashboard.State) string { return s.Snap.Tailscale.Hostname },
	Save: func(ctx context.Context, s dashboard.State, name string) (string, error) {
		return s.Tailscale.SetName(ctx, name)
	},
}
