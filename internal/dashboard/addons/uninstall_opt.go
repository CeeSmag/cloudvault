package addons

import (
	tea "charm.land/bubbletea/v2"

	"github.com/CeeSmag/dashygotui/modal"

	"cloudvault/internal/dashboard"
)

// [99] Uninstall CloudVault: the dashboard closes, and the uninstaller runs in the normal terminal.
var uninstallOpt = dashboard.Option{
	Label: "Uninstall CloudVault",
	Help:  "Removes the binary, the systemd service and the configuration. Asks first whether to keep the storage directory.",
	Modal: func(c *dashboard.Ctx) dashboard.Modal {
		set := c.State().Snap.Settings
		return &modal.Typed[dashboard.State]{
			Title: "Uninstall CloudVault?",
			Lines: []string{
				"Removes the binary, the systemd service, the configuration and the Tailscale identity.",
				"",
				"The storage directory " + set.StorageDir + " is not deleted yet. The next question is whether to keep it.",
			},
			Word: "uninstall", Prompt: "Type uninstall and press Enter:",
			OnConfirm: func(c *dashboard.Ctx) tea.Cmd {
				folder := c.State().Snap.Settings.StorageDir
				c.PushModal(&modal.Typed[dashboard.State]{
					Title: "Keep the Storage Directory?",
					Lines: []string{"Storage directory: " + folder + ". Press Enter to keep it with all files.", "", "Type delete-storage to permanently delete this directory and everything in it."},
					Word:  "delete-storage", Prompt: "Press Enter to keep the files:",
					OnConfirm: func(c *dashboard.Ctx) tea.Cmd { return c.Quit("uninstall", folder) },
					OnEmpty:   func(c *dashboard.Ctx) tea.Cmd { return c.Quit("uninstall", "") },
				})
				return nil
			},
		}
	},
}
