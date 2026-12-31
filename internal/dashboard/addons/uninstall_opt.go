package addons

import (
	tea "charm.land/bubbletea/v2"

	"github.com/CeeSmag/dashygotui/modal"

	"cloudvault/internal/dashboard"
)

// [99] Uninstall CloudVault: the dashboard closes, and the uninstaller runs in the normal terminal.
var uninstallOpt = dashboard.Option{
	Label: "Uninstall CloudVault",
	Help:  "Removes CloudVault from this computer. You are asked first whether your files should stay.",
	Modal: func(c *dashboard.Ctx) dashboard.Modal {
		set := c.State().Snap.Settings
		return &modal.Typed[dashboard.State]{
			Title: "Uninstall CloudVault?",
			Lines: []string{
				"This removes the program, every setting and the login for remote access from this computer.",
				"",
				"Your files in " + set.StorageDir + " are not touched yet. The next question is whether they stay.",
			},
			Word: "uninstall", Prompt: "Type uninstall and press Enter:",
			OnConfirm: func(c *dashboard.Ctx) tea.Cmd {
				folder := c.State().Snap.Settings.StorageDir
				c.PushModal(&modal.Typed[dashboard.State]{
					Title: "Keep Your Files?",
					Lines: []string{"Your files are in " + folder + ". Press Enter to keep every one of them.", "", "Type delete-storage to delete that folder and everything in it for good."},
					Word:  "delete-storage", Prompt: "Enter keeps your files:",
					OnConfirm: func(c *dashboard.Ctx) tea.Cmd { return c.Quit("uninstall", folder) },
					OnEmpty:   func(c *dashboard.Ctx) tea.Cmd { return c.Quit("uninstall", "") },
				})
				return nil
			},
		}
	},
}
