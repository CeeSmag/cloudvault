package addons

import (
	"github.com/CeeSmag/dashygotui"

	"cloudvault/internal/dashboard"
)

// [16] Diagnostics: health, logs, streams, the debug switch and the report.
var diagnosticsSubpage = dashboard.Option{
	Label: "Diagnostics",
	Help:  "Health checks, recent errors, live log, active streams and a diagnostics report.",
	Status: func(s dashboard.State) dashygotui.Status {
		if s.Snap.Settings.Debug {
			return dashygotui.Status{Tone: dashygotui.ToneWarn, Text: "Debug"}
		}
		return dashygotui.Status{}
	},
}
