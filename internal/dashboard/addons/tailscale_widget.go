package addons

import (
	"fmt"
	"strings"

	"github.com/CeeSmag/dashygotui"
	"github.com/CeeSmag/dashygotui/panel"

	"cloudvault/internal/dashboard"
)

// Tailscale status: the address CloudVault is reachable at, the peers and
// the HTTPS certificate.
var tailscaleWidget = dashboard.Widget{
	Title:     "Tailscale status",
	Subtitle:  "wireguard mesh",
	MinHeight: 5,
	Badge: func(c *dashboard.Ctx) string {
		th := c.Theme()
		if !c.Ready() {
			return th.Muted.Render(th.G.Bullet + " ...")
		}
		if c.State().Snap.Tailscale.Mesh.Connected {
			return th.Green.Render(th.G.Bullet + " CONNECTED")
		}
		return th.Red.Render(th.G.Bullet + " DISCONNECTED")
	},
	Render: func(c *dashboard.Ctx, _ dashygotui.Size) []string {
		th, m := c.Theme(), c.State().Snap.Tailscale.Mesh
		endpoint := th.Muted.Render("None (Tailscale disconnected)")
		switch {
		case m.ServeURL != "":
			endpoint = th.Cyan.Render(m.ServeURL)
		case tailscaleWidgetIsHostname(m.MagicDNS):
			endpoint = th.Muted.Render("https://" + m.MagicDNS + " (offline)")
		case m.MagicDNS != "":
			endpoint = th.Muted.Render(m.MagicDNS)
		}

		dot := " " + th.G.Dot + " "
		peers := th.Muted.Render("None detected")
		switch {
		case m.ActivePeersCount > 0:
			peers = th.Green.Render(fmt.Sprintf("%d connected", m.ActivePeersCount))
			if names := strings.Join(m.ActivePeersList, ", "); names != "" {
				peers += " (" + names + ")"
			}
			peers += dot + th.Muted.Render(fmt.Sprintf("%d on tailnet", m.PeersCount))
		case m.PeersCount > 0:
			online := fmt.Sprintf("%d online on tailnet", m.PeersCount)
			if names := strings.Join(m.PeersList, ", "); names != "" {
				online += ": " + names
			}
			peers = "0 connected" + dot + th.Muted.Render(online)
		}

		cert := th.Red.Render("Inactive " + th.G.Cross)
		if m.ServeActive {
			cert = "Active " + th.Muted.Render("(Let's Encrypt / MagicDNS)") + " " + th.Green.Render(th.G.Check)
		}
		return []string{
			panel.Row(th, "Endpoint", endpoint),
			panel.Row(th, "Peers", peers),
			panel.Row(th, "SSL Cert", cert),
		}
	},
}

// tailscaleWidgetIsHostname tells a DNS name from a status phrase.
func tailscaleWidgetIsHostname(s string) bool {
	return s != "" && strings.Contains(s, ".") && !strings.ContainsAny(s, " \t[]")
}
