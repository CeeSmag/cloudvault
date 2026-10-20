package tui

// [10] Storage Limits: how much of the disk CloudVault may fill.
//
// The pop-up explains the setting and offers three choices: Max Storage (no
// cap of its own, the free disk space minus the reserve), Storage Limit (a
// fixed cap on the storage folder) and Reserve Limit (the free space always
// kept for the system). The two sizes are typed in an editor and checked
// against the disk as it is right now; a value out of range opens a warning
// that offers the nearest allowed one instead. The backend checks again
// before it saves, and the server enforces whichever bound leaves less room,
// so a value that stops fitting later (the disk filled up) is safe.

import (
	"errors"
	"fmt"
	"strconv"

	tea "charm.land/bubbletea/v2"

	"cloudvault/internal/config"
)

// btStorage is the Storage Limits pop-up.
type btStorage struct {
	cursor int // 0 = Max Storage, 1 = Storage Limit, 2 = Reserve Limit
}

const btStorageChoices = 3

// storageUsed is what the storage folder holds (files and trash), -1 while
// the first walk is still running.
func (m *btModel) storageUsed() int64 {
	if !m.snap.Vault.Ready {
		return -1
	}
	return m.snap.Vault.VaultBytes + m.snap.Vault.TrashBytes
}

// storageRoom is how much more CloudVault may store: the free disk space
// above the reserve, or less when the storage limit is closer. It is the
// figure the server answers as upload_available_bytes.
func (m *btModel) storageRoom() int64 {
	room := m.snap.Storage.FreeBytes - m.cfg.DiskReserveMB<<20
	if m.cfg.StorageLimitMB > 0 {
		if used := m.storageUsed(); used >= 0 {
			room = min(room, m.cfg.StorageLimitMB<<20-used)
		}
	}
	return max(room, 0)
}

// storageBadge is the [10] row's badge: the mode, turning amber when less
// than 5% of the room is left and red when there is none.
func (m *btModel) storageBadge() string {
	label := "Max · " + config.FormatMB(m.cfg.DiskReserveMB) + " reserve"
	if m.cfg.StorageLimitMB > 0 {
		label = config.FormatMB(m.cfg.StorageLimitMB) + " limit"
	}
	if !m.snap.Ready || !m.snap.Vault.Ready {
		return stWhite.Render("[" + label + "]")
	}
	room := m.storageRoom()
	total := m.snap.Storage.FreeBytes
	if m.cfg.StorageLimitMB > 0 {
		total = m.cfg.StorageLimitMB << 20
	}
	switch {
	case room == 0:
		return stRed.Render("[" + label + " · FULL]")
	case total > 0 && room*20 < total:
		return stAmber.Render("[" + label + " · " + btBytes(room) + " left]")
	}
	return stWhite.Render("[" + label + "]")
}

// openStorageSettings opens the pop-up on the choice in use.
func (m *btModel) openStorageSettings() tea.Cmd {
	cur := 0
	if m.cfg.StorageLimitMB > 0 {
		cur = 1
	}
	m.modal = btModalStorage
	m.storage = &btStorage{cursor: cur}
	return nil
}

// storageKey handles the pop-up.
func (m *btModel) storageKey(msg tea.KeyPressMsg) tea.Cmd {
	st := m.storage
	if st == nil {
		m.closeModal()
		return nil
	}
	switch key := btKeyName(msg); key {
	case "up", "k", "shift+tab":
		st.cursor = (st.cursor + btStorageChoices - 1) % btStorageChoices
	case "down", "j", "tab":
		st.cursor = (st.cursor + 1) % btStorageChoices
	case "1", "2", "3":
		st.cursor = int(key[0] - '1')
	case "esc", "q":
		m.closeModal()
	case "enter", "space":
		switch st.cursor {
		case 0:
			return m.chooseMaxStorage()
		case 1:
			return m.openStorageLimitEdit("")
		default:
			return m.openReserveEdit("")
		}
	}
	return nil
}

// chooseMaxStorage drops the storage limit.
func (m *btModel) chooseMaxStorage() tea.Cmd {
	m.closeModal()
	if m.cfg.StorageLimitMB == 0 {
		m.setFlash("Max Storage is already in use.", false, btFlashHint)
		return nil
	}
	return m.set(setStorageLimit, "0")
}

// spaceHelp is the line under an editor that says what the disk allows now.
func spaceHelp(f config.SpaceFacts, err error) string {
	if err != nil {
		return "The free disk space cannot be read right now, so a new value cannot be checked."
	}
	s := btBytes(f.FreeBytes) + " free on the disk"
	if f.UsedBytes >= 0 {
		s += ", " + btBytes(f.UsedBytes) + " stored (files and trash)"
	}
	return s + "."
}

// rangeText is "500 MB – 149 GB", or why nothing fits.
func rangeText(lo, hi int64) string {
	if hi < lo {
		return "nothing fits right now"
	}
	return config.FormatMB(lo) + " – " + config.FormatMB(hi)
}

// openStorageLimitEdit asks for the storage limit; typed refills the field
// when the user comes back from a warning.
func (m *btModel) openStorageLimitEdit(typed string) tea.Cmd {
	facts, err := m.b.SpaceFacts()
	help := "The most the storage folder may hold, its files and its trash together, e.g. 20GB or 500MB. " +
		"When it is reached the server refuses new files with \"storage is full\"; nothing is deleted. " + spaceHelp(facts, err)
	if err == nil {
		help += " Allowed now: " + rangeText(config.MinStorageMB, config.StorageLimitMax(m.cfg.DiskReserveMB, facts)) + "."
	}
	help += " Saving restarts the server."
	current := "Max Storage (no limit)"
	if m.cfg.StorageLimitMB > 0 {
		current = config.FormatMB(m.cfg.StorageLimitMB)
	}
	m.closeModal()
	cmd := m.openEdit(&btEdit{
		key:     setStorageLimit,
		title:   "Storage Limit",
		current: current,
		help:    help,
		submit:  (*btModel).submitStorageLimit,
	})
	m.edit.input.SetValue(typed)
	m.edit.input.CursorEnd()
	return cmd
}

// openReserveEdit asks for the reserve.
func (m *btModel) openReserveEdit(typed string) tea.Cmd {
	facts, err := m.b.SpaceFacts()
	help := "Disk space CloudVault always leaves free, so the system keeps working when the storage is full, e.g. 1GB. " + spaceHelp(facts, err)
	if err == nil {
		help += " Allowed now: " + rangeText(config.MinStorageMB, facts.FreeBytes>>20) + "."
	}
	help += " Saving restarts the server."
	m.closeModal()
	cmd := m.openEdit(&btEdit{
		key:     setDiskReserve,
		title:   "Reserve Limit",
		current: config.FormatMB(m.cfg.DiskReserveMB),
		help:    help,
		submit:  (*btModel).submitReserve,
	})
	m.edit.input.SetValue(typed)
	m.edit.input.CursorEnd()
	return cmd
}

// submitStorageLimit checks a typed storage limit and saves it, or explains
// what is wrong with it.
func (m *btModel) submitStorageLimit(value string) tea.Cmd {
	if value == "" {
		m.closeModal()
		m.setFlash("Nothing was changed.", false, btFlashHint)
		return nil
	}
	mb, err := config.ParseSizeMB(value)
	if err != nil {
		m.edit.err = err.Error()
		return nil
	}
	if mb == m.cfg.StorageLimitMB {
		m.closeModal()
		m.setFlash("Nothing was changed.", false, btFlashHint)
		return nil
	}
	facts, err := m.b.SpaceFacts()
	if err != nil {
		m.edit.err = "The free disk space cannot be read, so the limit cannot be checked: " + btOneLine(err.Error())
		return nil
	}
	var re *config.RangeError
	if err := config.CheckStorageLimit(mb, m.cfg.DiskReserveMB, facts); errors.As(err, &re) {
		return m.warnOutOfRange(re, value, facts)
	} else if err != nil {
		m.edit.err = err.Error()
		return nil
	}
	return m.saveStorageLimit(mb, facts)
}

// saveStorageLimit saves an allowed limit, after a warning when the folder
// already holds more than it.
func (m *btModel) saveStorageLimit(mb int64, facts config.SpaceFacts) tea.Cmd {
	if config.LimitBelowUsed(mb, facts) {
		m.closeModal()
		return m.openConfirm(&btConfirm{
			title: "Storage Limit Below What Is Stored",
			lines: []string{
				stAmber.Render(fmt.Sprintf("The folder already holds %s, more than %s.", btBytes(facts.UsedBytes), config.FormatMB(mb))),
				"",
				"Nothing is deleted, but no new file is accepted until you delete files or empty the trash below the limit.",
			},
			accept: "Save " + config.FormatMB(mb),
			action: func(m *btModel) tea.Cmd { return m.set(setStorageLimit, strconv.FormatInt(mb, 10)) },
		})
	}
	if m.modal == btModalEdit && m.edit != nil {
		m.edit.token = m.token + 1
	}
	return m.set(setStorageLimit, strconv.FormatInt(mb, 10))
}

// submitReserve checks a typed reserve and saves it.
func (m *btModel) submitReserve(value string) tea.Cmd {
	if value == "" {
		m.closeModal()
		m.setFlash("Nothing was changed.", false, btFlashHint)
		return nil
	}
	mb, err := config.ParseSizeMB(value)
	if err != nil {
		m.edit.err = err.Error()
		return nil
	}
	if mb == m.cfg.DiskReserveMB {
		m.closeModal()
		m.setFlash("Nothing was changed.", false, btFlashHint)
		return nil
	}
	facts, err := m.b.SpaceFacts()
	if err != nil {
		m.edit.err = "The free disk space cannot be read, so the reserve cannot be checked: " + btOneLine(err.Error())
		return nil
	}
	var re *config.RangeError
	if err := config.CheckReserve(mb, facts); errors.As(err, &re) {
		return m.warnOutOfRange(re, value, facts)
	} else if err != nil {
		m.edit.err = err.Error()
		return nil
	}
	return m.saveReserve(mb, facts)
}

// saveReserve saves an allowed reserve, after a warning when the storage
// limit no longer fits next to it.
func (m *btModel) saveReserve(mb int64, facts config.SpaceFacts) tea.Cmd {
	if limit := m.cfg.StorageLimitMB; limit > 0 {
		if hi := config.StorageLimitMax(mb, facts); limit > hi {
			m.closeModal()
			return m.openConfirm(&btConfirm{
				title: "Storage Limit No Longer Fits",
				lines: []string{
					stAmber.Render(fmt.Sprintf("With a %s reserve the disk can give the storage folder at most %s, less than its %s limit.",
						config.FormatMB(mb), config.FormatMB(max(hi, 0)), config.FormatMB(limit))),
					"",
					"The limit is kept, but uploads stop when the disk is down to the reserve. Lower it with [2] Storage Limit.",
				},
				accept: "Save " + config.FormatMB(mb),
				action: func(m *btModel) tea.Cmd { return m.set(setDiskReserve, strconv.FormatInt(mb, 10)) },
			})
		}
	}
	if m.modal == btModalEdit && m.edit != nil {
		m.edit.token = m.token + 1
	}
	return m.set(setDiskReserve, strconv.FormatInt(mb, 10))
}

// warnOutOfRange explains a value outside the allowed range and offers the
// nearest allowed one; Esc goes back to the editor with the typed value.
func (m *btModel) warnOutOfRange(re *config.RangeError, typed string, facts config.SpaceFacts) tea.Cmd {
	back := func(m *btModel) tea.Cmd {
		if re.What == "reserve" {
			return m.openReserveEdit(typed)
		}
		return m.openStorageLimitEdit(typed)
	}
	m.closeModal()
	title := "Storage Limit Out of Range"
	if re.What == "reserve" {
		title = "Reserve Limit Out of Range"
	}
	if !re.Fits() {
		lines := []string{
			stRed.Render(fmt.Sprintf("No %s fits on this disk right now.", re.What)),
			"",
			fmt.Sprintf("It must be at least %s, and the disk allows at most %s (%s).", config.FormatMB(re.Min), config.FormatMB(max(re.Max, 0)), re.Reason),
			"",
			"Free some disk space first. Your current setting is unchanged.",
		}
		if re.What == "storage limit" {
			lines[len(lines)-1] = "Free some disk space first, or choose [1] Max Storage. Your current setting is unchanged."
		}
		return m.openConfirm(&btConfirm{title: title, lines: lines, accept: "Back", action: back, cancel: back})
	}
	nearest := re.Nearest()
	why := fmt.Sprintf("It cannot be lower than %s.", config.FormatMB(re.Min))
	if re.Value > re.Max {
		why = fmt.Sprintf("It cannot be more than %s right now: %s.", config.FormatMB(re.Max), re.Reason)
	}
	return m.openConfirm(&btConfirm{
		title: title,
		lines: []string{
			stAmber.Render(fmt.Sprintf("%s is outside what the %s allows.", config.FormatMB(re.Value), re.What)),
			"",
			why,
			fmt.Sprintf("Allowed now: %s.", rangeText(re.Min, re.Max)),
		},
		accept: "Use " + config.FormatMB(nearest),
		action: func(m *btModel) tea.Cmd {
			if re.What == "reserve" {
				return m.saveReserve(nearest, facts)
			}
			return m.saveStorageLimit(nearest, facts)
		},
		cancel: back,
	})
}

// storageBox draws the pop-up.
func (m *btModel) storageBox(cols, rows int) []string {
	st := m.storage
	if st == nil {
		return nil
	}
	w := btModalWidth(cols, 72)
	inner := max(w-4, 1)
	limit, reserve := m.cfg.StorageLimitMB, m.cfg.DiskReserveMB

	choice := func(num int, label, badge, detail string, selected bool) []string {
		mark := "  "
		if selected {
			mark = stKey.Render("❯") + " "
			label = stWhite.Render(label)
		}
		line := mark + stKey.Render(fmt.Sprintf("[%d]", num)) + " " + label
		if badge != "" && btWidth(line)+1+btWidth(badge) <= inner {
			line += " " + badge
		}
		return []string{btTrunc(line, inner), stMuted.Render(btTrunc("      "+detail, inner))}
	}

	body := btWrap("Decides how much of the disk CloudVault may fill. When there is no room left, uploads, copies and saves are refused with \"storage is full\"; files already stored are never deleted. A file of any size is accepted while it fits.", inner)
	if m.snap.Ready {
		line := btBytes(m.snap.Storage.FreeBytes) + " free on the disk"
		if used := m.storageUsed(); used >= 0 {
			line += " · " + btBytes(used) + " stored · " + btBytes(m.storageRoom()) + " left"
		}
		body = append(body, "", stMuted.Render(btTrunc(line, inner)))
	}
	body = append(body, "")

	maxBadge, limitBadge := "", stCyan.Render("[Set…]")
	if limit == 0 {
		maxBadge = stGreen.Render("[✓ current]")
	} else {
		limitBadge = stGreen.Render("[✓ " + config.FormatMB(limit) + "]")
	}
	body = append(body, choice(1, "Max Storage", maxBadge, "Use the free disk space, minus the reserve", st.cursor == 0)...)
	body = append(body, "")
	body = append(body, choice(2, "Storage Limit…", limitBadge, "A fixed cap on the storage folder, at least 500 MB", st.cursor == 1)...)
	body = append(body, "")
	body = append(body, choice(3, "Reserve Limit…", stWhite.Render("["+config.FormatMB(reserve)+"]"),
		"Disk space always kept free, at least 500 MB", st.cursor == 2)...)
	body = append(body, "", btTrunc(stMuted.Render("↑↓")+" Move    "+stMuted.Render("Enter")+" Select    "+stMuted.Render("Esc")+" Cancel", inner))

	top := stWhite.Render("Max Storage")
	if limit > 0 {
		top = stWhite.Render(config.FormatMB(limit) + " limit")
	}
	return btClipHeight(btPopup("Storage Limits", top, w, body), rows)
}
