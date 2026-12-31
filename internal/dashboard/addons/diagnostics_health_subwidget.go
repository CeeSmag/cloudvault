package addons

import (
	"fmt"

	"github.com/CeeSmag/dashygotui/panel"

	"cloudvault/internal/dashboard"
)

// Health: the verdict, and what was counted.
var diagnosticsHealthSubwidget = dashboard.Widget{
	Title: "Health", Subtitle: "tested while this is open", MinHeight: 4,
	Fields: func(c *dashboard.Ctx) []panel.Field {
		d := c.State().Snap.Diag
		if !d.Ready {
			return []panel.Field{{Label: "Health", Value: "Testing..."}}
		}
		return []panel.Field{
			{Label: "Health", Value: c.StatusBadge(c.State().Verdict(d.Report.OverallStatus))},
			{Label: "Found", Value: fmt.Sprintf("%d errors", d.Errors), More: []string{fmt.Sprintf("%d warnings", d.Warns), fmt.Sprintf("%d videos being watched", len(d.Report.ActiveStreams))}},
		}
	},
}
