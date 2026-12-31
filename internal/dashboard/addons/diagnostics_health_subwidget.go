package addons

import (
	"fmt"

	"github.com/CeeSmag/dashygotui/panel"

	"cloudvault/internal/dashboard"
)

// System Health & Diagnostic Overview: the verdict and the server's counts.
var diagnosticsHealthSubwidget = dashboard.Widget{
	Title: "System Health & Diagnostic Overview", Subtitle: "automated self-test", MinHeight: 5,
	Fields: func(c *dashboard.Ctx) []panel.Field {
		d := c.State().Snap.Diag
		if !d.Ready {
			return []panel.Field{{Label: "Health", Value: "Running diagnostics..."}}
		}
		return []panel.Field{
			{Label: "Health", Value: c.StatusBadge(c.State().Verdict(d.Report.OverallStatus))},
			{Label: "Counts", Value: fmt.Sprintf("Errors: %d", d.Errors), More: []string{fmt.Sprintf("Warnings: %d", d.Warns), fmt.Sprintf("Streams: %d", len(d.Report.ActiveStreams))}},
			{Label: "Runtime", Value: fmt.Sprintf("Heap: %.1f MB", d.Report.MetricFloat("heap_alloc_mb")), More: []string{fmt.Sprintf("Sys RAM: %.1f MB", d.Report.MetricFloat("sys_ram_mb"))}},
		}
	},
}
