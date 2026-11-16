package addons

import (
	"context"
	"fmt"
	"strconv"

	tea "charm.land/bubbletea/v2"

	"github.com/CeeSmag/dashygotui/modal"
	"github.com/CeeSmag/dashygotui/text"

	"cloudvault/internal/dashboard"
)

// [10] Storage Limits: how much of the disk CloudVault may fill. Max Storage
// uses the free disk space minus the reserve; a storage limit caps the folder;
// the reserve is always left free. A value out of range offers the nearest
// allowed one, and a limit below what is stored asks first. Saving restarts a
// running server, which reads the limits when it starts.
var storagelimitsOpt = dashboard.Option{
	Label: "Storage Limits",
	Badge: storagelimitsBadge,
	Modal: func(c *dashboard.Ctx) dashboard.Modal {
		set := c.State().Snap.Settings
		cursor, limitBadge, maxBadge := 0, "[Set...]", "[current]"
		if set.StorageLimitMB > 0 {
			cursor, limitBadge, maxBadge = 1, "["+storagelimitsMB(set.StorageLimitMB)+"]", ""
		}
		return &modal.Choice[dashboard.State]{
			Title: "Storage Limits",
			Help: "Decides how much of the disk CloudVault may fill. When there is no room left, uploads, copies and saves are refused with \"storage is full\"; " +
				"files already stored are never deleted. A file of any size is accepted while it fits.",
			Intro: func(c *dashboard.Ctx, inner int) []string {
				set := c.State().Snap.Settings
				if !set.Disk.Readable {
					return nil
				}
				line := text.Bytes(set.Disk.FreeBytes) + " free on the disk"
				if set.Vault.Ready {
					line += " - " + text.Bytes(set.Vault.UsedBytes()) + " stored - " + text.Bytes(set.RoomBytes) + " left"
				}
				return []string{c.Theme().Muted.Render(text.Trunc(line, inner))}
			},
			Items: []modal.Item{
				{Label: "Max Storage", Badge: maxBadge, Detail: "Use the free disk space, minus the reserve"},
				{Label: "Storage Limit...", Badge: limitBadge, Detail: "A fixed cap on the storage folder, at least 500 MB"},
				{Label: "Reserve Limit...", Badge: "[" + storagelimitsMB(set.DiskReserveMB) + "]", Detail: "Disk space always kept free, at least 500 MB"},
			},
			Cursor: cursor,
			OnSelect: func(c *dashboard.Ctx, i int) tea.Cmd {
				switch i {
				case 0:
					if c.State().Snap.Settings.StorageLimitMB == 0 {
						c.Flash("Max Storage is already in use.")
						return nil
					}
					return storagelimitsSave(c, "storage_limit", 0)
				case 1:
					c.OpenModal(storagelimitsEdit(c, false, ""))
				default:
					c.OpenModal(storagelimitsEdit(c, true, ""))
				}
				return nil
			},
		}
	},
}

// storagelimitsBadge is the mode, amber when less than 5% of the room is
// left, red when there is none, and marked while a saved value waits for a
// restart.
func storagelimitsBadge(c *dashboard.Ctx) string {
	th, s := c.Theme(), c.State().Snap
	set := s.Settings
	label := "Max " + th.G.Dot + " " + storagelimitsMB(set.DiskReserveMB) + " reserve"
	total := set.Disk.FreeBytes
	if set.StorageLimitMB > 0 {
		label, total = storagelimitsMB(set.StorageLimitMB)+" limit", set.StorageLimitMB<<20
	}
	badge := th.White.Render("[" + label + "]")
	switch {
	case set.RoomBytes < 0:
	case set.RoomBytes == 0:
		badge = th.Red.Render("[" + label + " " + th.G.Dot + " FULL]")
	case total > 0 && set.RoomBytes*20 < total:
		badge = th.Amber.Render("[" + label + " " + th.G.Dot + " " + text.Bytes(set.RoomBytes) + " left]")
	}
	if s.Service.Pending.StorageLimit || s.Service.Pending.DiskReserve {
		badge += " " + th.Amber.Render("[not applied]")
	}
	return badge
}

// storagelimitsMB writes a size in MB.
func storagelimitsMB(mb int64) string { return text.Bytes(mb << 20) }

// storagelimitsEdit is the editor for the storage limit, or the reserve.
func storagelimitsEdit(c *dashboard.Ctx, reserve bool, typed string) dashboard.Modal {
	set := c.State().Snap.Settings
	title, current := "Storage Limit", "Max Storage (no limit)"
	help := "The most the storage folder may hold, its files and its trash together, e.g. 20GB or 500MB. " +
		"When it is reached the server refuses new files with \"storage is full\"; nothing is deleted."
	if set.StorageLimitMB > 0 {
		current = storagelimitsMB(set.StorageLimitMB)
	}
	if reserve {
		title, current = "Reserve Limit", storagelimitsMB(set.DiskReserveMB)
		help = "Disk space CloudVault always leaves free, so the system keeps working when the storage is full, e.g. 1GB."
	}
	if l, err := c.State().Settings.Limits(); err != nil {
		help += " The free disk space cannot be read right now, so a new value cannot be checked."
	} else {
		help += " " + text.Bytes(l.FreeBytes) + " free on the disk"
		if l.UsedBytes >= 0 {
			help += ", " + text.Bytes(l.UsedBytes) + " stored (files and trash)"
		}
		hi := l.LimitMaxMB
		if reserve {
			hi = l.ReserveMax
		}
		help += ". Allowed now: " + storagelimitsRange(l.MinMB, hi) + "."
	}
	help += " Saving restarts the server."
	check := c.State().Settings.CheckStorageLimit
	if reserve {
		check = c.State().Settings.CheckReserve
	}
	return &modal.Edit[dashboard.State]{
		Title:    title,
		Current:  current,
		Initial:  typed,
		Help:     help,
		Validate: func(v string) error { _, err := check(v); return err },
		Submit: func(c *dashboard.Ctx, v string) tea.Cmd {
			sc, err := check(v)
			switch {
			case err != nil:
				c.FlashError(err.Error())
				return nil
			case sc.Unchanged:
				c.Flash("Nothing was changed.")
				return nil
			case sc.OutOfRange:
				storagelimitsOutOfRange(c, reserve, v, sc)
				return nil
			}
			return storagelimitsConfirm(c, reserve, sc)
		},
	}
}

// storagelimitsRange is "500 MB - 20.0 GB", or says nothing fits.
func storagelimitsRange(lo, hi int64) string {
	if hi < lo {
		return "nothing fits right now"
	}
	return storagelimitsMB(lo) + " - " + storagelimitsMB(hi)
}

// storagelimitsOutOfRange explains a value outside what is allowed and
// offers the nearest one; Back returns to the editor with what was typed.
func storagelimitsOutOfRange(c *dashboard.Ctx, reserve bool, typed string, sc dashboard.SpaceCheck) {
	back := func(c *dashboard.Ctx) tea.Cmd { c.OpenModal(storagelimitsEdit(c, reserve, typed)); return nil }
	title := "Storage Limit Out of Range"
	name := "storage limit"
	if reserve {
		title, name = "Reserve Limit Out of Range", "reserve"
	}
	if !sc.Fits {
		last := "Free some disk space first. Your current setting is unchanged."
		if !reserve {
			last = "Free some disk space first, or choose [1] Max Storage. Your current setting is unchanged."
		}
		c.OpenModal(&modal.Confirm[dashboard.State]{
			Title: title,
			Lines: []string{
				fmt.Sprintf("No %s fits on this disk right now.", name), "",
				fmt.Sprintf("It must be at least %s, and the disk allows at most %s (%s).", storagelimitsMB(sc.MinMB), storagelimitsMB(max(sc.MaxMB, 0)), sc.Reason), "",
				last,
			},
			Accept: "Back", OnAccept: back, OnCancel: back,
		})
		return
	}
	why := fmt.Sprintf("It cannot be lower than %s.", storagelimitsMB(sc.MinMB))
	if sc.MB > sc.MaxMB {
		why = fmt.Sprintf("It cannot be more than %s right now: %s.", storagelimitsMB(sc.MaxMB), sc.Reason)
	}
	nearest := sc
	nearest.MB, nearest.OutOfRange = sc.NearestMB, false
	nearest.BelowUsed = !reserve && sc.UsedBytes >= 0 && sc.UsedBytes >= sc.NearestMB<<20
	c.OpenModal(&modal.Confirm[dashboard.State]{
		Title: title,
		Lines: []string{
			fmt.Sprintf("%s is outside what the %s allows.", storagelimitsMB(sc.MB), name), "",
			why,
			fmt.Sprintf("Allowed now: %s.", storagelimitsRange(sc.MinMB, sc.MaxMB)),
		},
		Accept:   "Use " + storagelimitsMB(sc.NearestMB),
		OnAccept: func(c *dashboard.Ctx) tea.Cmd { return storagelimitsConfirm(c, reserve, nearest) },
		OnCancel: back,
	})
}

// storagelimitsConfirm saves an allowed value, asking first when a limit is
// below what is stored, or a reserve leaves less than the current limit.
func storagelimitsConfirm(c *dashboard.Ctx, reserve bool, sc dashboard.SpaceCheck) tea.Cmd {
	tag := "storage_limit"
	if reserve {
		tag = "disk_reserve"
	}
	switch {
	case !reserve && sc.BelowUsed:
		c.OpenModal(&modal.Confirm[dashboard.State]{
			Title: "Storage Limit Below What Is Stored",
			Lines: []string{
				fmt.Sprintf("The folder already holds %s, more than %s.", text.Bytes(sc.UsedBytes), storagelimitsMB(sc.MB)), "",
				"Nothing is deleted, but no new file is accepted until you delete files or empty the trash below the limit.",
			},
			Accept:   "Save " + storagelimitsMB(sc.MB),
			OnAccept: func(c *dashboard.Ctx) tea.Cmd { return storagelimitsSave(c, tag, sc.MB) },
		})
		return nil
	case reserve && sc.LimitSqueezed:
		c.OpenModal(&modal.Confirm[dashboard.State]{
			Title: "Storage Limit No Longer Fits",
			Lines: []string{
				fmt.Sprintf("With a %s reserve the disk can give the storage folder at most %s, less than its %s limit.",
					storagelimitsMB(sc.MB), storagelimitsMB(sc.LimitMaxMB), storagelimitsMB(sc.LimitMB)), "",
				"The limit is kept, but uploads stop when the disk is down to the reserve. Lower it with [2] Storage Limit.",
			},
			Accept:   "Save " + storagelimitsMB(sc.MB),
			OnAccept: func(c *dashboard.Ctx) tea.Cmd { return storagelimitsSave(c, tag, sc.MB) },
		})
		return nil
	}
	return storagelimitsSave(c, tag, sc.MB)
}

// storagelimitsSave saves a limit (tag storage_limit) or reserve, in MB.
func storagelimitsSave(c *dashboard.Ctx, tag string, mb int64) tea.Cmd {
	set, value := c.State().Settings, strconv.FormatInt(mb, 10)
	save, pending := set.SetStorageLimit, "Saving the storage limit..."
	if tag == "disk_reserve" {
		save, pending = set.SetDiskReserve, "Saving the reserve..."
	}
	return c.RunTask(tag, pending, func(ctx context.Context) (string, error) { return save(ctx, value) })
}
