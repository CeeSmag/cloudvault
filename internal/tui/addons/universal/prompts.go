package universal

// Universal Prompt Modals for the TUI Engine:
//   - EditModal:    single-line text or masked password editor
//   - ConfirmModal: yes/no confirmation prompt
//   - TypedModal:   type-phrase confirmation prompt for destructive actions
//   - NoticeModal:  read-only scrollable information/report pop-up
//
// This package is completely project-independent and can be reused with the
// TUI engine in any Go project.

import (
	"fmt"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"cloudvault/internal/tui"
)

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

// EditModal is the universal one-line text/password editor.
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

// OpenEdit opens the single-line editor for one setting.
func OpenEdit(m *tui.Model, e *EditModal) tea.Cmd {
	e.Input = newInput("", editLimit, e.Secret)
	m.OpenModal(e)
	return nil
}

// ConfirmModal is a universal yes/no confirmation prompt.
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

// OpenConfirm opens a yes/no confirmation prompt.
func OpenConfirm(m *tui.Model, c *ConfirmModal) tea.Cmd {
	m.OpenModal(c)
	return nil
}

// TypedModal asks for a word to be typed out to confirm an irreversible action.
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

// OpenTyped opens a typed-word confirmation prompt.
func OpenTyped(m *tui.Model, t *TypedModal) tea.Cmd {
	t.Input = newInput("", typedLimit, false)
	m.OpenModal(t)
	return nil
}

// NoticeModal is a universal read-only, scrollable pop-up viewer.
// Supply either static Title/Badge/Lines or a dynamic Content callback.
type NoticeModal struct {
	ModalKind tui.ModalKind
	Width     int
	Title     string
	Badge     string
	Lines     []string
	Content   func(m *tui.Model, inner int) (title, badge string, lines []string)
}

func (n *NoticeModal) Kind() tui.ModalKind {
	if n.ModalKind != tui.ModalNone {
		return n.ModalKind
	}
	return tui.ModalNotice
}

func (n *NoticeModal) content(m *tui.Model, cols int) (string, string, []string, int) {
	want := n.Width
	if want <= 0 {
		if n.Content != nil {
			want = 96
		} else {
			want = 68
		}
	}
	w := tui.ModalWidth(cols, want)
	inner := max(w-4, 1)
	if n.Content != nil {
		title, badge, lines := n.Content(m, inner)
		return title, badge, lines, w
	}
	var lines []string
	for _, line := range n.Lines {
		if line == "" {
			lines = append(lines, "")
			continue
		}
		lines = append(lines, tui.Wrap(line, inner)...)
	}
	return n.Title, n.Badge, lines, w
}

func (n *NoticeModal) ScrollMax(m *tui.Model, cols, rows int) int {
	if cols <= 4 || rows <= 4 {
		return 0
	}
	_, _, lines, _ := n.content(m, cols)
	h := min(len(lines)+2, max(rows-2, 3))
	return max(len(lines)-max(h-2, 1), 0)
}

func (n *NoticeModal) HandleKey(m *tui.Model, msg tea.KeyPressMsg) tea.Cmd {
	switch tui.KeyName(msg) {
	case "esc", "q", "b", "enter", "space":
		m.CloseModal()
	}
	return nil
}

func (n *NoticeModal) Render(m *tui.Model, cols, rows int) []string {
	title, badge, lines, w := n.content(m, cols)
	h := min(len(lines)+2, max(rows-2, 3))
	visible := max(h-2, 1)
	scroll := min(m.ModalScrollOffset(), max(len(lines)-visible, 0))
	window := lines
	if len(window) > visible {
		window = window[scroll : scroll+visible]
	}
	sub := "press [↵], [b] or [q] to return"
	if len(lines) > visible {
		sub = fmt.Sprintf("↑↓ scroll • %d more • [↵] return", len(lines)-scroll-visible)
	}
	return tui.Panel(title, badge, sub, w, h, window)
}

// OpenNotice opens a read-only scrollable notice/info pop-up.
func OpenNotice(m *tui.Model, n *NoticeModal) tea.Cmd {
	m.OpenModal(n)
	return nil
}
