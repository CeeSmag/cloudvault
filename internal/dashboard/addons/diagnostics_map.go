package addons

import (
	"github.com/CeeSmag/dashygotui"

	"cloudvault/internal/dashboard"
)

// diagnosticsPage is the Diagnostics & Logs window.
func diagnosticsPage() dashboard.Page {
	return dashboard.Page{Layout: dashygotui.LayoutRows, ID: "diagnostics", Row: diagnosticsSubpage,
		Badge: func(c *dashboard.Ctx) string {
			return c.StatusBadge(c.State().Verdict(c.State().Snap.Diag.Report.OverallStatus))
		},
		Session: func(c *dashboard.Ctx) func() { return c.State().Probe() },
		Panels: []dashboard.Panel{
			{Widget: diagnosticsHealthSubwidget},
			{Title: "Diagnostic Tools & Inspections", Items: []dashboard.Addon{
				diagnosticsHealthcheckSubview, // [1]
				diagnosticsLivelogsSubview,    // [2]
				diagnosticsErrorsSubview,      // [3]
				diagnosticsStreamsSubview,     // [4]
				diagnosticsDebugSubopt,        // [5]
				diagnosticsReportSubopt,       // [6]
			}},
		}}
}
