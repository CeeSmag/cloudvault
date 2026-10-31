package addons

import (
	"fmt"
	"strings"

	"cloudvault/internal/tui"
)

func init() {
	RegisterAddonInstaller(func(m *tui.Model) {
		m.RegisterSectionBuilder("ts_status", BuildTSStatusSection)
	})
}

// BuildTSStatusSection builds the Tailscale status live telemetry panel.
func BuildTSStatusSection(m *tui.Model) tui.Section {
	return tui.NewCustomSection(
		"ts_status",
		"Tailscale status",
		TSBadge(m),
		"wireguard mesh",
		tui.StatusPanelH,
		renderTSStatus,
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

func renderTSStatus(m *tui.Model, innerW, innerH int) []string {
	if m == nil {
		return nil
	}
	return tsStatusLines(m, innerW)
}

func tsStatusLines(m *tui.Model, inner int) []string {
	s := m.Snap()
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
	switch {
	case s.TS.ActivePeersCount > 0:
		activeStr := strings.Join(s.TS.ActivePeersList, ", ")
		if activeStr != "" {
			peers = fmt.Sprintf("%s (%s) · %s",
				tui.StGreen.Render(fmt.Sprintf("%d connected", s.TS.ActivePeersCount)),
				activeStr,
				tui.StMuted.Render(fmt.Sprintf("%d on tailnet", s.TS.PeersCount)),
			)
		} else {
			peers = fmt.Sprintf("%s · %s",
				tui.StGreen.Render(fmt.Sprintf("%d connected", s.TS.ActivePeersCount)),
				tui.StMuted.Render(fmt.Sprintf("%d on tailnet", s.TS.PeersCount)),
			)
		}
	case s.TS.PeersCount > 0:
		onlineStr := strings.Join(s.TS.PeersList, ", ")
		if onlineStr != "" {
			peers = fmt.Sprintf("0 connected · %s",
				tui.StMuted.Render(fmt.Sprintf("%d online on tailnet: %s", s.TS.PeersCount, onlineStr)),
			)
		} else {
			peers = fmt.Sprintf("0 connected · %s",
				tui.StMuted.Render(fmt.Sprintf("%d online on tailnet", s.TS.PeersCount)),
			)
		}
	}

	cert := tui.StRed.Render("Inactive ✗")
	if s.TS.ServeActive {
		cert = "Active " + tui.StMuted.Render("(Let's Encrypt / MagicDNS)") + " " + tui.StGreen.Render("✓")
	}

	return []string{
		tui.Row("Endpoint", endpoint),
		tui.Row("Peers", peers),
		tui.Row("SSL Cert", cert),
	}
}

func isHostname(s string) bool {
	return s != "" && strings.Contains(s, ".") && !strings.ContainsAny(s, " \t[]")
}
