package addons

import (
	"github.com/CeeSmag/dashygotui"

	"cloudvault/internal/dashboard"
)

// [6] Away From Home: CloudVault's own Tailscale node.
var tailscaleSubpage = dashboard.Option{
	Label:  "Away From Home",
	Help:   "Remote access: reach your files over the internet, through Tailscale, a private network (VPN) between your own devices. Nobody else gets in.",
	Status: func(s dashboard.State) dashygotui.Status { return s.Step(s.Snap.Setup.Remote) },
}
