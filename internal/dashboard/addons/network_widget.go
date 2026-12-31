package addons

import (
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/CeeSmag/dashygotui"
	"github.com/CeeSmag/dashygotui/chart"
	"github.com/CeeSmag/dashygotui/panel"
	"github.com/CeeSmag/dashygotui/text"

	"cloudvault/internal/dashboard"
)

// Network Monitor: Tailscale peer traffic as a mirrored live graph,
// upload above the axis and download below, as the arrows say.
var networkWidget = dashboard.Widget{
	Title:     "Network Monitor",
	Subtitle:  "Tailscale traffic",
	MinHeight: 6,
	Badge: func(c *dashboard.Ctx) string {
		th, ts := c.Theme(), c.State().Snap.Tailscale.Service
		if ts.RxRate+ts.TxRate > 1024 {
			return th.Green.Render(th.G.Bullet + " ACTIVE")
		}
		return th.Muted.Render(th.G.Bullet + " IDLE")
	},
	Tick: func(c *dashboard.Ctx, _ time.Time) tea.Cmd {
		if ts := c.State().Snap.Tailscale.Service; c.Ready() && ts.RatesReady {
			networkTraffic(c).Push(ts.TxRate, ts.RxRate)
		}
		return nil
	},
	Render: func(c *dashboard.Ctx, size dashygotui.Size) []string {
		th, ts := c.Theme(), c.State().Snap.Tailscale.Service
		rows := []string{panel.Row(th, "Traffic", th.Cyan.Render(th.G.Down)+" "+text.Rate(ts.RxRate)+"   "+
			th.Green.Render(th.G.Up)+" "+text.Rate(ts.TxRate))}
		if size.Rows-len(rows) < 2 {
			return rows
		}
		return append(rows, networkTraffic(c).Render(th, size.Cols, size.Rows-len(rows))...)
	},
}

// networkTraffic is the graph's history, kept per dashboard.
func networkTraffic(c *dashboard.Ctx) *chart.DualStream {
	return dashygotui.LocalWith(c, "network.traffic", func() *chart.DualStream {
		return chart.NewDualStream("Upload", "Download", chart.StreamOpts{Capacity: 240, Format: text.RateShort})
	})
}
