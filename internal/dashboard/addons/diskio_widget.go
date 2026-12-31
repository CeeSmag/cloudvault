package addons

import (
	"fmt"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/CeeSmag/dashygotui"
	"github.com/CeeSmag/dashygotui/panel"
	"github.com/CeeSmag/dashygotui/text"

	"cloudvault/internal/dashboard"
)

// Disk Traffic: bytes and operations per second of the physical disks.
var diskioWidget = dashboard.Widget{
	Title: "Disk Traffic", Subtitle: "reading and writing", MinHeight: 6,
	Badge: func(c *dashboard.Ctx) string {
		return c.State().Busy(c, c.State().Snap.Host.DiskReadRate+c.State().Snap.Host.DiskWriteRate)
	},
	Tick: func(c *dashboard.Ctx, _ time.Time) tea.Cmd {
		if h := c.State().Snap.Host; h.DiskReady {
			c.State().Graph(c, "Read", "Write").Push(h.DiskReadRate, h.DiskWriteRate)
		}
		return nil
	},
	Fields: func(c *dashboard.Ctx) []panel.Field {
		th, h, disk := c.Theme(), c.State().Snap.Host, panel.Field{Label: "Disk", Value: "not known"}
		if !h.DiskReady {
			return nil
		}
		if n := len(h.DiskDevices); n > 0 {
			disk.Value, disk.Note = h.DiskDevices[0], fmt.Sprintf("(%d in this computer)", n)
		}
		return []panel.Field{
			{Label: "Read", Value: th.Green.Render(th.G.Up) + " " + text.Rate(h.DiskReadRate), Note: fmt.Sprintf("(%d times a second)", h.DiskReadIOPS)},
			{Label: "Write", Value: th.Cyan.Render(th.G.Down) + " " + text.Rate(h.DiskWriteRate), Note: fmt.Sprintf("(%d times a second)", h.DiskWriteIOPS)},
			disk,
		}
	},
	Render: func(c *dashboard.Ctx, size dashygotui.Size) []string {
		return c.State().Graph(c, "Read", "Write").Render(c.Theme(), size.Cols, size.Rows)
	},
}
