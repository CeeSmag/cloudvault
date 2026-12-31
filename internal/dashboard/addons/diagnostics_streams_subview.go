package addons

import (
	"path"

	"github.com/CeeSmag/dashygotui"

	"cloudvault/internal/dashboard"
)

// Who Watches a Video: the videos that are being watched now.
var diagnosticsStreamsSubview = dashboard.View{
	ID: "streams", Title: "Who Watches a Video",
	Row:     dashboard.Option{Help: "The videos that are being watched right now, and by which device. A restart interrupts them."},
	Session: func(c *dashboard.Ctx) func() { return c.State().Probe() },
	Table: dashboard.Table[dashboard.Stream]{
		Rows:  func(s dashboard.State) []dashboard.Stream { return s.Snap.Diag.Report.ActiveStreams },
		Key:   func(v dashboard.Stream) string { return v.ID },
		Empty: "Nobody that CloudVault knows of.",
		Columns: []dashygotui.Column[dashboard.Stream]{
			{Title: "Video", Text: func(v dashboard.Stream) string { return path.Base(v.Path) }},
			{Title: "Device", Text: func(v dashboard.Stream) string { return v.ClientIP }},
			{Title: "Quality", Text: func(v dashboard.Stream) string { return v.Quality }},
			{Title: "For", Right: true, Text: func(v dashboard.Stream) string { return v.Duration }},
			{Title: "File", Opened: true, Text: func(v dashboard.Stream) string { return v.Path }},
		},
	},
}
