package addons

import (
	"cmp"
	"fmt"
	"strings"

	"github.com/CeeSmag/dashygotui/panel"

	"cloudvault/internal/dashboard"
)

// Tailscale status: the address of CloudVault, the peers and the certificate.
var tailscaleWidget = dashboard.Widget{
	Title: "Tailscale status", Subtitle: "wireguard mesh",
	Badge: tailscaleBadge,
	Fields: func(c *dashboard.Ctx) []panel.Field {
		if !c.Ready() {
			return nil
		}
		th, m := c.Theme(), c.State().Snap.Tailscale.Mesh
		peers, cert := panel.Field{Label: "Peers", Value: "None detected"}, panel.Field{Label: "SSL Cert", Value: "Inactive"}
		if m.ActivePeersCount+m.PeersCount > 0 {
			peers.Value, peers.More, peers.Note = fmt.Sprintf("%d connected", m.ActivePeersCount), []string{fmt.Sprintf("%d on tailnet", m.PeersCount)}, strings.Join(m.ActivePeersList, ", ")
		}
		if m.ServeActive {
			cert.Value, cert.Note = th.Green.Render("Active "+th.G.Check), "(Let's Encrypt / MagicDNS)"
		}
		return []panel.Field{{Label: "Endpoint", Value: cmp.Or(m.ServeURL, m.MagicDNS, "None (Tailscale disconnected)")}, peers, cert}
	},
}
