package addons

import (
	"cloudvault/internal/dashboard"
)

// [16] Diagnostics & Logs: the window with the server's health, its logs,
// its streams, the debug switch and the report export.
var diagnosticsSubpage = dashboard.Option{
	Label: "Diagnostics & Logs",
	Badge: func(c *dashboard.Ctx) string {
		th := c.Theme()
		if c.State().Snap.Settings.Debug {
			return th.Green.Render("[debug log ON]")
		}
		return th.Muted.Render("[debug log OFF]")
	},
}

// diagnosticsBadge is the window's badge: the server's overall health.
func diagnosticsBadge(c *dashboard.Ctx) string {
	th, d := c.Theme(), c.State().Snap.Diag
	switch {
	case !d.Ready:
		return th.Muted.Render(th.G.Bullet + " running...")
	case d.Report.OverallStatus == "HEALTHY":
		return th.Green.Render(th.G.Bullet + " PASS (Healthy)")
	case d.Report.OverallStatus == "DEGRADED":
		return th.Amber.Render(th.G.Bullet + " WARN (Degraded)")
	case d.Report.OverallStatus == "CRITICAL":
		return th.Red.Render(th.G.Bullet + " CRITICAL")
	}
	return th.Muted.Render(th.G.Bullet + " " + d.Report.OverallStatus)
}

// diagnosticsSession asks for the health probes while the window is open.
func diagnosticsSession(c *dashboard.Ctx) func() {
	d := c.State().Diag
	d.Want(true)
	return func() { d.Want(false) }
}
