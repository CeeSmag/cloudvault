package addons

import (
	"fmt"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"cloudvault/internal/tui"
)

func init() {
	RegisterAddonInstaller(func(m *tui.Model) {
		m.RegisterSectionBuilder("net_monitor", BuildNetMonitorSection)
		m.RegisterSectionBuilder("ts_mesh", BuildNetMonitorSection) // alias for backward compatibility
		m.RegisterTickHook(sampleNetMonitorTick)
	})
}

var (
	// tsWaveform renders single-channel network telemetry with btop-inspired
	// range optimization, synchronized to the dashboard universal refresh rate.
	// Typed as SingleStreamVisualizer so it can easily be swapped with other visualizer components.
	tsWaveform SingleStreamVisualizer = NewSingleWaveform(SingleWaveformOpts{
		Label:       "Traffic",
		SubLabel:    "WireGuard Mesh",
		Capacity:    120,
		Headroom:    1.25, // 25% headroom
		UseGradient: true,
	})
)

func sampleNetMonitorTick(m *tui.Model, _ time.Time) tea.Cmd {
	if m == nil {
		return nil
	}
	s := m.Snap()
	tsWaveform.Push(s.RxRate + s.TxRate)
	return nil
}

// BuildNetMonitorSection builds the Network Monitor live telemetry panel.
func BuildNetMonitorSection(m *tui.Model) tui.Section {
	return tui.NewCustomSection(
		"net_monitor",
		"Network Monitor",
		NetTrafficBadge(m),
		"traffic throughput",
		tui.StatusPanelH,
		renderNetMonitor,
	)
}

// BuildTSMeshSection aliases BuildNetMonitorSection for backward compatibility.
func BuildTSMeshSection(m *tui.Model) tui.Section {
	return BuildNetMonitorSection(m)
}

// NetTrafficBadge returns the network traffic monitor state badge (ACTIVE/IDLE).
func NetTrafficBadge(m *tui.Model) string {
	if m == nil {
		return tui.StMuted.Render("● IDLE")
	}
	s := m.Snap()
	if s.RxRate+s.TxRate > 1024 {
		return tui.StGreen.Render("● ACTIVE")
	}
	return tui.StMuted.Render("● IDLE")
}

func renderNetMonitor(m *tui.Model, innerW, innerH int) []string {
	if m == nil || innerW <= 0 || innerH <= 0 {
		return nil
	}
	return netLines(m, innerW, innerH)
}

// renderTSMesh aliases renderNetMonitor for backward compatibility.
func renderTSMesh(m *tui.Model, innerW, innerH int) []string {
	return renderNetMonitor(m, innerW, innerH)
}

func netLines(m *tui.Model, innerW, innerH int) []string {
	s := m.Snap()

	// If vertical height is small (< 3), render a single-row sparkline widget
	if innerH < 3 {
		spark, tag := tsWaveform.RenderSparklineWidget(innerW)
		return []string{tui.Row("Traffic", spark+" "+tag)}
	}

	// Full-height multi-row Braille waveform with header row
	rateHeader := fmt.Sprintf("%s %s   %s %s   %s",
		tui.StGreen.Render("▲"), tui.Rate(s.TxRate),
		tui.StCyan.Render("▼"), tui.Rate(s.RxRate),
		tsWaveform.HeaderTag())

	// If header overflows width, fall back to compact tag
	if len([]rune(ansi.Strip(rateHeader)))+tui.LabelW+1 > innerW {
		rateHeader = tsWaveform.HeaderTag()
	}

	rows := make([]string, 0, innerH)
	rows = append(rows, tui.Row("Traffic", rateHeader))

	waveRows := tsWaveform.Render(innerW, innerH-1)
	rows = append(rows, waveRows...)
	return rows
}
