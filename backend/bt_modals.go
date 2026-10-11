package main

// Pop-ups.
//
// Everything that needs an answer happens in a pop-up over the dashboard
// rather than in a prompt below it: a one-line editor, a yes/no confirmation,
// a type-the-word confirmation for the dangerous things, the stop-and-exit
// question, and the read-only report viewers. One is open at a time, and
// Ctrl+Q gets through all of them.

import (
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

// Input limits: a password or a path can be long, a confirmation word cannot.
const (
	btEditLimit  = 200
	btTypedLimit = 40
)

// btEdit is the one-line editor.
type btEdit struct {
	key     string // the setting it saves
	title   string
	help    string
	current string
	secret  bool
	input   textinput.Model
	err     string
	token   int
	submit  func(*btModel, string) tea.Cmd // nil: save key with the typed value
}

// btConfirm is a yes/no question.
type btConfirm struct {
	title  string
	lines  []string
	accept string
	action func(*btModel) tea.Cmd
}

// btTyped asks for a word to be typed out, for the things that cannot be
// undone.
type btTyped struct {
	title   string
	lines   []string
	word    string
	prompt  string
	input   textinput.Model
	err     string
	action  func(*btModel) tea.Cmd
	onEmpty func(*btModel) tea.Cmd
}

// btModalWidth is how wide a pop-up may be: the asked-for width, or the
// terminal minus a margin, and on a very narrow terminal the whole width.
func btModalWidth(cols, want int) int {
	w := min(want, cols-4)
	if w < 30 {
		return cols
	}
	return w
}

// btNewInput builds a focused one-line input in the dashboard's colours. The
// cursor does not blink: a pop-up is already the only thing with a cursor in
// it, and a blinking one would wake the program up twice a second for no
// reason.
func btNewInput(value string, limit int, secret bool) textinput.Model {
	in := textinput.New()
	in.Prompt = ""
	in.CharLimit = limit
	if secret {
		in.EchoMode = textinput.EchoPassword
		in.EchoCharacter = '•'
	}
	styles := textinput.DefaultDarkStyles()
	styles.Cursor.Blink = false
	styles.Cursor.Color = lipgloss.Color(hexCyan)
	styles.Focused.Text = lipgloss.NewStyle().Foreground(lipgloss.Color(hexWhite))
	styles.Focused.Placeholder = stMuted
	in.SetStyles(styles)
	in.SetValue(value)
	in.Focus()
	return in
}

// openEdit opens the editor for one setting.
func (m *btModel) openEdit(f *btEdit) tea.Cmd {
	f.input = btNewInput("", btEditLimit, f.secret)
	m.modal, m.edit = btModalEdit, f
	return nil
}

// openConfirm asks a yes/no question.
func (m *btModel) openConfirm(c *btConfirm) tea.Cmd {
	m.modal, m.confirm = btModalConfirm, c
	return nil
}

// openTyped asks for a word to be typed.
func (m *btModel) openTyped(tp *btTyped) tea.Cmd {
	tp.input = btNewInput("", btTypedLimit, false)
	m.modal, m.typed = btModalTyped, tp
	return nil
}

// openInfo opens one of the read-only viewers.
func (m *btModel) openInfo(kind btModalKind) tea.Cmd {
	m.modal = kind
	m.modalScroll = 0
	if kind == btModalExport {
		m.export = exportResult{}
		return btExportCmd(m.b)
	}
	return nil
}

// closeModal puts the pop-up away.
func (m *btModel) closeModal() {
	m.modal = btModalNone
	m.edit, m.confirm, m.typed, m.login = nil, nil, nil, nil
	m.modalScroll = 0
}

// modalKey routes a key to the open pop-up.
func (m *btModel) modalKey(msg tea.KeyPressMsg) tea.Cmd {
	switch m.modal {
	case btModalEdit:
		return m.editKey(msg)
	case btModalTyped:
		return m.typedKey(msg)
	case btModalConfirm:
		return m.confirmKey(msg)
	case btModalStop:
		return m.stopKey(msg)
	case btModalLogin:
		return m.loginKey(msg)
	default:
		return m.infoKey(msg)
	}
}

// editKey handles the editor: Enter saves, Esc cancels, everything else is
// typing.
func (m *btModel) editKey(msg tea.KeyPressMsg) tea.Cmd {
	f := m.edit
	if f == nil {
		m.closeModal()
		return nil
	}
	switch btKeyName(msg) {
	case "esc":
		m.closeModal()
		return nil
	case "enter":
		value := strings.TrimSpace(f.input.Value())
		if f.submit != nil {
			return f.submit(m, value)
		}
		if value == "" {
			// Blank keeps the current setting; saying so is friendlier than
			// an error about an empty field.
			m.closeModal()
			m.setFlash("Nothing was changed.", false, btFlashHint)
			return nil
		}
		f.token = m.token + 1
		return m.set(f.key, value)
	}
	f.err = ""
	in, cmd := f.input.Update(msg)
	f.input = in
	return cmd
}

// typedKey handles the type-the-word pop-up.
func (m *btModel) typedKey(msg tea.KeyPressMsg) tea.Cmd {
	tp := m.typed
	if tp == nil {
		m.closeModal()
		return nil
	}
	switch btKeyName(msg) {
	case "esc":
		m.closeModal()
		return nil
	case "enter":
		value := strings.TrimSpace(tp.input.Value())
		switch {
		case value == "" && tp.onEmpty != nil:
			action := tp.onEmpty
			m.closeModal()
			return action(m)
		case value == tp.word:
			action := tp.action
			m.closeModal()
			return action(m)
		default:
			tp.err = "Type the word " + tp.word + " exactly, or press Esc to cancel."
			tp.input.SetValue("")
			return nil
		}
	}
	tp.err = ""
	in, cmd := tp.input.Update(msg)
	tp.input = in
	return cmd
}

// confirmKey handles the yes/no pop-up.
func (m *btModel) confirmKey(msg tea.KeyPressMsg) tea.Cmd {
	c := m.confirm
	switch btKeyName(msg) {
	case "enter", "y":
		if c == nil {
			m.closeModal()
			return nil
		}
		action := c.action
		m.closeModal()
		if action == nil {
			return nil
		}
		return action(m)
	case "esc", "n", "q":
		m.closeModal()
	}
	return nil
}

// infoKey scrolls a report viewer and closes it.
func (m *btModel) infoKey(msg tea.KeyPressMsg) tea.Cmd {
	switch btKeyName(msg) {
	case "up", "k":
		m.modalScroll = max(m.modalScroll-1, 0)
	case "down", "j":
		m.modalScroll = min(m.modalScroll+1, m.modalScrollMax())
	case "pgup":
		m.modalScroll = max(m.modalScroll-10, 0)
	case "pgdown":
		m.modalScroll = min(m.modalScroll+10, m.modalScrollMax())
	case "home":
		m.modalScroll = 0
	case "end":
		m.modalScroll = m.modalScrollMax()
	case "enter", "esc", "q", "b", "space":
		m.closeModal()
	}
	return nil
}

// stopKey answers the stop-and-exit question.
func (m *btModel) stopKey(msg tea.KeyPressMsg) tea.Cmd {
	switch btKeyName(msg) {
	case "enter", "y":
		m.closeModal()
		return m.do(actStopForExit, "", "Stopping CloudVault…")
	case "esc", "n", "q":
		m.closeModal()
		m.setFlash("Cancelled. CloudVault keeps running.", false, btFlashHint)
	}
	return nil
}

// openStop asks whether to stop the service and leave.
func (m *btModel) openStop() tea.Cmd {
	m.closeModal()
	m.modal = btModalStop
	return nil
}

// btStopLines spells out what stopping the service means, because it affects
// every device, not just this terminal.
func btStopLines() []string {
	return []string{
		stAmber.Render("This stops the CloudVault service, not just this dashboard."),
		"",
		"• The web app stops working on every device.",
		"• VaultDrive disconnects and uploads in progress fail.",
		"• Remote access over Tailscale stops.",
		"• The tray icon closes.",
		"",
		stMuted.Render("Your files and the start-at-boot setting are untouched, and the"),
		stMuted.Render("next time you open the dashboard both come back."),
		"",
		stMuted.Render("To leave the dashboard and keep CloudVault running, press q instead."),
	}
}

// modalBox renders the open pop-up.
func (m *btModel) modalBox(cols, rows int) []string {
	switch m.modal {
	case btModalEdit:
		return m.editBox(cols, rows)
	case btModalTyped:
		return m.typedBox(cols, rows)
	case btModalConfirm:
		return m.confirmBox(cols, rows)
	case btModalStop:
		return m.stopBox(cols, rows)
	case btModalLogin:
		return m.loginBox(cols, rows)
	case btModalDoctor, btModalErrors, btModalExport:
		return m.infoBox(cols, rows)
	default:
		return nil
	}
}

// btPopup frames a pop-up body, sized to the body.
func btPopup(title, badge string, w int, body []string) []string {
	return btPanel(title, badge, "", w, len(body)+2, body)
}

// editBox draws the one-line editor.
func (m *btModel) editBox(cols, rows int) []string {
	f := m.edit
	if f == nil {
		return nil
	}
	w := btModalWidth(cols, 66)
	inner := w - 4
	body := btWrap(f.help, inner)
	if f.current != "" && !f.secret {
		body = append(body, "", stMuted.Render("Current: ")+btTrunc(f.current, inner-9))
	}
	f.input.SetWidth(inner - 2)
	body = append(body, "", stKey.Render("› ")+f.input.View())
	if f.err != "" {
		body = append(body, "", stRed.Render(btTrunc("✗ "+f.err, inner)))
	}
	body = append(body, "", stMuted.Render("Enter")+" Save    "+stMuted.Render("Esc")+" Cancel")
	return btClipHeight(btPopup(f.title, "", w, body), rows)
}

// typedBox draws the type-the-word pop-up.
func (m *btModel) typedBox(cols, rows int) []string {
	tp := m.typed
	if tp == nil {
		return nil
	}
	w := btModalWidth(cols, 72)
	inner := w - 4
	body := []string{}
	for _, line := range tp.lines {
		body = append(body, btWrap(line, inner)...)
	}
	tp.input.SetWidth(inner - 2)
	body = append(body, "", stAmber.Render(btTrunc(tp.prompt, inner)))
	body = append(body, stKey.Render("› ")+tp.input.View())
	if tp.err != "" {
		body = append(body, "", stRed.Render(btTrunc("✗ "+tp.err, inner)))
	}
	body = append(body, "", stMuted.Render("Esc")+" Cancel")
	return btClipHeight(btPopup(tp.title, "", w, body), rows)
}

// confirmBox draws the yes/no pop-up.
func (m *btModel) confirmBox(cols, rows int) []string {
	c := m.confirm
	if c == nil {
		return nil
	}
	w := btModalWidth(cols, 66)
	inner := w - 4
	body := []string{}
	for _, line := range c.lines {
		body = append(body, btWrap(line, inner)...)
	}
	body = append(body, "", stMuted.Render("Enter")+" "+c.accept+"    "+stMuted.Render("Esc")+" Cancel")
	return btClipHeight(btPopup(c.title, "", w, body), rows)
}

// stopBox draws the stop-and-exit question.
func (m *btModel) stopBox(cols, rows int) []string {
	w := btModalWidth(cols, 66)
	inner := w - 4
	body := []string{}
	for _, line := range btStopLines() {
		body = append(body, btWrap(line, inner)...)
	}
	body = append(body, "", stMuted.Render("Enter")+" Stop & exit    "+stMuted.Render("Esc")+" Cancel")
	return btClipHeight(btPopup("Stop CloudVault and Exit?", stRed.Render("● DANGER"), w, body), rows)
}
