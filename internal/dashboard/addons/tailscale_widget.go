package addons

import (
	"cmp"
	"fmt"
	"strings"

	"github.com/CeeSmag/dashygotui/panel"

	"cloudvault/internal/dashboard"
)

// Away From Home: the address of CloudVault, the devices and the certificate.
var tailscaleWidget = dashboard.Widget{
	Title: "Away From Home", Subtitle: "remote access",
	Badge: tailscaleBadge,
	Fields: func(c *dashboard.Ctx) []panel.Field {
		if !c.Ready() {
			return nil
		}
		th, m := c.Theme(), c.State().Snap.Tailscale.Mesh
		peers, cert := panel.Field{Label: "Devices", Value: "none found"}, panel.Field{Label: "HTTPS", Value: "off"}
		if m.ActivePeersCount+m.PeersCount > 0 {
			peers.Value, peers.More, peers.Note = fmt.Sprintf("%d connected", m.ActivePeersCount), []string{fmt.Sprintf("%d known", m.PeersCount)}, strings.Join(m.ActivePeersList, ", ")
		}
		if strings.HasPrefix(m.ServeURL, "https") {
			cert.Value, cert.Note = th.Green.Render("on "+th.G.Check), "with a certificate"
		}
		return []panel.Field{{Label: "Address", Value: cmp.Or(m.ServeURL, "none")}, peers, cert}
	},
}
