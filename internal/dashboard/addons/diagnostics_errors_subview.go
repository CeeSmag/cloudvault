package addons

import (
	"fmt"
	"strconv"

	"github.com/CeeSmag/dashygotui"

	"cloudvault/internal/dashboard"
)

// What Went Wrong: what went wrong lately, and opened its cause.
var diagnosticsErrorsSubview = dashboard.View{
	ID: "errors", Title: "What Went Wrong",
	Row: dashboard.Option{Help: "The errors and warnings of late, with the reason where it is known.", Status: func(s dashboard.State) dashygotui.Status {
		switch d := s.Snap.Diag; {
		case !d.Ready:
			return dashygotui.Status{}
		case d.Errors > 0:
			return dashygotui.Status{Tone: dashygotui.ToneDanger, Text: fmt.Sprintf("%d errors, %d warnings", d.Errors, d.Warns)}
		case d.Warns > 0:
			return dashygotui.Status{Tone: dashygotui.ToneWarn, Text: fmt.Sprintf("%d warnings", d.Warns)}
		}
		return dashygotui.Status{Tone: dashygotui.ToneGood, Text: "Nothing"}
	}},
	Session: func(c *dashboard.Ctx) func() { return c.State().Probe() },
	Table: dashboard.Table[dashboard.LogEntry]{
		Rows:  func(s dashboard.State) []dashboard.LogEntry { return s.Snap.Diag.Recent },
		Key:   func(e dashboard.LogEntry) string { return strconv.FormatInt(e.ID, 10) },
		Empty: "No errors or warnings are known.",
		Columns: []dashygotui.Column[dashboard.LogEntry]{
			{Title: "Time", Text: func(e dashboard.LogEntry) string { return e.Timestamp.Format("15:04:05") }},
			{Title: "Level", Status: func(e dashboard.LogEntry) dashygotui.Status {
				if e.IsError() {
					return dashygotui.Status{Tone: dashygotui.ToneDanger, Text: "error"}
				}
				return dashygotui.Status{Tone: dashygotui.ToneWarn, Text: "warning"}
			}},
			{Title: "What", Text: func(e dashboard.LogEntry) string { return e.Message }},
			{Title: "Cause", Text: func(e dashboard.LogEntry) string { return e.Details }},
			{Title: "Where", Opened: true, Text: func(e dashboard.LogEntry) string {
				if e.StatusCode == 0 { // it was no request
					return e.Category
				}
				return fmt.Sprintf("%s %s, status %d", e.Category, e.ClientIP, e.StatusCode)
			}},
		},
	},
}
