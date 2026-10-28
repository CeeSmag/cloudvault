package addons

import (
	"fmt"
	"strings"

	"cloudvault/internal/tui"
)

func init() {
	RegisterAddonInstaller(func(m *tui.Model) {
		m.RegisterSectionBuilder("ts_mesh", BuildTSMeshSection)
	})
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
		vals, scale := trafficWindow(m, inner)
		rows = append(rows, tui.Row("Traffic", tui.StMuted.Render("≤"+tui.RateShort(scale)+" · 120s (WireGuard Mesh)")))
		rows = append(rows, tui.Braille(vals, scale, inner, graphRows)...)
	} else {
		approxLabelW := 12
		cells := max(inner-tui.LabelW-approxLabelW-4, 4)
		vals, scale := trafficWindow(m, cells)
		label := "≤" + tui.RateShort(scale) + " · 120s"
		actualCells := max(inner-tui.LabelW-tui.Width(label)-4, 4)
		if actualCells != cells {
			cells = actualCells
			vals, scale = trafficWindow(m, cells)
			label = "≤" + tui.RateShort(scale) + " · 120s"
		}
		spark := tui.Braille(vals, scale, cells, 1)
		sparkWidget := ""
		if len(spark) > 0 {
			sparkWidget = tui.StBorder.Render("[") + spark[0] + tui.StBorder.Render("]")
		}
		rows = append(rows, tui.Row("Traffic", sparkWidget+" "+tui.StMuted.Render(label)))
	}
	return append(rows, tui.Row("Status", status))
}

func isHostname(s string) bool {
	return s != "" && strings.Contains(s, ".") && !strings.ContainsAny(s, " \t[]")
}

func trafficWindow(m *tui.Model, cells int) ([]float64, float64) {
	vals := tui.Resample(m.NetSamples(), m.Now(), tui.GraphWindow, max(cells, 1)*2)
	return vals, tui.GraphScale(vals)
}
