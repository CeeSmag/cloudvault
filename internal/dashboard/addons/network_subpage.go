package addons

import (
	"github.com/CeeSmag/dashygotui"

	"cloudvault/internal/dashboard"
)

// [5] LAN Access: the listen address and the ufw firewall.
var networkSubpage = dashboard.Option{
	Label:  "LAN Access",
	Help:   "Listen address and firewall rule for clients in your local network (LAN). Does not expose the server to the internet.",
	Status: func(s dashboard.State) dashygotui.Status { return s.Step(s.Snap.Setup.Network) },
}
