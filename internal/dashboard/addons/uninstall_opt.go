package addons

import (
	tea "charm.land/bubbletea/v2"

	"github.com/CeeSmag/dashygotui/modal"

	"cloudvault/internal/dashboard"
)

// [99] Uninstall CloudVault: after typing the word uninstall, and choosing
// whether to keep the stored files, the dashboard closes and the uninstaller
// runs in the normal terminal.
var uninstallOpt = dashboard.Option{
	Label: "Uninstall CloudVault",
	Badge: func(c *dashboard.Ctx) string { return c.Theme().Red.Render("[Danger]") },
	Modal: func(c *dashboard.Ctx) dashboard.Modal {
		set := c.State().Snap.Settings
		return &modal.Typed[dashboard.State]{
			Title: "Full Uninstall",
			Lines: []string{
				"This removes CloudVault from this computer.",
				"",
				"- Stops and removes the cloudvault service.",
				"- Resets the Tailscale serve settings and disconnects from the mesh.",
				"- Disables tailscaled and offers to uninstall the Tailscale package.",
				"- Removes the command links and the installed copy of the program.",
				"- Deletes " + set.ConfigFile + " and the Tailscale identity.",
				"",
				"Your files in " + set.StorageDir + " are dealt with next.",
			},
			Word:   "uninstall",
			Prompt: "Type uninstall and press Enter to confirm:",
			OnConfirm: func(c *dashboard.Ctx) tea.Cmd {
				c.OpenModal(&modal.Typed[dashboard.State]{
					Title: "Keep your files?",
					Lines: []string{
						"The storage folder is " + c.State().Snap.Settings.StorageDir + ".",
						"",
						"Press Enter to keep every file in it.",
						"Type delete-storage to delete the folder and everything in it.",
					},
					Word:      "delete-storage",
					Prompt:    "Enter keeps the files; delete-storage deletes them:",
					OnConfirm: func(c *dashboard.Ctx) tea.Cmd { return c.Quit("uninstall-delete-storage", "") },
					OnEmpty:   func(c *dashboard.Ctx) tea.Cmd { return c.Quit("uninstall", "") },
				})
				return nil
			},
		}
	},
}
