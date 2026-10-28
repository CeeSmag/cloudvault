package addons

// Built-in CloudVault add-ons, options, modals, and sub-pages for the TUI engine.
//
// Importing cloudvault/internal/tui/addons registers Install with the TUI
// engine so every dashboard model receives all setup steps, quick actions,
// settings, universal theme controls, pop-up modals, and sub-views without the
// engine in internal/tui depending on this package.

import "cloudvault/internal/tui"

func init() {
	tui.RegisterPluginInstaller(Install)
}

// Install attaches all CloudVault pages, add-ons, section builders, sub-views,
// keyboard shortcuts, and lifecycle hooks to m.
func Install(m *tui.Model) {
	// Application window title & top header
	m.SetWindowTitle("CloudVault")
	m.RegisterHeaderBuilder(BuildCloudVaultHeader)

	// Settings that require restarting a running server on save
	m.RegisterRestartSettings(
		tui.SetStorageLimit,
		tui.SetDiskReserve,
		tui.SetIgnoreJunk,
		tui.SetHardwareAccel,
		tui.SetUploadWorkers,
	)

	// Dashboard sections
	m.RegisterTabBadge("setup", func(m *tui.Model) string {
		if steps := SetupSteps(m); steps != nil {
			return SetupBadge(steps)
		}
		return ""
	})
	m.RegisterSectionBuilder("setup", BuildSetupSection)
	m.RegisterSectionBuilder("actions", BuildActionsSection)
	m.RegisterSectionBuilder("settings", BuildSettingsSection)
	m.RegisterSectionBuilder("theme", BuildThemeSection)

	// Dashboard pages
	m.RegisterPage(CloudVaultPages(m)...)

	// Sub-page views
	m.RegisterSubView(tui.ViewNet, NetSubView{})
	m.RegisterSubView(tui.ViewTS, TSSubView{})
	m.RegisterSubView(tui.ViewDiag, DiagSubView{})
	m.RegisterSubView(tui.ViewLogs, TextPageSubView{})
	m.RegisterSubView(tui.ViewStreams, TextPageSubView{})

	// Global Ctrl+Q and invalid-key hint
	m.RegisterCtrlQ(OpenStop)
	m.RegisterInvalidKeyHint(InvalidHint)

	// Dashboard letter shortcuts
	m.RegisterShortcut("s", StartServer)
	m.RegisterShortcut("t", func(m *tui.Model) Cmd { m.SetView(tui.ViewTS); return nil })
	m.RegisterShortcut("o", OpenWeb)
	m.RegisterShortcut("r", RestartServer)
	m.RegisterShortcut("x", StopServer)
	m.RegisterShortcut("d", func(m *tui.Model) Cmd { m.SetView(tui.ViewDiag); return nil })
	m.RegisterShortcut("l", func(m *tui.Model) Cmd { return m.FollowJournal() })

	// Background tick and post-result hooks
	m.RegisterTickHook(TrackLogin)
	m.RegisterResultHook(HandleDangerResult)
}
