package addons

import (
	"github.com/CeeSmag/dashygotui"

	"cloudvault/internal/dashboard"
)

// [5] At Home: the listen address and the ufw firewall.
var networkSubpage = dashboard.Option{
	Label:  "At Home",
	Help:   "Lets phones and computers in your home network (WiFi or cable) open your cloud, and opens the firewall for them. Nobody from outside gets in with this.",
	Status: func(s dashboard.State) dashygotui.Status { return s.Step(s.Snap.Setup.Network) },
}
