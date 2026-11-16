package addons

import (
	"fmt"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/CeeSmag/dashygotui"
	"github.com/CeeSmag/dashygotui/chart"
	"github.com/CeeSmag/dashygotui/panel"
	"github.com/CeeSmag/dashygotui/text"

	"cloudvault/internal/dashboard"
)

// Disk I/O Activity: bytes and operations per second read from and written
// to the physical disks, with a mirrored live graph.
var diskioWidget = dashboard.Widget{
	Title:     "Disk I/O Activity",
	Subtitle:  "storage read & write throughput",
	MinHeight: 6,
	Badge: func(c *dashboard.Ctx) string {
		th, h := c.Theme(), c.State().Snap.Host
		switch {
		case !c.Ready():
			return th.Muted.Render(th.G.Bullet + " PROBING")
		case !h.DiskReady:
			return th.Muted.Render(th.G.Bullet + " UNAVAILABLE")
		case h.DiskReadRate > 1024 || h.DiskWriteRate > 1024:
			return th.Green.Render(th.G.Bullet + " ACTIVE")
		}
		return th.Muted.Render(th.G.Bullet + " IDLE")
	},
	Tick: func(c *dashboard.Ctx, _ time.Time) tea.Cmd {
		if h := c.State().Snap.Host; c.Ready() && h.DiskReady {
			diskioTraffic(c).Push(h.DiskReadRate, h.DiskWriteRate)
		}
		return nil
	},
	Render: func(c *dashboard.Ctx, size dashygotui.Size) []string {
		th, h := c.Theme(), c.State().Snap.Host
		if !h.DiskReady {
			return []string{
				panel.Row(th, "Status", th.Muted.Render("Linux /proc/diskstats required")),
				panel.Row(th, "Read", th.Muted.Render("0 B/s")),
				panel.Row(th, "Write", th.Muted.Render("0 B/s")),
			}
		}
		devs := "none"
		if len(h.DiskDevices) > 0 {
			devs = h.DiskDevices[0]
			if len(h.DiskDevices) > 1 {
				devs += fmt.Sprintf(" +%d more", len(h.DiskDevices)-1)
			}
		}
		rows := []string{
			panel.Row(th, "Read", fmt.Sprintf("%s %-10s %s", th.Green.Render(th.G.Up), text.Rate(h.DiskReadRate),
				th.Muted.Render(fmt.Sprintf("(%d IOPS)", h.DiskReadIOPS)))),
			panel.Row(th, "Write", fmt.Sprintf("%s %-10s %s", th.Cyan.Render(th.G.Down), text.Rate(h.DiskWriteRate),
				th.Muted.Render(fmt.Sprintf("(%d IOPS)", h.DiskWriteIOPS)))),
			panel.Row(th, "Disk", th.White.Render(devs)+" "+th.Muted.Render(fmt.Sprintf("(%d physical)", max(len(h.DiskDevices), 1)))),
		}
		if size.Rows-len(rows) < 2 || size.Cols < 10 {
			return rows
		}
		return append(rows, diskioTraffic(c).Render(th, size.Cols, size.Rows-len(rows))...)
	},
}

// diskioTraffic is the graph's history, kept per dashboard.
func diskioTraffic(c *dashboard.Ctx) *chart.DualStream {
	return dashygotui.LocalWith(c, "diskio.traffic", func() *chart.DualStream {
		return chart.NewDualStream("Read", "Write", chart.StreamOpts{Capacity: 240, Format: text.RateShort})
	})
}
