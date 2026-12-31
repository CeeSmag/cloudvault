package addons

import (
	"fmt"
	"strings"

	"github.com/CeeSmag/dashygotui/modal"
	"github.com/CeeSmag/dashygotui/text"

	"cloudvault/internal/dashboard"
)

// Recent Errors & Warnings: what went wrong lately, with its cause.
var diagnosticsErrorsSubopt = dashboard.Option{
	Label: "Recent Errors & Warnings",
	Badge: func(c *dashboard.Ctx) string {
		th, d := c.Theme(), c.State().Snap.Diag
		if !d.Ready {
			return th.Muted.Render("[...]")
		}
		if d.Errors == 0 && d.Warns == 0 {
			return th.Green.Render("[All clear]")
		}
		return th.Red.Render(fmt.Sprintf("[%d Errors]", d.Errors)) + " " + th.Amber.Render(fmt.Sprintf("[%d Warnings]", d.Warns))
	},
	Modal: func(*dashboard.Ctx) dashboard.Modal {
		return &modal.Notice[dashboard.State]{Content: func(c *dashboard.Ctx, inner int) (string, string, []string) {
			th, d := c.Theme(), c.State().Snap.Diag
			title := "Recent Errors & Warnings"
			if !d.Ready {
				return title, th.Muted.Render("..."), []string{th.Muted.Render("Running diagnostics...")}
			}
			badge := th.Green.Render(th.G.Bullet + " All Clear")
			if d.Errors > 0 || d.Warns > 0 {
				badge = th.Red.Render(fmt.Sprintf("%s %d Errors", th.G.Bullet, d.Errors)) + " " + th.Amber.Render(fmt.Sprintf("%s %d Warnings", th.G.Bullet, d.Warns))
			}
			if len(d.Recent) == 0 {
				return title, badge, []string{th.Green.Render("Nothing has gone wrong since the server started.")}
			}
			var lines []string
			for i, e := range d.Recent {
				style := th.Amber
				if e.IsError() {
					style = th.Red
				}
				head := th.Muted.Render(fmt.Sprintf("[%d]", i+1)) + " " + style.Render("["+string(e.Level)+"]") + " " + th.Muted.Render(e.Timestamp.Format("15:04:05"))
				if e.Category != "" {
					head += " " + th.Cyan.Render(e.Category)
				}
				lines = append(lines, head, "  "+text.Trunc(e.Message, max(inner-2, 8)))
				var meta []string
				if e.StatusCode != 0 {
					meta = append(meta, fmt.Sprintf("Status %d", e.StatusCode))
				}
				if e.ClientIP != "" {
					meta = append(meta, "Client "+e.ClientIP)
				}
				if len(meta) > 0 {
					lines = append(lines, th.Muted.Render("  "+text.Trunc(strings.Join(meta, " - "), max(inner-2, 8))))
				}
				if e.Details != "" {
					lines = append(lines, th.Muted.Render("  Cause: "+text.Trunc(text.OneLine(e.Details), max(inner-9, 8))))
				}
			}
			return title, badge, lines
		}}
	},
}
