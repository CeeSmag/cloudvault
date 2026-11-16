package addons

import (
	"fmt"

	"github.com/CeeSmag/dashygotui/modal"
	"github.com/CeeSmag/dashygotui/panel"
	"github.com/CeeSmag/dashygotui/text"

	"cloudvault/internal/dashboard"
)

// Health Check: every self-test of the server with its verdict, and the
// runtime figures.
var diagnosticsHealthcheckSubopt = dashboard.Option{
	Label: "Health Check",
	Modal: func(*dashboard.Ctx) dashboard.Modal {
		return &modal.Notice[dashboard.State]{Content: func(c *dashboard.Ctx, inner int) (string, string, []string) {
			th, s := c.Theme(), c.State().Snap
			d := s.Diag
			if !d.Ready {
				return "CloudVault Health Check", th.Muted.Render("running..."), []string{th.Muted.Render("Running diagnostics...")}
			}
			var lines []string
			for _, chk := range d.Report.Checks {
				tag := th.Muted.Render("[" + chk.Status + "]")
				switch chk.Status {
				case "PASS":
					tag = th.Green.Render("[PASS]")
				case "WARN":
					tag = th.Amber.Render("[WARN]")
				case "FAIL":
					tag = th.Red.Render("[FAIL]")
				}
				lines = append(lines, fmt.Sprintf("%s %s %s", tag, th.White.Render(chk.Name),
					th.Muted.Render(text.Trunc(chk.Details, max(inner-text.Width(chk.Name)-10, 8)))))
				if chk.Error != "" {
					lines = append(lines, th.Red.Render("  - "+text.Trunc(text.OneLine(chk.Error), max(inner-6, 8))))
				}
			}
			lines = append(lines, "", th.Key.Render("SYSTEM & RUNTIME METRICS"),
				panel.Row(th, "Goroutines", fmt.Sprint(s.Host.Goroutines)),
				panel.Row(th, "Heap", fmt.Sprintf("%.1f MB", d.Report.MetricFloat("heap_alloc_mb"))),
				panel.Row(th, "Sys RAM", fmt.Sprintf("%.1f MB", d.Report.MetricFloat("sys_memory_mb"))),
				panel.Row(th, "Disk", fmt.Sprintf("%.1f GB total %s %.1f GB free", s.Settings.Disk.TotalGB, th.G.Dot, s.Settings.Disk.FreeGB)),
			)
			return "CloudVault Health Check", th.White.Render(d.Report.OverallStatus), lines
		}}
	},
}
