package addons

import (
	"cloudvault/internal/dashboard"
)

// [5] Local Network Access: the window for reaching CloudVault from other
// devices at home (the listen address and the ufw firewall).
var networkSubpage = dashboard.Option{
	Label: "Local Network Access",
	Badge: func(c *dashboard.Ctx) string { return c.State().StepBadge(c, c.State().Snap.Setup.Network) },
}

// networkBadge is the window's badge: what the firewall does to the port.
func networkBadge(c *dashboard.Ctx) string {
	th, fw := c.Theme(), c.State().Snap.Service.Firewall
	switch {
	case fw.Unknown():
		return th.Muted.Render(th.G.Bullet + " NOT CHECKED")
	case !fw.Installed:
		return th.Muted.Render(th.G.Bullet + " no ufw")
	case !fw.Enabled:
		return th.Amber.Render(th.G.Bullet + " ufw off")
	case fw.Blocked():
		return th.Red.Render(th.G.Bullet + " BLOCKED")
	case fw.OtherNetwork:
		return th.Amber.Render(th.G.Bullet + " OTHER NETWORK")
	}
	return th.Green.Render(th.G.Bullet + " ALLOWED")
}
