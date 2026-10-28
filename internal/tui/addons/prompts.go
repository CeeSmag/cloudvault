package addons

// Re-exports the universal Prompt Modals (EditModal, ConfirmModal, TypedModal)
// from internal/tui/addons/universal, and defines the CloudVault-specific
// Ctrl+Q StopModal and InvalidHint.

import (
	"fmt"

	tea "charm.land/bubbletea/v2"

	"cloudvault/internal/tui"
	"cloudvault/internal/tui/addons/universal"
)

// Cmd is an alias for tea.Cmd.
type Cmd = tea.Cmd

type (
	EditModal    = universal.EditModal
	ConfirmModal = universal.ConfirmModal
	TypedModal   = universal.TypedModal
	NoticeModal  = universal.NoticeModal
)

var (
	OpenEdit    = universal.OpenEdit
	OpenConfirm = universal.OpenConfirm
	OpenTyped   = universal.OpenTyped
	OpenNotice  = universal.OpenNotice
)

// StopModal is the Ctrl+Q Stop & Exit confirmation pop-up.
type StopModal struct{}

func (StopModal) Kind() tui.ModalKind { return tui.ModalStop }

func (StopModal) HandleKey(m *tui.Model, msg tea.KeyPressMsg) tea.Cmd {
	switch tui.KeyName(msg) {
	case "enter", "y":
		m.CloseModal()
		return m.Do(tui.ActStopForExit, "", "Stopping CloudVault…")
	case "esc", "n", "q":
		m.CloseModal()
		m.SetFlash("Cancelled. CloudVault keeps running.", false, tui.FlashHint)
	}
	return nil
}

func stopLines() []string {
	return []string{
		tui.StAmber.Render("This stops the CloudVault service, not just this dashboard."),
		"",
		"• The web app stops working on every device.",
		"• VaultDrive disconnects and uploads in progress fail.",
		"• Remote access over Tailscale stops.",
		"• The tray icon closes.",
		"",
		tui.StMuted.Render("Your files and the start-at-boot setting are untouched, and the"),
		tui.StMuted.Render("next time you open the dashboard both come back."),
		"",
		tui.StMuted.Render("To leave the dashboard and keep CloudVault running, press q instead."),
	}
}

func (StopModal) Render(_ *tui.Model, cols, rows int) []string {
	w := tui.ModalWidth(cols, 66)
	inner := w - 4
	body := []string{}
	for _, line := range stopLines() {
		body = append(body, tui.Wrap(line, inner)...)
	}
	body = append(body, "", tui.StMuted.Render("Enter")+" Stop & exit    "+tui.StMuted.Render("Esc")+" Cancel")
	return tui.ClipHeight(tui.Popup("Stop CloudVault and Exit?", tui.StRed.Render("● DANGER"), w, body), rows)
}

// OpenStop asks whether to stop the service and leave.
func OpenStop(m *tui.Model) tea.Cmd {
	m.CloseModal()
	m.OpenModal(StopModal{})
	return nil
}

// InvalidHint names the keys that do work on this page.
func InvalidHint(m *tui.Model, key string) string {
	switch m.CurrentView() {
	case tui.ViewDash:
		return fmt.Sprintf("Nothing on [%s]. Use [Tab] to switch pages, [1-6] for setup, [7-19] for actions, [99], or [q].", key)
	case tui.ViewDiag:
		return fmt.Sprintf("Nothing on [%s]. Choose [1-6], or Esc to go back.", key)
	default:
		return fmt.Sprintf("Nothing on [%s]. Choose a listed number, or Esc to go back.", key)
	}
}
