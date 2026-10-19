package tui

// The Integrity Check action: a pop-up that explains the background check
// that re-reads stored files, lets the user switch it ON or OFF, and names the
// files found damaged.

import (
	"fmt"
	"time"

	tea "charm.land/bubbletea/v2"
)

// btScrub is the Integrity Check pop-up: ON or OFF.
type btScrub struct {
	cursor int // 0 = ON, 1 = OFF
}

// scrubBadge says whether the check is on, and how many files it found damaged.
func (m *btModel) scrubBadge() string {
	if d := m.snap.Integrity; d.Known && d.Damaged > 0 {
		return stRed.Render(fmt.Sprintf("[%d DAMAGED]", d.Damaged))
	}
	if m.cfg.IntegrityScrub {
		return stGreen.Render("[ON]")
	}
	return stMuted.Render("[OFF]")
}

// openScrub opens the pop-up with the current setting highlighted.
func (m *btModel) openScrub() tea.Cmd {
	cur := 0
	if !m.cfg.IntegrityScrub {
		cur = 1
	}
	m.modal = btModalScrub
	m.scrub = &btScrub{cursor: cur}
	return nil
}

// scrubKey handles the Integrity Check pop-up.
func (m *btModel) scrubKey(msg tea.KeyPressMsg) tea.Cmd {
	sc := m.scrub
	if sc == nil {
		m.closeModal()
		return nil
	}
	switch btKeyName(msg) {
	case "up", "k", "down", "j", "tab", "shift+tab":
		sc.cursor = 1 - sc.cursor
	case "1":
		sc.cursor = 0
	case "2":
		sc.cursor = 1
	case "esc", "q":
		m.closeModal()
	case "enter", "space":
		return m.applyScrub(sc.cursor == 0)
	}
	return nil
}

// applyScrub saves the choice; choosing what is already set changes nothing
// and does not restart the server.
func (m *btModel) applyScrub(on bool) tea.Cmd {
	m.closeModal()
	if on == m.cfg.IntegrityScrub {
		word := "OFF"
		if on {
			word = "ON"
		}
		m.setFlash("The integrity check is already "+word+".", false, btFlashHint)
		return nil
	}
	value := "off"
	if on {
		value = "on"
	}
	return m.set(setIntegrity, value)
}

// scrubBox draws the Integrity Check pop-up.
func (m *btModel) scrubBox(cols, rows int) []string {
	sc := m.scrub
	if sc == nil {
		return nil
	}
	w := btModalWidth(cols, 70)
	inner := max(w-4, 1)
	on := m.cfg.IntegrityScrub
	d := m.snap.Integrity

	topBadge := stMuted.Render("OFF")
	if on {
		topBadge = stGreen.Render("ON")
	}
	if d.Known && d.Damaged > 0 {
		topBadge = stRed.Render(fmt.Sprintf("%d DAMAGED", d.Damaged))
	}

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

	body := btWrap("Disks can change a few bytes of a stored file without any error (bit rot). CloudVault remembers a checksum (SHA-256) for each file it stored.", inner)
	body = append(body, "")
	body = append(body, btWrap(stGreen.Render("ON")+"  slowly re-reads each file about once a week, one file at a time, resting between files, and compares it with its checksum. A file that no longer matches is marked damaged and logged; the good checksum is kept.", inner)...)
	body = append(body, btWrap(stWhite.Render("OFF")+" files are only checked when a client such as VaultDrive asks.", inner)...)
	body = append(body, btWrap(stMuted.Render("It never changes or deletes the content of a file. Saving restarts the server."), inner)...)
	body = append(body, "")

	switch {
	case !d.Known:
		body = append(body, stMuted.Render(btTrunc("Status: the server is not running, so there is nothing to report.", inner)))
	case d.Damaged > 0:
		body = append(body, stRed.Render(btTrunc(fmt.Sprintf("Damaged files: %d (shown here as vault paths)", d.Damaged), inner)))
		for i, f := range d.Files {
			if i == 5 {
				body = append(body, stMuted.Render(fmt.Sprintf("  … and %d more", d.Damaged-5)))
				break
			}
			body = append(body, "  "+btTrunc(stWhite.Render(f), inner-2))
		}
	case d.LastPass > 0:
		body = append(body, stGreen.Render(btTrunc(fmt.Sprintf("No damage found among %d checked files. Last look: %s.",
			d.Recorded, time.Unix(d.LastPass, 0).Format("2006-01-02 15:04")), inner)))
	case d.Enabled:
		body = append(body, stMuted.Render(btTrunc("The first look starts a minute after the server starts.", inner)))
	}
	body = append(body, "")

	onBadge, offBadge := "", ""
	if on {
		onBadge = stGreen.Render("[✓ current]")
	} else {
		offBadge = stWhite.Render("[✓ current]")
	}
	body = append(body, choice(1, "ON (Recommended)", onBadge, "Find silent damage without a client asking", sc.cursor == 0)...)
	body = append(body, "")
	body = append(body, choice(2, "OFF", offBadge, "Check files only when a client asks", sc.cursor == 1)...)
	body = append(body, "", btTrunc(stMuted.Render("↑↓")+" Move    "+stMuted.Render("Enter")+" Select    "+stMuted.Render("Esc")+" Cancel", inner))
	return btClipHeight(btPopup("Integrity Check", topBadge, w, body), rows)
}
