package addons

import (
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/CeeSmag/dashygotui"
	"github.com/CeeSmag/dashygotui/panel"
	"github.com/CeeSmag/dashygotui/text"

	"cloudvault/internal/dashboard"
)

// Network Monitor: the traffic with the devices on the tailnet.
var networkWidget = dashboard.Widget{
	Title: "Network Monitor", Subtitle: "Tailscale traffic", MinHeight: 6,
	Badge: func(c *dashboard.Ctx) string {
		return c.State().Busy(c, c.State().Snap.Tailscale.Service.RxRate+c.State().Snap.Tailscale.Service.TxRate)
	},
	Tick: func(c *dashboard.Ctx, _ time.Time) tea.Cmd {
		if ts := c.State().Snap.Tailscale.Service; ts.RatesReady {
			c.State().Graph(c, "Upload", "Download").Push(ts.TxRate, ts.RxRate)
		}
		return nil
	},
	Fields: func(c *dashboard.Ctx) []panel.Field {
		th, ts := c.Theme(), c.State().Snap.Tailscale.Service
		if !ts.RatesReady {
			return nil
		}
		return []panel.Field{{Label: "Traffic", Value: th.Cyan.Render(th.G.Down) + " " + text.Rate(ts.RxRate) + "   " + th.Green.Render(th.G.Up) + " " + text.Rate(ts.TxRate)}}
	},
	Render: func(c *dashboard.Ctx, size dashygotui.Size) []string {
		return c.State().Graph(c, "Upload", "Download").Render(c.Theme(), size.Cols, size.Rows)
	},
}
