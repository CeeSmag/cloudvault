package addons

import (
	"fmt"

	"github.com/CeeSmag/dashygotui"
	"github.com/CeeSmag/dashygotui/chart"
	"github.com/CeeSmag/dashygotui/panel"
	"github.com/CeeSmag/dashygotui/text"

	"cloudvault/internal/dashboard"
)

// monitorFallback is the Monitor tab on a terminal too small for its four
// panels: the essentials of the machine and the service, one line each.
func monitorFallback(c *dashboard.Ctx, size dashygotui.Size) []string {
	th, s := c.Theme(), c.State().Snap
	h, svc := s.Host, s.Service
	mw := chart.MeterWidth(size.Cols)
	state := th.Red.Render(th.G.Bullet + " OFFLINE")
	if !c.Ready() {
		state = th.Muted.Render("...")
	} else if svc.Online {
		state = th.Green.Render(th.G.Bullet+" ONLINE") + th.Muted.Render(" on "+svc.Listen)
	}
	mesh := th.Muted.Render("disconnected")
	if s.Tailscale.Mesh.Connected {
		mesh = th.Green.Render("connected")
	}
	ts := s.Tailscale.Service
	rows := []string{
		panel.Row(th, "Service", state),
		panel.Row(th, "CPU", fmt.Sprintf("%s  %5.1f%%", chart.Meter(th, h.CPUPct, mw), h.CPUPct)),
		panel.Row(th, "RAM", fmt.Sprintf("%s  %5.1f%%", chart.Meter(th, h.MemPct, mw), h.MemPct)),
		panel.Row(th, "Disk", fmt.Sprintf("%s  %5.1f%%", chart.Meter(th, s.Settings.Disk.Pct, mw), s.Settings.Disk.Pct)),
		panel.Row(th, "Net", fmt.Sprintf("%s %s   %s %s", th.Green.Render(th.G.Up), text.Rate(ts.TxRate), th.Cyan.Render(th.G.Down), text.Rate(ts.RxRate))),
		panel.Row(th, "Tailscale", mesh),
	}
	return rows[:min(len(rows), max(size.Rows, 0))]
}
