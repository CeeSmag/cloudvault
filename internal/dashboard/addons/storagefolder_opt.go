package addons

import (
	"context"
	"os"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/CeeSmag/dashygotui"
	"github.com/CeeSmag/dashygotui/modal"
	"github.com/CeeSmag/dashygotui/stdaddons"
	"github.com/CeeSmag/dashygotui/text"

	"cloudvault/internal/dashboard"
)

// [2] Files Folder: the disks of this computer with their free room, or any folder.
var storagefolderOpt = dashboard.Option{
	ID: "folder", Label: "Files Folder",
	Help:   "Where on this computer, or on which drive, your cloud keeps your photos and everything else you upload (storage). There is no second copy: for a backup, copy this folder.",
	Status: func(s dashboard.State) dashygotui.Status { return s.Step(s.Snap.Setup.Storage) },
	Modal: func(c *dashboard.Ctx) dashboard.Modal {
		s, help := c.State(), "CloudVault makes the folder if it is not there. Files that are elsewhere now are not moved."
		if gone := s.Snap.Service.StorageGone; gone != "" {
			help = strings.ReplaceAll(gone, " ({row:folder})", " below")
		}
		places, items, first := s.Settings.StoragePlaces(), []modal.Item{}, s.Snap.Setup.Storage.IsTodo()
		for _, p := range places {
			items = append(items, modal.Item{Label: p.Name, Badge: c.Badge(text.Bytes(p.FreeBytes) + " free"), Detail: p.Path})
		}
		now := slices.IndexFunc(places, func(p dashboard.Place) bool { return p.Path == s.Snap.Service.StorageDir })
		if first {
			now = 0
		} else if now < 0 {
			now = len(places)
		}
		return &modal.Choice[dashboard.State]{
			Title: "Where Shall the Files Go?", Help: help, Cursor: now,
			Items: append(items, modal.Item{Label: "Another folder...", Detail: "Look through the folders of this computer"}),
			Ask: func(c *dashboard.Ctx, i int) dashboard.Modal {
				if i == len(places) || first && !places[i].AsksRoot {
					return nil
				}
				return storagefolderQuestion(c, places[i])
			},
			OnSelect: func(c *dashboard.Ctx, i int) tea.Cmd {
				if i == len(places) {
					_ = c.OpenView(storagefolderView.ID) // it is in the map
					return nil
				}
				return storagefolderSave(c, places[i])
			},
		}
	},
}

// storagefolderView is Another Folder. It always asks before saving, because one key
// selects a folder.
var storagefolderView = stdaddons.DirBrowser[dashboard.State]{
	ID: "folder.browse", Title: "Files Folder",
	Start: func(c *dashboard.Ctx) string {
		set := c.State().Snap.Settings
		if fi, err := os.Stat(set.StorageDir); err == nil && fi.IsDir() {
			return set.StorageDir
		}
		return set.Home
	},
	Ask: func(c *dashboard.Ctx, path string) dashboard.Modal {
		return storagefolderQuestion(c, dashboard.Place{Path: path})
	},
	OnSelect: func(c *dashboard.Ctx, path string) tea.Cmd {
		return storagefolderSave(c, dashboard.Place{Path: path})
	},
}

func storagefolderQuestion(c *dashboard.Ctx, p dashboard.Place) dashboard.Modal {
	lines, s := []string{p.Path}, c.State().Snap
	if p.AsksRoot {
		lines = append(lines, "", "You may not write on this disk. CloudVault makes this one folder on it, for you, and needs the password of this computer for that.")
	}
	if s.Service.Installed {
		lines = append(lines, "", "Your files go here once your cloud has restarted.")
	}
	if old := s.Service.StorageDir; !s.Setup.Storage.IsTodo() && old != "" && old != p.Path { // absolute, as the path is
		lines = append(lines, "", "Files in the current folder are not moved:", old)
	}
	return &modal.Confirm[dashboard.State]{Title: "Use This Folder?", Lines: lines, Accept: "Use it"}
}

func storagefolderSave(c *dashboard.Ctx, p dashboard.Place) tea.Cmd {
	s := c.State()
	save := func(ctx context.Context) (string, error) { return s.Settings.SetStorageFolder(ctx, p.Path) }
	if p.AsksRoot {
		save = s.Privileged("folder", func(ctx context.Context) (string, error) { return s.Settings.MakeStorageFolder(ctx, p.Path) })
	}
	return c.RunTask("set_storage_folder", "Saving the folder...", save, func(c *dashboard.Ctx, res dashygotui.TaskResult) tea.Cmd {
		if res.Err != nil {
			return nil
		}
		return s.RestartNow(c, "folder")
	})
}
