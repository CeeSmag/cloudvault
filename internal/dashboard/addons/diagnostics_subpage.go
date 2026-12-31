package addons

import (
	"github.com/CeeSmag/dashygotui"

	"cloudvault/internal/dashboard"
)

// [16] Diagnostics & Logs: health, logs, streams, the debug switch and the report.
var diagnosticsSubpage = dashboard.Option{
	Label: "Diagnostics & Logs",
	Status: func(s dashboard.State) dashygotui.Status {
		if s.Snap.Settings.Debug {
			return dashygotui.Status{Tone: dashygotui.ToneInfo, Text: "debug log ON"}
		}
		return dashygotui.Status{}
	},
}
