package addons

import (
	tea "charm.land/bubbletea/v2"

	"github.com/CeeSmag/dashygotui"

	"cloudvault/internal/dashboard"
)

// Action Required: what keeps the server from working as its owner expects, the most
// urgent first, and the key that opens the row that puts it right.
var todoWidget = dashboard.Widget{
	Title: "Action Required",
	Badge: func(*dashboard.Ctx) string { return "" }, // the panel above has the number
	Table: dashboard.Table[dashboard.Advice]{
		Rows:  func(s dashboard.State) []dashboard.Advice { return s.Advice },
		Key:   func(a dashboard.Advice) string { return a.Row },
		Empty: "No issues detected.",
		Columns: []dashygotui.Column[dashboard.Advice]{
			{Title: "Issue", Status: func(a dashboard.Advice) dashygotui.Status {
				switch {
				case a.Row == "": // before the first look
					return dashygotui.Status{Text: a.What}
				case a.Urgent:
					return dashygotui.Status{Tone: dashygotui.ToneDanger, Text: a.What}
				}
				return dashygotui.Status{Tone: dashygotui.ToneWarn, Text: a.What}
			}},
			{Title: "Fix", Text: func(a dashboard.Advice) string { return a.Do }},
			{Title: "Details", Text: func(a dashboard.Advice) string { return a.Why }, Opened: true},
		},
		Keys: func(_ *dashboard.Ctx, a dashboard.Advice) []dashboard.Shortcut {
			if a.Row == "" {
				return nil
			}
			return []dashboard.Shortcut{{Key: "f", Label: a.Do, Run: func(c *dashboard.Ctx) tea.Cmd {
				c.CloseModal() // a row that fails shows why in a window of its own, but not behind another one
				return c.RunRow(a.Row)
			}}}
		},
	},
}
