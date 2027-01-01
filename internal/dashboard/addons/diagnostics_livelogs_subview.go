package addons

import (
	"github.com/CeeSmag/dashygotui"
	"github.com/CeeSmag/dashygotui/text"

	"cloudvault/internal/dashboard"
)

// Live Log: the service's journal as it is written, newest at the bottom.
var diagnosticsLivelogsSubview = dashboard.View{
	ID: "logs", Title: "Live Log", Follow: true,
	Row:     dashboard.Option{Help: "Streams the service log in real time (journald)."},
	Session: func(c *dashboard.Ctx) func() { return c.State().Probe() },
	Body: func(c *dashboard.Ctx, size dashygotui.Size) (rows []string) {
		th := c.Theme()
		for _, l := range c.State().Snap.Diag.Journal {
			style := th.White
			switch {
			case l.IsError():
				style = th.Red
			case l.IsWarn():
				style = th.Amber
			case l.IsInfo():
				style = th.Cyan
			}
			rows = append(rows, text.Wrap(style.Render(text.OneLine(l.Text)), max(size.Cols, 1))...)
		}
		if rows == nil {
			rows = []string{"No log entries, or no permission to read the journal."}
		}
		return rows
	},
}
