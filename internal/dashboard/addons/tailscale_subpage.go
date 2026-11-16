package addons

import (
	"cloudvault/internal/dashboard"
)

// [6] Remote Access (Tailscale): the window for reaching CloudVault from
// anywhere through CloudVault's own Tailscale node.
var tailscaleSubpage = dashboard.Option{
	Label: "Remote Access (Tailscale)",
	Badge: func(c *dashboard.Ctx) string {
		th, st := c.Theme(), c.State().Snap.Setup.Remote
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

// tailscaleBadge is the window's badge: whether the node is connected.
func tailscaleBadge(c *dashboard.Ctx) string {
	th := c.Theme()
	if c.State().Snap.Tailscale.Mesh.Connected {
		return th.Green.Render(th.G.Bullet + " CONNECTED")
	}
	return th.Red.Render(th.G.Bullet + " DISCONNECTED")
}
