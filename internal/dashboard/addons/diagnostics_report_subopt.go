package addons

import (
	tea "charm.land/bubbletea/v2"

	"cloudvault/internal/dashboard"
)

// Save Diagnostic Report to a File: the full health report, as text in the
// home folder; the footer says where.
var diagnosticsReportSubopt = dashboard.Option{
	Label: "Save Diagnostic Report to a File",
	Run: func(c *dashboard.Ctx) tea.Cmd {
		return c.RunTask("report", "Writing the diagnostic report...", c.State().Diag.ExportReport)
	},
}
