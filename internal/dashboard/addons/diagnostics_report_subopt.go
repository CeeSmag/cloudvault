package addons

import (
	tea "charm.land/bubbletea/v2"

	"cloudvault/internal/dashboard"
)

// Save a Report for a Helper: in the home folder; the footer says where.
var diagnosticsReportSubopt = dashboard.Option{
	Label: "Save a Report for a Helper",
	Help:  "Writes a text file into your home folder that you can send to somebody who helps you. It has no password in it, but names of videos and addresses of your devices.",
	Run: func(c *dashboard.Ctx) tea.Cmd {
		return c.RunTask("report", "Writing the report...", c.State().Diag.ExportReport)
	},
}
