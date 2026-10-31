package addons

// CloudVault header and dashboard page definitions registered by Install.

import (
	"fmt"

	"cloudvault/internal/tui"
)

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

// CloudVaultPages returns the ordered list of dashboard pages for CloudVault.
func CloudVaultPages(m *tui.Model) []tui.Page {
	return []tui.Page{
		tui.NewPage(
			tui.DashMonitor,
			"Monitor",
			"",
			"",
			tui.Layout2Top1Bottom,
			m.SectionsByID("cv_system", "ts_status", "net_monitor"),
			nil,
			CVMonitorFallback,
		),
		tui.NewPage(
			tui.DashSetup,
			"First-Time Setup",
			"Setup",
			"",
			tui.LayoutAuto,
			m.SectionsByID("setup", "actions", "settings"),
			func(m *tui.Model) string {
				if steps := SetupSteps(m); steps != nil {
					return SetupBadge(steps)
				}
				return ""
			},
			nil,
		),
		tui.NewPage(
			tui.DashTheme,
			"Theme",
			"",
			"",
			tui.LayoutAuto,
			m.SectionsByID("theme"),
			nil,
			nil,
		),
	}
}
