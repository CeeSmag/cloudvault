package addons

// Quick Actions section ("actions") and core server actions:
// [7] Open Web App, [8] Restart Server, [9] Stop Server.
// Additional Quick Actions ([12] Trash and [16] Diagnostics & Logs) are
// registered from their own self-contained files (trash.go and diagnostics.go).

import (
	tea "charm.land/bubbletea/v2"

	"cloudvault/internal/tui"
)

func init() {
	RegisterAddonInstaller(func(m *tui.Model) {
		m.RegisterSectionBuilder("actions", BuildActionsSection)
		m.RegisterShortcut("o", OpenWeb)
		m.RegisterShortcut("r", RestartServer)
		m.RegisterShortcut("x", StopServer)
	})
}

// BuildActionsSection constructs the Quick Actions section on Page 2.
func BuildActionsSection(_ *tui.Model) tui.Section {
	items := QuickActionOptions()
	sec := tui.NewSection(
		"actions",
		"Quick Actions",
		tui.CountBadge(len(items), "tools"),
		"↵ open • ←→ switch panel",
		true,
		items...,
	)
	sec.SetItemWord("tool", "tools")
	return sec
}

// QuickActionOptions returns the core options in the Quick Actions section.
func QuickActionOptions() []tui.Item {
	return []tui.Item{
		tui.NewItem(7, "Open Web App", WebBadge, OpenWeb),
		tui.NewItem(8, "Restart Server", RestartBadge, RestartServer),
		tui.NewItem(9, "Stop Server", StopBadge, StopServer),
	}
}

// WebBadge shows the shortcut, or why the web app cannot be opened.
func WebBadge(m *tui.Model) string {
	if !m.Cfg().WebappEnabled {
		return tui.StMuted.Render("[disabled]")
	}
	if !m.Snap().CVOnline {
		return tui.StMuted.Render("[server stopped]")
	}
	return tui.StCyan.Render("[o]")
}

// RestartBadge shows [r], or [r · restart to apply] when a saved setting is waiting for a restart.
func RestartBadge(m *tui.Model) string {
	return m.RestartBadge()
}

// StopBadge shows the shortcut, or that there is nothing to stop.
func StopBadge(m *tui.Model) string {
	s := m.Snap()
	if !s.CVOnline && !s.Sys.Active {
		return tui.StMuted.Render("[already stopped]")
	}
	return tui.StAmber.Render("[x]")
}

// OpenWeb opens the web app in the desktop browser ([7]).
func OpenWeb(m *tui.Model) tea.Cmd {
	if !m.Cfg().WebappEnabled {
		m.SetFlash("The web app is disabled; enable it in Settings ([15]) first.", false, tui.FlashHint)
		return nil
	}
	return m.Do(tui.ActOpenWeb, "", "Opening the web app…")
}

// RestartServer restarts the service ([8]).
func RestartServer(m *tui.Model) tea.Cmd {
	return m.Do(tui.ActRestart, "", "Restarting CloudVault…")
}

// StopServer stops the service but leaves the dashboard open ([9]).
func StopServer(m *tui.Model) tea.Cmd {
	return m.Do(tui.ActStop, "", "Stopping CloudVault…")
}
