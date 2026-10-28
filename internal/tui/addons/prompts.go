package addons

// Generic prompt modals: single-line text editor, yes/no confirmation,
// typed-word confirmation, and Ctrl+Q Stop & Exit confirmation.

import (
	"fmt"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"cloudvault/internal/tui"
)

// Cmd is an alias for tea.Cmd.
type Cmd = tea.Cmd

// Input limits: a password or a path can be long, a confirmation word cannot.
const (
	editLimit  = 200
	typedLimit = 40
)

func newInput(value string, limit int, secret bool) textinput.Model {
	in := textinput.New()
	in.Prompt = ""
	in.CharLimit = limit
	if secret {
		in.EchoMode = textinput.EchoPassword
		in.EchoCharacter = '•'
	}
	styles := textinput.DefaultDarkStyles()
	styles.Cursor.Blink = false
	styles.Cursor.Color = lipgloss.Color(tui.HexCyan)
	styles.Focused.Text = lipgloss.NewStyle().Foreground(lipgloss.Color(tui.HexWhite))
	styles.Focused.Placeholder = tui.StMuted
	in.SetStyles(styles)
	in.SetValue(value)
	in.Focus()
	return in
}

// EditModal is the one-line editor.
type EditModal struct {
	Key     string
	Title   string
	Current string
	Help    string
	Secret  bool
	Input   textinput.Model
	Err     string
	Token   int
	Submit  func(m *tui.Model, value string) tea.Cmd
}

func (e *EditModal) Kind() tui.ModalKind { return tui.ModalEdit }

func (e *EditModal) OnResult(m *tui.Model, msg tui.ResultMsg) (bool, tea.Cmd) {
	if msg.Kind() == "set" && e.Token == msg.Token() {
		if msg.Err() != nil {
			e.Err = tui.OneLine(msg.Err().Error())
			return true, nil
		}
		m.CloseModal()
	}
	return false, nil
}

func (e *EditModal) HandleKey(m *tui.Model, msg tea.KeyPressMsg) tea.Cmd {
	switch tui.KeyName(msg) {
	case "esc":
		m.CloseModal()
		return nil
	case "enter":
		value := strings.TrimSpace(e.Input.Value())
		if e.Submit != nil {
			return e.Submit(m, value)
		}
		if value == "" {
			m.CloseModal()
			m.SetFlash("Nothing was changed.", false, tui.FlashHint)
			return nil
		}
		e.Token = m.Token() + 1
		return m.Set(e.Key, value)
	}
	e.Err = ""
	in, cmd := e.Input.Update(msg)
	e.Input = in
	return cmd
}

func (e *EditModal) Render(_ *tui.Model, cols, rows int) []string {
	w := tui.ModalWidth(cols, 66)
	inner := w - 4
	body := tui.Wrap(e.Help, inner)
	if e.Current != "" && !e.Secret {
		body = append(body, "", tui.StMuted.Render("Current: ")+tui.Trunc(e.Current, inner-9))
	}
	e.Input.SetWidth(inner - 2)
	body = append(body, "", tui.StKey.Render("› ")+e.Input.View())
	if e.Err != "" {
		body = append(body, "", tui.StRed.Render(tui.Trunc("✗ "+e.Err, inner)))
	}
	body = append(body, "", tui.StMuted.Render("Enter")+" Save    "+tui.StMuted.Render("Esc")+" Cancel")
	return tui.ClipHeight(tui.Popup(e.Title, "", w, body), rows)
}

// OpenEdit opens the editor for one setting.
func OpenEdit(m *tui.Model, e *EditModal) tea.Cmd {
	e.Input = newInput("", editLimit, e.Secret)
	m.OpenModal(e)
	return nil
}

// ConfirmModal is a yes/no question.
type ConfirmModal struct {
	Title  string
	Lines  []string
	Accept string
	Action func(*tui.Model) tea.Cmd
	Cancel func(*tui.Model) tea.Cmd
}

func (c *ConfirmModal) Kind() tui.ModalKind { return tui.ModalConfirm }

func (c *ConfirmModal) HandleKey(m *tui.Model, msg tea.KeyPressMsg) tea.Cmd {
	switch tui.KeyName(msg) {
	case "enter", "y":
		action := c.Action
		m.CloseModal()
		if action == nil {
			return nil
		}
		return action(m)
	case "esc", "n", "q":
		cancel := c.Cancel
		m.CloseModal()
		if cancel != nil {
			return cancel(m)
		}
	}
	return nil
}

func (c *ConfirmModal) Render(_ *tui.Model, cols, rows int) []string {
	w := tui.ModalWidth(cols, 66)
	inner := w - 4
	body := []string{}
	for _, line := range c.Lines {
		body = append(body, tui.Wrap(line, inner)...)
	}
	esc := "Cancel"
	if c.Cancel != nil {
		esc = "Back"
	}
	if c.Accept == "Back" {
		body = append(body, "", tui.StMuted.Render("Enter")+"/"+tui.StMuted.Render("Esc")+" Back")
	} else {
		body = append(body, "", tui.StMuted.Render("Enter")+" "+c.Accept+"    "+tui.StMuted.Render("Esc")+" "+esc)
	}
	return tui.ClipHeight(tui.Popup(c.Title, "", w, body), rows)
}

// OpenConfirm asks a yes/no question.
func OpenConfirm(m *tui.Model, c *ConfirmModal) tea.Cmd {
	m.OpenModal(c)
	return nil
}

// TypedModal asks for a word to be typed out, for the things that cannot be undone.
type TypedModal struct {
	Title   string
	Lines   []string
	Word    string
	Prompt  string
	Input   textinput.Model
	Err     string
	Action  func(*tui.Model) tea.Cmd
	OnEmpty func(*tui.Model) tea.Cmd
}

func (t *TypedModal) Kind() tui.ModalKind { return tui.ModalTyped }

func (t *TypedModal) HandleKey(m *tui.Model, msg tea.KeyPressMsg) tea.Cmd {
	switch tui.KeyName(msg) {
	case "esc":
		m.CloseModal()
		return nil
	case "enter":
		value := strings.TrimSpace(t.Input.Value())
		switch {
		case value == "" && t.OnEmpty != nil:
			action := t.OnEmpty
			m.CloseModal()
			return action(m)
		case value == t.Word:
			action := t.Action
			m.CloseModal()
			return action(m)
		default:
			t.Err = "Type the word " + t.Word + " exactly, or press Esc to cancel."
			t.Input.SetValue("")
			return nil
		}
	}
	t.Err = ""
	in, cmd := t.Input.Update(msg)
	t.Input = in
	return cmd
}

func (t *TypedModal) Render(_ *tui.Model, cols, rows int) []string {
	w := tui.ModalWidth(cols, 72)
	inner := w - 4
	body := []string{}
	for _, line := range t.Lines {
		body = append(body, tui.Wrap(line, inner)...)
	}
	t.Input.SetWidth(inner - 2)
	body = append(body, "", tui.StAmber.Render(tui.Trunc(t.Prompt, inner)))
	body = append(body, tui.StKey.Render("› ")+t.Input.View())
	if t.Err != "" {
		body = append(body, "", tui.StRed.Render(tui.Trunc("✗ "+t.Err, inner)))
	}
	body = append(body, "", tui.StMuted.Render("Esc")+" Cancel")
	return tui.ClipHeight(tui.Popup(t.Title, "", w, body), rows)
}

// OpenTyped asks for a word to be typed.
func OpenTyped(m *tui.Model, t *TypedModal) tea.Cmd {
	t.Input = newInput("", typedLimit, false)
	m.OpenModal(t)
	return nil
}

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
