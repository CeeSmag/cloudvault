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
		s := c.State()
		if s.Snap.Service.Pending.StorageDir && s.Snap.Setup.Storage.IsDone() {
			return c.Theme().Amber.Render("[! not applied]") // beside the folder there is no room for it at 80 columns
		}
		return s.StepBadge(c, s.Snap.Setup.Storage)
	},
	Start: func(c *dashboard.Ctx) string {
		if gone := c.State().Snap.Service.StorageGone; gone != "" {
			c.OpenModal(&modal.Notice[dashboard.State]{Title: "Is the Disk Connected?", Lines: []string{gone}})
		}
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
