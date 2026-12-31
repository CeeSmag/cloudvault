package addons

import (
	"github.com/CeeSmag/dashygotui"

	"cloudvault/internal/dashboard"
)

// [16] Health and Logs: health, logs, streams, the debug switch and the report.
var diagnosticsSubpage = dashboard.Option{
	Label: "Health and Logs",
	Help:  "Is there a problem, or is something slow? This tests your cloud, shows the errors of late, and saves a report for somebody who helps you.",
	Status: func(s dashboard.State) dashygotui.Status {
		if s.Snap.Settings.Debug {
			return dashygotui.Status{Tone: dashygotui.ToneWarn, Text: "Detailed"}
		}
		return dashygotui.Status{}
	},
}
