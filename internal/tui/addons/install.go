package addons

// Built-in CloudVault add-ons, options, modals, and sub-pages for the TUI engine.
//
// Each option/feature file in internal/tui/addons is self-contained and
// registers its own options, modals, sub-views, shortcuts, restart settings,
// and lifecycle hooks via RegisterAddonInstaller in its init() function.

import (
	"sync"

	"cloudvault/internal/tui"
)

var (
	addonInstallersMu sync.RWMutex
	addonInstallers   []func(*tui.Model)
)

// RegisterAddonInstaller registers a self-contained add-on installer to run
// whenever Install attaches add-ons to a dashboard Model.
func RegisterAddonInstaller(fn func(*tui.Model)) {
	if fn == nil {
		return
	}
	addonInstallersMu.Lock()
	defer addonInstallersMu.Unlock()
	addonInstallers = append(addonInstallers, fn)
}

func init() {
	tui.RegisterPluginInstaller(Install)
}

// Install attaches the CloudVault dashboard shell (window title, header, pages,
// global Ctrl+Q / invalid-key handlers) and runs every self-contained add-on
// installer registered by the files in this package.
func Install(m *tui.Model) {
	m.SetWindowTitle("CloudVault")
	m.RegisterHeaderBuilder(BuildCloudVaultHeader)
	m.RegisterServiceOnlineChecker(func(m *tui.Model) bool {
		s := m.Snap()
		return s.CVOnline && s.Sys.Active
	})
	m.RegisterPage(CloudVaultPages(m)...)
	m.RegisterCtrlQ(OpenStop)
	m.RegisterInvalidKeyHint(InvalidHint)

	addonInstallersMu.RLock()
	list := append(([]func(*tui.Model))(nil), addonInstallers...)
	addonInstallersMu.RUnlock()
	for _, fn := range list {
		fn(m)
	}
}
