package addons

import (
	"cmp"
	"fmt"
	"strings"

	"github.com/CeeSmag/dashygotui/panel"

	"cloudvault/internal/dashboard"
)

// Tailscale: the URL of the server, the peers and the certificate.
var tailscaleWidget = dashboard.Widget{
	Title: "Tailscale", Subtitle: "WireGuard VPN",
	Badge: tailscaleBadge,
	Fields: func(c *dashboard.Ctx) []panel.Field {
		if !c.Ready() {
			return nil
		}
		th, m := c.Theme(), c.State().Snap.Tailscale.Mesh
		peers, cert := panel.Field{Label: "Peers", Value: "none"}, panel.Field{Label: "HTTPS", Value: "off"}
		if m.ActivePeersCount+m.PeersCount > 0 {
			peers.Value, peers.More, peers.Note = fmt.Sprintf("%d connected", m.ActivePeersCount), []string{fmt.Sprintf("%d known", m.PeersCount)}, strings.Join(m.ActivePeersList, ", ")
		}
		if strings.HasPrefix(m.ServeURL, "https") {
			cert.Value, cert.Note = th.Green.Render("on "+th.G.Check), "(TLS certificate)"
		}
		return []panel.Field{{Label: "URL", Value: cmp.Or(m.ServeURL, "none")}, peers, cert}
	},
}
