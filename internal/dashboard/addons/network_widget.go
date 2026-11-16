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

// Network Monitor: received and sent bytes per second as a mirrored live
// graph, download above the axis and upload below.
var networkWidget = dashboard.Widget{
	Title:     "Network Monitor",
	Subtitle:  "traffic throughput",
	MinHeight: 6,
	Badge: func(c *dashboard.Ctx) string {
		th, h := c.Theme(), c.State().Snap.Host
		if h.RxRate+h.TxRate > 1024 {
			return th.Green.Render(th.G.Bullet + " ACTIVE")
		}
		return th.Muted.Render(th.G.Bullet + " IDLE")
	},
	Tick: func(c *dashboard.Ctx, _ time.Time) tea.Cmd {
		if h := c.State().Snap.Host; c.Ready() && h.RatesReady {
			networkTraffic(c).Push(h.RxRate, h.TxRate)
		}
		return nil
	},
	Render: func(c *dashboard.Ctx, size dashygotui.Size) []string {
		th, h := c.Theme(), c.State().Snap.Host
		rows := []string{panel.Row(th, "Traffic", th.Cyan.Render(th.G.Down)+" "+text.Rate(h.RxRate)+"   "+
			th.Green.Render(th.G.Up)+" "+text.Rate(h.TxRate))}
		if size.Rows-len(rows) < 2 {
			return rows
		}
		return append(rows, networkTraffic(c).Render(th, size.Cols, size.Rows-len(rows))...)
	},
}

// networkTraffic is the graph's history, kept per dashboard.
func networkTraffic(c *dashboard.Ctx) *chart.DualStream {
	return dashygotui.LocalWith(c, "network.traffic", func() *chart.DualStream {
		return chart.NewDualStream("Download", "Upload", chart.StreamOpts{Capacity: 240, Format: text.RateShort})
	})
}
