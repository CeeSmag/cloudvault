package addons

import (
	"cloudvault/internal/dashboard"
)

// [5] Local Network Access: the window for reaching CloudVault from other
// devices at home (the listen address and the ufw firewall).
var networkSubpage = dashboard.Option{
	Label: "Local Network Access",
	Badge: func(c *dashboard.Ctx) string {
		th, st := c.Theme(), c.State().Snap.Setup.Network
		switch {
		case st.IsDone():
			return th.Green.Render("[" + th.G.Check + " " + st.Detail + "]")
		case st.IsWrong():
			return th.Amber.Render("[! " + st.Detail + "]")
		case st.IsOptional():
			return th.Muted.Render("[- " + st.Detail + "]")
		}
		return th.Red.Render("[" + th.G.Cross + " " + st.Detail + "]")
	},
}

// networkBadge is the window's badge: what the firewall does to the port.
func networkBadge(c *dashboard.Ctx) string {
	th, fw := c.Theme(), c.State().Snap.Service.Firewall
	switch {
	case !fw.Installed:
		return th.Muted.Render(th.G.Bullet + " no ufw")
	case !fw.Enabled:
		return th.Amber.Render(th.G.Bullet + " ufw off")
	case len(fw.Allowed) == 0:
		return th.Red.Render(th.G.Bullet + " BLOCKED")
	}
	return th.Green.Render(th.G.Bullet + " ALLOWED")
}
