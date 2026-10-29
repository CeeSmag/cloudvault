package addons

import (
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"cloudvault/internal/tui"
)

func init() {
	RegisterAddonInstaller(func(m *tui.Model) {
		m.RegisterSectionBuilder("ts_mesh", BuildTSMeshSection)
		m.RegisterTickHook(sampleTSMeshTick)
	})
}

var (
	// tsWaveform renders single-channel WireGuard Mesh telemetry with btop-inspired
	// range optimization, synchronized to the dashboard universal refresh rate.
	// Typed as SingleStreamVisualizer so it can easily be swapped with other visualizer components.
	tsWaveform SingleStreamVisualizer = NewSingleWaveform(SingleWaveformOpts{
		Label:       "Traffic",
		SubLabel:    "WireGuard Mesh",
		Capacity:    120,
		MinScale:    tui.NetMinScaleFloor, // 100 KB/s floor
		Headroom:    1.25,                 // 25% headroom
		UseGradient: true,
	})
)

func sampleTSMeshTick(m *tui.Model, _ time.Time) tea.Cmd {
	if m == nil {
		return nil
	}
	s := m.Snap()
	tsWaveform.Push(s.RxRate + s.TxRate)
	return nil
}

// BuildTSMeshSection builds the Tailscale Mesh & Proxy live telemetry panel.
func BuildTSMeshSection(m *tui.Model) tui.Section {
	return tui.NewCustomSection(
		"ts_mesh",
		"Tailscale Mesh & Proxy",
		TSBadge(m),
		"wireguard mesh",
		tui.StatusPanelH,
		renderTSMesh,
	)
}

// TSBadge returns the mesh connection state badge (CONNECTED/DISCONNECTED).
func TSBadge(m *tui.Model) string {
	if m == nil {
		return tui.StRed.Render("● DISCONNECTED")
	}
	if m.Snap().TS.Connected {
		return tui.StGreen.Render("● CONNECTED")
	}
	return tui.StRed.Render("● DISCONNECTED")
}

func renderTSMesh(m *tui.Model, innerW, innerH int) []string {
	if m == nil {
		return nil
	}
	gr := tui.GraphRows(innerW, max(innerH+2-tui.StatusPanelH, 0))
	return tsLines(m, innerW, gr)
}

func tsLines(m *tui.Model, inner, graphRows int) []string {
	s := m.Snap()
	ip := tui.StMuted.Render("Not connected")
	if s.TS.Connected && s.TS.IP != "" {
		ip = s.TS.IP + " " + tui.StMuted.Render("(WireGuard)")
	}
	endpoint := tui.StMuted.Render("None (Tailscale disconnected)")
	switch {
	case s.TS.ServeURL != "":
		endpoint = tui.StCyan.Render(s.TS.ServeURL)
	case isHostname(s.TS.MagicDNS):
		endpoint = tui.StMuted.Render("https://" + s.TS.MagicDNS + " (offline)")
	case s.TS.MagicDNS != "":
		endpoint = tui.StMuted.Render(s.TS.MagicDNS)
	}
	peers := tui.StMuted.Render("None detected")
	if s.TS.PeersCount > 0 {
		peers = fmt.Sprintf("%d online: %s", s.TS.PeersCount, strings.Join(s.TS.PeersList, ", "))
	}
	cert := tui.StRed.Render("Inactive ✗")
	if s.TS.ServeActive {
		cert = "Active " + tui.StMuted.Render("(Let's Encrypt / MagicDNS)") + " " + tui.StGreen.Render("✓")
	}
	status := tui.StAmber.Render("Mesh offline - set up with [6] Remote Access")
	if s.TS.Connected && s.TS.ServeActive {
		status = tui.StGreen.Render("Serving Remote HTTPS Mesh")
	}
	rows := []string{
		tui.Row("IP Addr", ip),
		tui.Row("Endpoint", endpoint),
		tui.Row("Proxy", m.Cfg().ListenAddr+" "+tui.StMuted.Render("→ Port 443 (TLS)")),
		tui.Row("Peers", peers),
		tui.Row("SSL Cert", cert),
	}
	if graphRows >= 2 {
		rows = append(rows, tui.Row("Traffic", tsWaveform.HeaderTag()))
		rows = append(rows, tsWaveform.Render(inner, graphRows)...)
	} else {
		spark, tag := tsWaveform.RenderSparklineWidget(inner)
		rows = append(rows, tui.Row("Traffic", spark+" "+tag))
	}
	return append(rows, tui.Row("Status", status))
}

func isHostname(s string) bool {
	return s != "" && strings.Contains(s, ".") && !strings.ContainsAny(s, " \t[]")
}
