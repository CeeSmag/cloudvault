package addons

import (
	"github.com/CeeSmag/dashygotui"

	"cloudvault/internal/dashboard"
)

// [6] Tailscale: CloudVault's own Tailscale node.
var tailscaleSubpage = dashboard.Option{
	Label:  "Tailscale",
	Help:   "Remote access through Tailscale, a WireGuard-based VPN. Only devices in your tailnet can connect.",
	Status: func(s dashboard.State) dashygotui.Status { return s.Step(s.Snap.Setup.Remote) },
}
