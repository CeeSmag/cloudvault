package addons

// [10] Storage Limits add-on: how much of the disk CloudVault may fill.

import (
	"errors"
	"fmt"
	"strconv"

	tea "charm.land/bubbletea/v2"

	"cloudvault/internal/config"
	"cloudvault/internal/tui"
)

// StorageModal is the Storage Limits pop-up.
type StorageModal struct {
	Cursor int // 0 = Max Storage, 1 = Storage Limit, 2 = Reserve Limit
}

const storageChoices = 3

func (s *StorageModal) Kind() tui.ModalKind { return tui.ModalStorage }

// StorageBadge is the [10] row's badge: the mode, turning amber when less
// than 5% of the room is left and red when there is none.
func StorageBadge(m *tui.Model) string {
	cfg := m.Cfg()
	snap := m.Snap()
	label := "Max · " + config.FormatMB(cfg.DiskReserveMB) + " reserve"
	if cfg.StorageLimitMB > 0 {
		label = config.FormatMB(cfg.StorageLimitMB) + " limit"
	}
	if !snap.Ready || !snap.Vault.Ready {
		return tui.StWhite.Render("[" + label + "]")
	}
	room := m.StorageRoom()
	total := snap.Storage.FreeBytes
	if cfg.StorageLimitMB > 0 {
		total = cfg.StorageLimitMB << 20
	}
	switch {
	case room == 0:
		return tui.StRed.Render("[" + label + " · FULL]")
	case total > 0 && room*20 < total:
		return tui.StAmber.Render("[" + label + " · " + tui.Bytes(room) + " left]")
	}
	return tui.StWhite.Render("[" + label + "]")
}

// OpenStorageSettings opens the pop-up on the choice in use ([10]).
func OpenStorageSettings(m *tui.Model) tea.Cmd {
	cur := 0
	if m.Cfg().StorageLimitMB > 0 {
		cur = 1
	}
	m.OpenModal(&StorageModal{Cursor: cur})
	return nil
}

func (st *StorageModal) HandleKey(m *tui.Model, msg tea.KeyPressMsg) tea.Cmd {
	switch key := tui.KeyName(msg); key {
	case "up", "k", "shift+tab":
		st.Cursor = (st.Cursor + storageChoices - 1) % storageChoices
	case "down", "j", "tab":
		st.Cursor = (st.Cursor + 1) % storageChoices
	case "1", "2", "3":
		st.Cursor = int(key[0] - '1')
	case "esc", "q":
		m.CloseModal()
	case "enter", "space":
		switch st.Cursor {
		case 0:
			return chooseMaxStorage(m)
		case 1:
			return openStorageLimitEdit(m, "")
		default:
			return openReserveEdit(m, "")
		}
	}
	return nil
}

func chooseMaxStorage(m *tui.Model) tea.Cmd {
	m.CloseModal()
	if m.Cfg().StorageLimitMB == 0 {
		m.SetFlash("Max Storage is already in use.", false, tui.FlashHint)
		return nil
	}
	return m.Set(tui.SetStorageLimit, "0")
}

func spaceHelp(f config.SpaceFacts, err error) string {
	if err != nil {
		return "The free disk space cannot be read right now, so a new value cannot be checked."
	}
	s := tui.Bytes(f.FreeBytes) + " free on the disk"
	if f.UsedBytes >= 0 {
		s += ", " + tui.Bytes(f.UsedBytes) + " stored (files and trash)"
	}
	return s + "."
}

func rangeText(lo, hi int64) string {
	if hi < lo {
		return "nothing fits right now"
	}
	return config.FormatMB(lo) + " – " + config.FormatMB(hi)
}

func openStorageLimitEdit(m *tui.Model, typed string) tea.Cmd {
	cfg := m.Cfg()
	facts, err := m.SpaceFacts()
	help := "The most the storage folder may hold, its files and its trash together, e.g. 20GB or 500MB. " +
		"When it is reached the server refuses new files with \"storage is full\"; nothing is deleted. " + spaceHelp(facts, err)
	if err == nil {
		help += " Allowed now: " + rangeText(config.MinStorageMB, config.StorageLimitMax(cfg.DiskReserveMB, facts)) + "."
	}
	help += " Saving restarts the server."
	current := "Max Storage (no limit)"
	if cfg.StorageLimitMB > 0 {
		current = config.FormatMB(cfg.StorageLimitMB)
	}
	m.CloseModal()
	ed := &EditModal{
		Key:     tui.SetStorageLimit,
		Title:   "Storage Limit",
		Current: current,
		Help:    help,
		Submit:  submitStorageLimit,
	}
	cmd := OpenEdit(m, ed)
	ed.Input.SetValue(typed)
	ed.Input.CursorEnd()
	return cmd
}

func openReserveEdit(m *tui.Model, typed string) tea.Cmd {
	cfg := m.Cfg()
	facts, err := m.SpaceFacts()
	help := "Disk space CloudVault always leaves free, so the system keeps working when the storage is full, e.g. 1GB. " + spaceHelp(facts, err)
	if err == nil {
		help += " Allowed now: " + rangeText(config.MinStorageMB, facts.FreeBytes>>20) + "."
	}
	help += " Saving restarts the server."
	m.CloseModal()
	ed := &EditModal{
		Key:     tui.SetDiskReserve,
		Title:   "Reserve Limit",
		Current: config.FormatMB(cfg.DiskReserveMB),
		Help:    help,
		Submit:  submitReserve,
	}
	cmd := OpenEdit(m, ed)
	ed.Input.SetValue(typed)
	ed.Input.CursorEnd()
	return cmd
}

func submitStorageLimit(m *tui.Model, value string) tea.Cmd {
	ed, _ := m.ActiveModal().(*EditModal)
	if value == "" {
		m.CloseModal()
		m.SetFlash("Nothing was changed.", false, tui.FlashHint)
		return nil
	}
	mb, err := config.ParseSizeMB(value)
	if err != nil {
		if ed != nil {
			ed.Err = err.Error()
		}
		return nil
	}
	if mb == m.Cfg().StorageLimitMB {
		m.CloseModal()
		m.SetFlash("Nothing was changed.", false, tui.FlashHint)
		return nil
	}
	facts, err := m.SpaceFacts()
	if err != nil {
		if ed != nil {
			ed.Err = "The free disk space cannot be read, so the limit cannot be checked: " + tui.OneLine(err.Error())
		}
		return nil
	}
	var re *config.RangeError
	if err := config.CheckStorageLimit(mb, m.Cfg().DiskReserveMB, facts); errors.As(err, &re) {
		return warnOutOfRange(m, re, value, facts)
	} else if err != nil {
		if ed != nil {
			ed.Err = err.Error()
		}
		return nil
	}
	return saveStorageLimit(m, mb, facts)
}

func saveStorageLimit(m *tui.Model, mb int64, facts config.SpaceFacts) tea.Cmd {
	if config.LimitBelowUsed(mb, facts) {
		m.CloseModal()
		return OpenConfirm(m, &ConfirmModal{
			Title: "Storage Limit Below What Is Stored",
			Lines: []string{
				tui.StAmber.Render(fmt.Sprintf("The folder already holds %s, more than %s.", tui.Bytes(facts.UsedBytes), config.FormatMB(mb))),
				"",
				"Nothing is deleted, but no new file is accepted until you delete files or empty the trash below the limit.",
			},
			Accept: "Save " + config.FormatMB(mb),
			Action: func(m *tui.Model) tea.Cmd { return m.Set(tui.SetStorageLimit, strconv.FormatInt(mb, 10)) },
		})
	}
	if ed, ok := m.ActiveModal().(*EditModal); ok && ed != nil {
		ed.Token = m.Token() + 1
	}
	return m.Set(tui.SetStorageLimit, strconv.FormatInt(mb, 10))
}

func submitReserve(m *tui.Model, value string) tea.Cmd {
	ed, _ := m.ActiveModal().(*EditModal)
	if value == "" {
		m.CloseModal()
		m.SetFlash("Nothing was changed.", false, tui.FlashHint)
		return nil
	}
	mb, err := config.ParseSizeMB(value)
	if err != nil {
		if ed != nil {
			ed.Err = err.Error()
		}
		return nil
	}
	if mb == m.Cfg().DiskReserveMB {
		m.CloseModal()
		m.SetFlash("Nothing was changed.", false, tui.FlashHint)
		return nil
	}
	facts, err := m.SpaceFacts()
	if err != nil {
		if ed != nil {
			ed.Err = "The free disk space cannot be read, so the reserve cannot be checked: " + tui.OneLine(err.Error())
		}
		return nil
	}
	var re *config.RangeError
	if err := config.CheckReserve(mb, facts); errors.As(err, &re) {
		return warnOutOfRange(m, re, value, facts)
	} else if err != nil {
		if ed != nil {
			ed.Err = err.Error()
		}
		return nil
	}
	return saveReserve(m, mb, facts)
}

func saveReserve(m *tui.Model, mb int64, facts config.SpaceFacts) tea.Cmd {
	if limit := m.Cfg().StorageLimitMB; limit > 0 {
		if hi := config.StorageLimitMax(mb, facts); limit > hi {
			m.CloseModal()
			return OpenConfirm(m, &ConfirmModal{
				Title: "Storage Limit No Longer Fits",
				Lines: []string{
					tui.StAmber.Render(fmt.Sprintf("With a %s reserve the disk can give the storage folder at most %s, less than its %s limit.",
						config.FormatMB(mb), config.FormatMB(max(hi, 0)), config.FormatMB(limit))),
					"",
					"The limit is kept, but uploads stop when the disk is down to the reserve. Lower it with [2] Storage Limit.",
				},
				Accept: "Save " + config.FormatMB(mb),
				Action: func(m *tui.Model) tea.Cmd { return m.Set(tui.SetDiskReserve, strconv.FormatInt(mb, 10)) },
			})
		}
	}
	if ed, ok := m.ActiveModal().(*EditModal); ok && ed != nil {
		ed.Token = m.Token() + 1
	}
	return m.Set(tui.SetDiskReserve, strconv.FormatInt(mb, 10))
}

func warnOutOfRange(m *tui.Model, re *config.RangeError, typed string, facts config.SpaceFacts) tea.Cmd {
	back := func(m *tui.Model) tea.Cmd {
		if re.What == "reserve" {
			return openReserveEdit(m, typed)
		}
		return openStorageLimitEdit(m, typed)
	}
	m.CloseModal()
	title := "Storage Limit Out of Range"
	if re.What == "reserve" {
		title = "Reserve Limit Out of Range"
	}
	if !re.Fits() {
		lines := []string{
			tui.StRed.Render(fmt.Sprintf("No %s fits on this disk right now.", re.What)),
			"",
			fmt.Sprintf("It must be at least %s, and the disk allows at most %s (%s).", config.FormatMB(re.Min), config.FormatMB(max(re.Max, 0)), re.Reason),
			"",
			"Free some disk space first. Your current setting is unchanged.",
		}
		if re.What == "storage limit" {
			lines[len(lines)-1] = "Free some disk space first, or choose [1] Max Storage. Your current setting is unchanged."
		}
		return OpenConfirm(m, &ConfirmModal{Title: title, Lines: lines, Accept: "Back", Action: back, Cancel: back})
	}
	nearest := re.Nearest()
	why := fmt.Sprintf("It cannot be lower than %s.", config.FormatMB(re.Min))
	if re.Value > re.Max {
		why = fmt.Sprintf("It cannot be more than %s right now: %s.", config.FormatMB(re.Max), re.Reason)
	}
	return OpenConfirm(m, &ConfirmModal{
		Title: title,
		Lines: []string{
			tui.StAmber.Render(fmt.Sprintf("%s is outside what the %s allows.", config.FormatMB(re.Value), re.What)),
			"",
			why,
			fmt.Sprintf("Allowed now: %s.", rangeText(re.Min, re.Max)),
		},
		Accept: "Use " + config.FormatMB(nearest),
		Action: func(m *tui.Model) tea.Cmd {
			if re.What == "reserve" {
				return saveReserve(m, nearest, facts)
			}
			return saveStorageLimit(m, nearest, facts)
		},
		Cancel: back,
	})
}

func (st *StorageModal) Render(m *tui.Model, cols, rows int) []string {
	w := tui.ModalWidth(cols, 72)
	inner := max(w-4, 1)
	cfg := m.Cfg()
	snap := m.Snap()
	limit, reserve := cfg.StorageLimitMB, cfg.DiskReserveMB

	choice := func(num int, label, badge, detail string, selected bool) []string {
		mark := "  "
		if selected {
			mark = tui.StKey.Render("❯") + " "
			label = tui.StWhite.Render(label)
		}
		line := mark + tui.StKey.Render(fmt.Sprintf("[%d]", num)) + " " + label
		if badge != "" && tui.Width(line)+1+tui.Width(badge) <= inner {
			line += " " + badge
		}
		return []string{tui.Trunc(line, inner), tui.StMuted.Render(tui.Trunc("      "+detail, inner))}
	}

	body := tui.Wrap("Decides how much of the disk CloudVault may fill. When there is no room left, uploads, copies and saves are refused with \"storage is full\"; files already stored are never deleted. A file of any size is accepted while it fits.", inner)
	if snap.Ready {
		line := tui.Bytes(snap.Storage.FreeBytes) + " free on the disk"
		if used := m.StorageUsed(); used >= 0 {
			line += " · " + tui.Bytes(used) + " stored · " + tui.Bytes(m.StorageRoom()) + " left"
		}
		body = append(body, "", tui.StMuted.Render(tui.Trunc(line, inner)))
	}
	body = append(body, "")

	maxBadge, limitBadge := "", tui.StCyan.Render("[Set…]")
	if limit == 0 {
		maxBadge = tui.StGreen.Render("[✓ current]")
	} else {
		limitBadge = tui.StGreen.Render("[✓ " + config.FormatMB(limit) + "]")
	}
	body = append(body, choice(1, "Max Storage", maxBadge, "Use the free disk space, minus the reserve", st.Cursor == 0)...)
	body = append(body, "")
	body = append(body, choice(2, "Storage Limit…", limitBadge, "A fixed cap on the storage folder, at least 500 MB", st.Cursor == 1)...)
	body = append(body, "")
	body = append(body, choice(3, "Reserve Limit…", tui.StWhite.Render("["+config.FormatMB(reserve)+"]"),
		"Disk space always kept free, at least 500 MB", st.Cursor == 2)...)
	body = append(body, "", tui.Trunc(tui.StMuted.Render("↑↓")+" Move    "+tui.StMuted.Render("Enter")+" Select    "+tui.StMuted.Render("Esc")+" Cancel", inner))

	top := tui.StWhite.Render("Max Storage")
	if limit > 0 {
		top = tui.StWhite.Render(config.FormatMB(limit) + " limit")
	}
	return tui.ClipHeight(tui.Popup("Storage Limits", top, w, body), rows)
}
