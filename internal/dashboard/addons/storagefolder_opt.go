package addons

import (
	"context"
	"os"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/CeeSmag/dashygotui"
	"github.com/CeeSmag/dashygotui/modal"
	"github.com/CeeSmag/dashygotui/stdaddons"

	"cloudvault/internal/dashboard"
)

// [2] Choose Storage Folder. It asks before saving, because one key selects a folder.
var storagefolderOpt = stdaddons.DirBrowser[dashboard.State]{
	ID: "folder", Label: "Choose Storage Folder",
	Status: func(s dashboard.State) dashygotui.Status {
		step := s.Snap.Setup.Storage
		if step.IsDone() && s.Snap.Service.Pending.StorageDir {
			return s.Applied(step.Detail, true)
		}
		return s.Step(step)
	},
	Start: func(c *dashboard.Ctx) string {
		if gone := c.State().Snap.Service.StorageGone; gone != "" {
			c.OpenModal(&modal.Notice[dashboard.State]{Title: "Is the Disk Connected?", Lines: []string{strings.ReplaceAll(gone, "{row:folder}", "here")}})
		}
		set := c.State().Snap.Settings
		if fi, err := os.Stat(set.StorageDir); err == nil && fi.IsDir() {
			return set.StorageDir
		}
		return set.Home
	},
	Ask: func(c *dashboard.Ctx, path string) dashboard.Modal {
		lines := []string{path, "", "CloudVault keeps its files here from the next restart."}
		if old := c.State().Snap.Service.StorageDir; old != "" && old != path { // absolute, as path is
			lines = append(lines, "", "Files in the current folder are not moved:", old)
		}
		return &modal.Confirm[dashboard.State]{Title: "Use This Folder?", Lines: lines, Accept: "Use it"}
	},
	OnSelect: func(c *dashboard.Ctx, path string) tea.Cmd {
		save := c.State().Settings.SetStorageFolder
		return c.RunTask("set_storage_folder", "Saving the storage folder...", func(ctx context.Context) (string, error) { return save(ctx, path) })
	},
}
