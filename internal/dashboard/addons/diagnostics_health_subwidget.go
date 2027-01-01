package addons

import (
	"fmt"

	"github.com/CeeSmag/dashygotui/panel"

	"cloudvault/internal/dashboard"
)

// Health Status: the verdict, and what was counted.
var diagnosticsHealthSubwidget = dashboard.Widget{
	Title: "Health Status", Subtitle: "live", MinHeight: 4,
	Fields: func(c *dashboard.Ctx) []panel.Field {
		d := c.State().Snap.Diag
		if !d.Ready {
			return []panel.Field{{Label: "Health", Value: "Running checks..."}}
		}
		return []panel.Field{
			{Label: "Health", Value: c.StatusBadge(c.State().Verdict(d.Report.OverallStatus))},
			{Label: "Counters", Value: fmt.Sprintf("%d errors", d.Errors), More: []string{fmt.Sprintf("%d warnings", d.Warns), fmt.Sprintf("%d active streams", len(d.Report.ActiveStreams))}},
		}
	},
}
