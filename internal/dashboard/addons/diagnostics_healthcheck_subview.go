package addons

import (
	"github.com/CeeSmag/dashygotui"

	"cloudvault/internal/dashboard"
)

// Health Check: every self-test of the server with its verdict.
var diagnosticsHealthcheckSubview = dashboard.View{
	ID: "healthcheck", Title: "Health Check",
	Row:     dashboard.Option{Help: "Checks the storage directory, the trash, FFmpeg and the transcoding encoder, and reports failures."},
	Session: func(c *dashboard.Ctx) func() { return c.State().Probe() },
	Table: dashboard.Table[dashboard.Check]{
		Rows:  func(s dashboard.State) []dashboard.Check { return s.Snap.Diag.Report.Checks },
		Key:   func(k dashboard.Check) string { return k.Name },
		Empty: "Running checks...",
		Columns: []dashygotui.Column[dashboard.Check]{
			{Title: "Check", Text: func(k dashboard.Check) string { return k.Name }},
			{Title: "Result", Status: func(k dashboard.Check) dashygotui.Status { return dashboard.State{}.Verdict(k.Status) }},
			{Title: "Details", Text: func(k dashboard.Check) string { return k.Details }},
			{Title: "Error", Text: func(k dashboard.Check) string { return k.Error }},
		},
	},
}
