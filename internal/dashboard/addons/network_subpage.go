package addons

import (
	"github.com/CeeSmag/dashygotui"

	"cloudvault/internal/dashboard"
)

// [5] Local Network Access: the listen address and the ufw firewall.
var networkSubpage = dashboard.Option{
	Label:  "Local Network Access",
	Status: func(s dashboard.State) dashygotui.Status { return s.Step(s.Snap.Setup.Network) },
}
