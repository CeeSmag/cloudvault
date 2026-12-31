package addons

import (
	"cloudvault/internal/dashboard"
)

// [6] Remote Access (Tailscale): the window for reaching CloudVault from
// anywhere through CloudVault's own Tailscale node.
var tailscaleSubpage = dashboard.Option{
	Label: "Remote Access (Tailscale)",
	Badge: func(c *dashboard.Ctx) string { return c.State().StepBadge(c, c.State().Snap.Setup.Remote) },
}

// tailscaleBadge is the window's badge: whether the node is connected.
func tailscaleBadge(c *dashboard.Ctx) string {
	th := c.Theme()
	if !c.Ready() {
		return th.Muted.Render(th.G.Bullet + " ...")
	}
	if c.State().Snap.Tailscale.Mesh.Connected {
		return th.Green.Render(th.G.Bullet + " CONNECTED")
	}
	return th.Red.Render(th.G.Bullet + " DISCONNECTED")
}
