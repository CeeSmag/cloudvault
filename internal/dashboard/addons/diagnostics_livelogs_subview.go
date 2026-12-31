package addons

import (
	"github.com/CeeSmag/dashygotui"
	"github.com/CeeSmag/dashygotui/text"

	"cloudvault/internal/dashboard"
)

// Live Logs: the service's journal as it is written, newest at the bottom.
var diagnosticsLivelogsSubview = dashboard.View{
	ID: "logs", Title: "Live Activity & Event Stream", Follow: true,
	Row:     dashboard.Option{Label: "Live Logs"},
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
			rows = []string{"No lines yet, or your account may not read the journal of the service."}
		}
		return rows
	},
}
