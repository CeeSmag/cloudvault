package addons

// [Page 1] Monitor dashboard tab screen.
//
// Encapsulates Page 1 registration, layout mode, and section attachment.

import (
	"fmt"

	"cloudvault/internal/tui"
)

func init() {
	RegisterAddonInstaller(func(m *tui.Model) {
		m.RegisterPage(tui.NewPage(
			tui.DashMonitor,
			"Monitor",
			"",
			"",
			tui.Layout2Top1Bottom,
			m.SectionsByID("cv_system", "ts_status", "net_monitor"),
			nil,
			CVMonitorFallback,
		).WithOrder(10))
	})
}

// BuildCloudVaultHeader builds the top header segments for CloudVault.
func BuildCloudVaultHeader(m *tui.Model) []tui.Segment {
	met := m.Snap().Met
	return []tui.Segment{
		tui.NewSegment(tui.StWhite.Render("CloudVault v"+tui.Version), 100),
		tui.NewSegment(tui.StCyan.Render(met.Hostname), 60),
		tui.NewSegment(tui.StMuted.Render(fmt.Sprintf("%s (%d Cores)", met.OSName, max(met.Cores, 1))), 20),
		tui.NewSegment(tui.StMuted.Render(fmt.Sprintf("Load: %.2f", met.Load1m)), 40),
		tui.NewSegment(tui.StGreen.Render(m.Clock()), 80),
	}
}
