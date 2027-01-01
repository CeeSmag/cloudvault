package addons

import (
	"path"

	"github.com/CeeSmag/dashygotui"

	"cloudvault/internal/dashboard"
)

// Active Video Streams: the videos that are being streamed now.
var diagnosticsStreamsSubview = dashboard.View{
	ID: "streams", Title: "Active Video Streams",
	Row:     dashboard.Option{Help: "Active streaming and transcoding sessions per client. A restart interrupts them."},
	Session: func(c *dashboard.Ctx) func() { return c.State().Probe() },
	Table: dashboard.Table[dashboard.Stream]{
		Rows:  func(s dashboard.State) []dashboard.Stream { return s.Snap.Diag.Report.ActiveStreams },
		Key:   func(v dashboard.Stream) string { return v.ID },
		Empty: "No active streams reported.",
		Columns: []dashygotui.Column[dashboard.Stream]{
			{Title: "Video", Text: func(v dashboard.Stream) string { return path.Base(v.Path) }},
			{Title: "Client", Text: func(v dashboard.Stream) string { return v.ClientIP }},
			{Title: "Quality", Text: func(v dashboard.Stream) string { return v.Quality }},
			{Title: "Duration", Right: true, Text: func(v dashboard.Stream) string { return v.Duration }},
			{Title: "Path", Opened: true, Text: func(v dashboard.Stream) string { return v.Path }},
		},
	},
}
