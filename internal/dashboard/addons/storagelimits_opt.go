package addons

import (
	"context"

	"github.com/CeeSmag/dashygotui"
	"github.com/CeeSmag/dashygotui/modal"
	"github.com/CeeSmag/dashygotui/text"

	"cloudvault/internal/dashboard"
)

// [10] Storage Limits: how much of the disk CloudVault may fill. Max Storage
// uses the free disk space minus the reserve; a storage limit caps the folder.
// Saving restarts a running server, which reads the limits when it starts.
var storagelimitsOpt = dashboard.Option{
	ID: "storagelimits", Label: "Storage Limits",
	Status: storagelimitsStatus,
	Modal: func(c *dashboard.Ctx) dashboard.Modal {
		s, cursor := c.State(), 0
		if s.Snap.Settings.StorageLimitMB > 0 {
			cursor = 1
		}
		return &modal.Choice[dashboard.State]{
			Title: "Storage Limits",
			Badge: func(c *dashboard.Ctx) string { return c.StatusBadge(storagelimitsStatus(c.State())) },
			Help: "Decides how much of the disk CloudVault may fill. When there is no room left, uploads, copies and saves are refused with \"storage is full\"; " +
				"files already stored are never deleted. Saving restarts the server.",
			Items: []modal.Item{
				{Label: "Max Storage", Detail: "Use the free disk space, minus the reserve"},
				{Label: "Storage Limit...", Detail: "A fixed cap on its files and its trash, at least 500 MB"},
				{Label: "Reserve Limit...", Detail: "Disk space always kept free, at least 500 MB: " + storagelimitsMB(s.Snap.Settings.DiskReserveMB) + " now"},
			},
			Cursor:  cursor,
			Pending: "Saving the storage limit...",
			Ask: func(c *dashboard.Ctx, i int) dashboard.Modal {
				switch i {
				case 1:
					return storagelimitsEdit("Storage Limit", false, c.State().Settings.SetStorageLimit)
				case 2:
					return storagelimitsEdit("Reserve Limit", true, c.State().Settings.SetDiskReserve)
				}
				return nil
			},
			Save: func(ctx context.Context, _ int) (string, error) { return s.Settings.SetStorageLimit(ctx, "0") },
		}
	},
}

// storagelimitsEdit asks for a size. One that does not fit the disk is refused beside
// what was typed; one that stops uploads is a question first.
func storagelimitsEdit(title string, reserve bool, save func(context.Context, string) (string, error)) dashboard.Modal {
	return &modal.Edit[dashboard.State]{
		Title: title, Help: "A size such as 20GB or 500MB. Saving restarts the server.", Pending: "Saving the " + title + "...",
		Ask: func(c *dashboard.Ctx, size string) dashboard.Modal {
			if warning := c.State().Snap.Settings.LimitWarning(reserve, size); warning != "" {
				return &modal.Confirm[dashboard.State]{Title: title, Lines: []string{warning}, Accept: "Save it"}
			}
			return nil
		},
		Save: save,
	}
}

// storagelimitsStatus is the limit, and before it what is wrong: no room, or less than 5% of it.
func storagelimitsStatus(s dashboard.State) dashygotui.Status {
	set, waits := s.Snap.Settings, s.Snap.Service.Pending
	label, total := "Max, "+storagelimitsMB(set.DiskReserveMB)+" reserve", set.Disk.FreeBytes
	if set.StorageLimitMB > 0 {
		label, total = storagelimitsMB(set.StorageLimitMB)+" limit", set.StorageLimitMB<<20
	}
	st := s.Applied(label, waits.StorageLimit || waits.DiskReserve)
	switch {
	case set.RoomBytes == 0:
		return dashygotui.Status{Tone: dashygotui.ToneDanger, Text: "FULL, " + st.Text}
	case set.RoomBytes > 0 && set.RoomBytes*20 < total:
		return dashygotui.Status{Tone: dashygotui.ToneWarn, Text: text.Bytes(set.RoomBytes) + " left, " + st.Text}
	}
	return st
}

func storagelimitsMB(mb int64) string { return text.Bytes(mb << 20) }
