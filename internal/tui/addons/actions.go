package addons

// Quick Actions add-ons (Page 2, bottom-left section):
// [7] Open Web App, [8] Restart Server, [9] Stop Server, [12] Trash, [16] Diagnostics & Logs.

import (
	tea "charm.land/bubbletea/v2"

	"cloudvault/internal/tui"
)

// BuildActionsSection constructs the Quick Actions section on Page 2.
func BuildActionsSection(_ *tui.Model) tui.Section {
	items := QuickActionOptions()
	return tui.NewSection(
		"actions",
		"Quick Actions",
		tui.CountBadge(len(items), "tools"),
		"↵ open • ←→ switch panel",
		true,
		items...,
	)
}

// QuickActionOptions returns the options in the Quick Actions section.
func QuickActionOptions() []tui.Item {
	return []tui.Item{
		tui.NewItem(7, "Open Web App", WebBadge, OpenWeb),
		tui.NewItem(8, "Restart Server", RestartBadge, RestartServer),
		tui.NewItem(9, "Stop Server", StopBadge, StopServer),
		tui.NewItem(12, "Trash", TrashSizeBadge, OpenTrash),
		tui.NewItem(16, "Diagnostics & Logs", DebugBadge, func(m *tui.Model) tea.Cmd {
			m.SetView(tui.ViewDiag)
			return nil
		}),
	}
}

// WebBadge shows the shortcut, or why the web app cannot be opened.
func WebBadge(m *tui.Model) string {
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

// DebugBadge says whether verbose logging is on.
func DebugBadge(m *tui.Model) string {
	if m.Cfg().Debug || tui.IsVerboseDebug() {
		return tui.StGreen.Render("[d · debug log ON]")
	}
	return tui.StMuted.Render("[d · debug log OFF]")
}

// OpenWeb opens the web app in the desktop browser ([7]).
func OpenWeb(m *tui.Model) tea.Cmd {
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
