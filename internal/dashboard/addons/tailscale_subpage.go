package addons

import (
	"github.com/CeeSmag/dashygotui"

	"cloudvault/internal/dashboard"
)

// [6] Remote Access (Tailscale): CloudVault's own Tailscale node.
var tailscaleSubpage = dashboard.Option{
	Label:  "Remote Access (Tailscale)",
	Status: func(s dashboard.State) dashygotui.Status { return s.Step(s.Snap.Setup.Remote) },
}
