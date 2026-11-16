package addons

import (
	"fmt"

	"charm.land/lipgloss/v2"

	"github.com/CeeSmag/dashygotui"
	"github.com/CeeSmag/dashygotui/text"

	"cloudvault/internal/dashboard"
)

// Live Logs: the service's journal as it is written, newest at the bottom;
// this program's own log when the journal cannot be read.
var diagnosticsLivelogsSubview = dashboard.View{
	ID:      "logs",
	Title:   "Live Activity & Event Stream",
	Row:     dashboard.Option{Label: "Live Logs"},
	Follow:  true,
	Session: diagnosticsLivelogsSession,
	Badge: func(c *dashboard.Ctx) string {
		return c.Theme().Green.Render(c.Theme().G.Bullet + " STREAMING")
	},
	Body: func(c *dashboard.Ctx, size dashygotui.Size) []string {
		th, d := c.Theme(), c.State().Snap.Diag
		level := func(isErr, isWarn, isInfo bool) lipgloss.Style {
			switch {
			case isErr:
				return th.Red
			case isWarn:
				return th.Amber
			case isInfo:
				return th.Cyan
			}
			return th.White
		}
		var rows []string
		add := func(line string) { rows = append(rows, text.Wrap(line, max(size.Cols, 1))...) }
		for _, l := range d.Journal {
			add(level(l.IsError(), l.IsWarn(), l.IsInfo()).Render(text.OneLine(l.Text)))
		}
		if len(rows) == 0 {
			for i := len(d.Own) - 1; i >= 0; i-- {
				e := d.Own[i]
				line := th.Muted.Render(e.Timestamp.Format("15:04:05.000")) + " " + level(e.IsError(), e.IsWarn(), e.IsInfo()).Render(string(e.Level))
				if e.Category != "" {
					line += " " + th.Cyan.Render("["+e.Category+"]")
				}
				if e.Method != "" && e.Path != "" {
					line += fmt.Sprintf(" %s %s -> %d (%dms)", e.Method, e.Path, e.StatusCode, e.LatencyMs)
				} else {
					line += " " + text.OneLine(e.Message)
				}
				add(line)
			}
		}
		if len(rows) == 0 {
			rows = []string{th.Muted.Render("No log entries recorded yet. Waiting for events...")}
		}
		return rows
	},
}

// diagnosticsLivelogsSession keeps the diagnostics probes running while the view is open,
// also when it was opened over the Diagnostics window, which then closes its
// own session.
func diagnosticsLivelogsSession(c *dashboard.Ctx) func() {
	d := c.State().Diag
	d.Want(true)
	return func() { d.Want(false) }
}
