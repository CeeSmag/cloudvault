package addons

import (
	tea "charm.land/bubbletea/v2"

	"cloudvault/internal/dashboard"
)

// Export Diagnostics Report: to the home directory; the footer says where.
var diagnosticsReportSubopt = dashboard.Option{
	Label: "Export Diagnostics Report",
	Help:  "Writes a diagnostics report (text file) to your home directory. It contains no passwords, but does contain video file names and client IP addresses.",
	Run: func(c *dashboard.Ctx) tea.Cmd {
		return c.RunTask("report", "Exporting the diagnostics report...", c.State().Diag.ExportReport)
	},
}
