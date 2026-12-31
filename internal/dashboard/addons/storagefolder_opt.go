package addons

import (
	"context"
	"os"

	tea "charm.land/bubbletea/v2"

	"github.com/CeeSmag/dashygotui/modal"
	"github.com/CeeSmag/dashygotui/stdaddons"

	"cloudvault/internal/dashboard"
)

// [2] Choose Storage Folder: where the uploaded files are kept. It asks before
// saving, because one key selects a folder.
var storagefolderOpt = stdaddons.DirBrowser[dashboard.State]{
	Label: "Choose Storage Folder",
	ID:    "cloudvault.storagefolder",
	Badge: func(c *dashboard.Ctx) string {
		th, st := c.Theme(), c.State().Snap.Setup.Storage
		switch {
		case st.IsDone() && c.State().Snap.Service.Pending.StorageDir:
			return th.Amber.Render("[! not applied]") // beside the folder there is no room for it at 80 columns
		case st.IsDone():
			return th.Green.Render("[" + th.G.Check + " " + st.Detail + "]")
		case st.IsWrong():
			return th.Amber.Render("[! " + st.Detail + "]")
		}
		return th.Red.Render("[" + th.G.Cross + " " + st.Detail + "]")
	},
	Start: func(c *dashboard.Ctx) string {
		set := c.State().Snap.Settings
		if dir := set.StorageDir; dir != "" {
			if fi, err := os.Stat(dir); err == nil && fi.IsDir() {
				return dir
			}
		}
		return set.Home
	},
	OnSelect: func(c *dashboard.Ctx, path string) tea.Cmd {
		lines := []string{path, "", "CloudVault keeps its files here from the next restart (r)."}
		if old := c.State().Snap.Service.StorageDir; old != "" && old != path { // absolute, as path is
			lines = append(lines, "", "Files in the current folder are not moved:", old)
		}
		c.OpenModal(&modal.Confirm[dashboard.State]{
			Title:  "Use This Folder?",
			Lines:  lines,
			Accept: "Use it",
			OnAccept: func(c *dashboard.Ctx) tea.Cmd {
				return c.RunTask("set_storage_folder", "Saving the storage folder...",
					func(ctx context.Context) (string, error) {
						return c.State().Settings.SetStorageFolder(ctx, path)
					})
			},
			OnCancel: func(c *dashboard.Ctx) tea.Cmd {
				c.Flash("The storage folder is unchanged.")
				return nil
			},
		})
		return nil
	},
}
