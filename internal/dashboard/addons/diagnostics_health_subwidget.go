package addons

import (
	"fmt"
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/CeeSmag/dashygotui"
	"github.com/CeeSmag/dashygotui/panel"

	"cloudvault/internal/dashboard"
)

// System Health & Diagnostic Overview: the self-test's verdict and the
// server's counts.
var diagnosticsHealthSubwidget = dashboard.Widget{
	Title:     "System Health & Diagnostic Overview",
	Subtitle:  "automated self-test",
	MinHeight: 6,
	Render: func(c *dashboard.Ctx, _ dashygotui.Size) []string {
		th, s := c.Theme(), c.State().Snap
		d := s.Diag
		if !d.Ready {
			return []string{panel.Row(th, "Health", th.Muted.Render("Running diagnostics..."))}
		}
		count := func(n int, hot lipgloss.Style) string {
			if n == 0 {
				return th.Muted.Render("0")
			}
			return hot.Render(fmt.Sprint(n))
		}
		health := th.Muted.Render(d.Report.OverallStatus)
		switch d.Report.OverallStatus {
		case "HEALTHY":
			health = th.Green.Render("PASS (Healthy)")
		case "DEGRADED":
			health = th.Amber.Render("WARN (Degraded)")
		case "CRITICAL":
			health = th.Red.Render("CRITICAL")
		}
		debug := th.Muted.Render("OFF (Standard Logging)")
		if d.Report.VerboseDebug {
			debug = th.Green.Render("ON (Verbose Trace & Diagnostics)")
		}
		sep := th.Border.Render(" | ")
		return []string{
			panel.Row(th, "Health", health),
			panel.Row(th, "Counts", strings.Join([]string{
				th.Muted.Render("Errors: ") + count(d.Errors, th.Red),
				th.Muted.Render("Warnings: ") + count(d.Warns, th.Amber),
				th.Muted.Render("Streams: ") + fmt.Sprint(len(d.Report.ActiveStreams)),
				th.Muted.Render("Trash: ") + fmt.Sprint(d.Trashed),
			}, sep)),
			panel.Row(th, "Runtime", strings.Join([]string{
				th.Muted.Render("Goroutines: ") + fmt.Sprint(s.Host.Goroutines),
				th.Muted.Render("Heap: ") + fmt.Sprintf("%.1f MB", d.Report.MetricFloat("heap_alloc_mb")),
				th.Muted.Render("Sys RAM: ") + fmt.Sprintf("%.1f MB", d.Report.MetricFloat("sys_memory_mb")),
			}, sep)),
			panel.Row(th, "Debug", debug),
		}
	},
}
