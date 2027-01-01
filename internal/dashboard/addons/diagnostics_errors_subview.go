package addons

import (
	"fmt"
	"strconv"

	"github.com/CeeSmag/dashygotui"

	"cloudvault/internal/dashboard"
)

// Errors and Warnings: the latest ones of the log, and opened their cause.
var diagnosticsErrorsSubview = dashboard.View{
	ID: "errors", Title: "Errors and Warnings",
	Row: dashboard.Option{Help: "Recent errors and warnings from the log, with the root cause if known.", Status: func(s dashboard.State) dashygotui.Status {
		switch d := s.Snap.Diag; {
		case !d.Ready:
			return dashygotui.Status{}
		case d.Errors > 0:
			return dashygotui.Status{Tone: dashygotui.ToneDanger, Text: fmt.Sprintf("%d errors, %d warnings", d.Errors, d.Warns)}
		case d.Warns > 0:
			return dashygotui.Status{Tone: dashygotui.ToneWarn, Text: fmt.Sprintf("%d warnings", d.Warns)}
		}
		return dashygotui.Status{Tone: dashygotui.ToneGood, Text: "None"}
	}},
	Session: func(c *dashboard.Ctx) func() { return c.State().Probe() },
	Table: dashboard.Table[dashboard.LogEntry]{
		Rows:  func(s dashboard.State) []dashboard.LogEntry { return s.Snap.Diag.Recent },
		Key:   func(e dashboard.LogEntry) string { return strconv.FormatInt(e.ID, 10) },
		Empty: "No errors or warnings reported.",
		Columns: []dashygotui.Column[dashboard.LogEntry]{
			{Title: "Time", Text: func(e dashboard.LogEntry) string { return e.Timestamp.Format("15:04:05") }},
			{Title: "Level", Status: func(e dashboard.LogEntry) dashygotui.Status {
				if e.IsError() {
					return dashygotui.Status{Tone: dashygotui.ToneDanger, Text: "error"}
				}
				return dashygotui.Status{Tone: dashygotui.ToneWarn, Text: "warning"}
			}},
			{Title: "Message", Text: func(e dashboard.LogEntry) string { return e.Message }},
			{Title: "Cause", Text: func(e dashboard.LogEntry) string { return e.Details }},
			{Title: "Source", Opened: true, Text: func(e dashboard.LogEntry) string {
				if e.StatusCode == 0 { // it was no request
					return e.Category
				}
				return fmt.Sprintf("%s %s, status %d", e.Category, e.ClientIP, e.StatusCode)
			}},
		},
	},
}
