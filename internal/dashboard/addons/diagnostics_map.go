package addons

import (
	"github.com/CeeSmag/dashygotui"

	"cloudvault/internal/dashboard"
)

// diagnosticsPage is the Diagnostics & Logs window.
func diagnosticsPage() dashboard.Page {
	return dashboard.Page{Layout: dashygotui.LayoutRows, ID: "diagnostics", Row: diagnosticsSubpage, Badge: diagnosticsBadge, Session: diagnosticsSession,
		Panels: []dashboard.Panel{
			{Widget: diagnosticsHealthSubwidget},
			{Title: "Diagnostic Tools & Inspections", Items: []dashboard.Addon{
				diagnosticsHealthcheckSubopt, // [1]
				diagnosticsLivelogsSubview,   // [2]
				diagnosticsErrorsSubopt,      // [3]
				diagnosticsStreamsSubview,    // [4]
				diagnosticsDebugSubopt,       // [5]
				diagnosticsReportSubopt,      // [6]
			}},
		}}
}
