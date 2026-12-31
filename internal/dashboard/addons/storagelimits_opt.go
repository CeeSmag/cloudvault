package addons

import (
	"context"
	"strings"

	"github.com/CeeSmag/dashygotui"
	"github.com/CeeSmag/dashygotui/modal"
	"github.com/CeeSmag/dashygotui/text"

	"cloudvault/internal/dashboard"
)

// [10] Storage Limits: how much of the disk CloudVault may fill. No limit is the
// free disk space minus the reserve; a storage limit caps the folder.
// Saving restarts a running server, which reads the limits when it starts.
var storagelimitsOpt = dashboard.Option{
	ID: "storagelimits", Label: "Storage Limits",
	Help:   storagelimitsHelp,
	Status: storagelimitsStatus,
	Modal: func(c *dashboard.Ctx) dashboard.Modal {
		s, cursor := c.State(), 0
		if s.Snap.Settings.StorageLimitMB > 0 {
			cursor = 1
		}
		return &modal.Choice[dashboard.State]{
			Title: "Storage Limits",
			Badge: func(c *dashboard.Ctx) string { return c.StatusBadge(storagelimitsStatus(c.State())) },
			Help:  storagelimitsHelp,
			Items: []modal.Item{
				{Label: "No limit", Detail: "Everything the disk has, but for what is kept free"},
				{Label: "Set a limit...", Detail: "For your files and the trash together, at least 500 MB"},
				{Label: "Keep free for the computer...", Detail: "At least 500 MB; now " + storagelimitsMB(s.Snap.Settings.DiskReserveMB)},
			},
			Cursor:  cursor,
			Pending: "Saving the limit...",
			Ask: func(c *dashboard.Ctx, i int) dashboard.Modal {
				switch i {
				case 1:
					return storagelimitsEdit("Set a Limit", false, c.State().Settings.SetStorageLimit)
				case 2:
					return storagelimitsEdit("Keep Free for the Computer", true, c.State().Settings.SetDiskReserve)
				}
				return nil
			},
			Save: func(ctx context.Context, _ int) (string, error) { return s.Settings.SetStorageLimit(ctx, "0") },
		}
	},
}

const storagelimitsHelp = "The size of your cloud: how much of the disk your files may fill, and how much always stays free for the computer. " +
	"When it is full, new uploads are refused; nothing is deleted. Saving restarts your cloud."

// storagelimitsEdit asks for a size. One that does not fit the disk is refused beside
// what was typed; one that stops uploads is a question first.
func storagelimitsEdit(title string, reserve bool, save func(context.Context, string) (string, error)) dashboard.Modal {
	return &modal.Edit[dashboard.State]{
		Title: title, Help: "A size such as 20GB or 500MB. Saving restarts your cloud.", Pending: "Saving the size...",
		Ask: func(c *dashboard.Ctx, size string) dashboard.Modal {
			if warning := c.State().Snap.Settings.LimitWarning(reserve, size); warning != "" {
				return &modal.Confirm[dashboard.State]{Title: title, Lines: []string{warning}, Accept: "Save it"}
			}
			return nil
		},
		Save: save,
	}
}

// storagelimitsStatus is the limit and what is kept free, and before them what is wrong: no
// room, or less than 5% of it.
func storagelimitsStatus(s dashboard.State) dashygotui.Status {
	set, waits := s.Snap.Settings, s.Snap.Service.Pending
	label, total := storagelimitsMB(set.DiskReserveMB)+" kept free", set.Disk.FreeBytes
	if set.StorageLimitMB > 0 {
		label, total = storagelimitsMB(set.StorageLimitMB)+", "+label, set.StorageLimitMB<<20
	}
	switch {
	case set.RoomBytes == 0:
		return dashygotui.Status{Tone: dashygotui.ToneDanger, Text: "Full"}
	case set.RoomBytes > 0 && set.RoomBytes*20 < total:
		return dashygotui.Status{Tone: dashygotui.ToneWarn, Text: text.Bytes(set.RoomBytes) + " left"}
	}
	return s.Applied(label, waits.StorageLimit || waits.DiskReserve)
}

// storagelimitsMB is short, "10 GB" and not "10.0 GB", so that at 80 columns both numbers show.
func storagelimitsMB(mb int64) string { return strings.Replace(text.Bytes(mb<<20), ".0 ", " ", 1) }
