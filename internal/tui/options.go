package tui

// Options, Add-ons, Plugins, Extensions, and the pop-ups they open.
//
// Everything below a section is an option (btItem / btOption). Options can be
// declared directly inside a section or attached dynamically to any section ID
// via sectionAddons. When activated, an option either triggers an immediate
// backend command, navigates to a sub-page, or opens a pop-up modal (editor,
// confirmation, typed-word prompt, slider, or multi-choice selector).

import (
	"fmt"
	"runtime"
	"strconv"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"cloudvault/internal/config"
	"cloudvault/internal/system"
)

// btItem is one selectable option, add-on, plugin, or extension entry in a
// section's menu.
type btItem struct {
	num   int                    // the number that selects it: 1-19, 99, etc.
	label string                 // what it is called
	badge func(*btModel) string  // its current state, already styled
	run   func(*btModel) tea.Cmd // what pressing Enter does
}

// btOption is an alias for btItem for declarative option / plugin builders.
type btOption = btItem

// withSectionAddons appends any registered add-on/plugin options for sec.id.
func (m *btModel) withSectionAddons(sec btSection) btSection {
	if len(m.addons) == 0 || sec.id == "" {
		return sec
	}
	if extra := m.addons[sec.id]; len(extra) > 0 {
		sec.items = append(append([]btItem(nil), sec.items...), extra...)
	}
	return sec
}

// registerAddon attaches an option / add-on / plugin to the section with the
// given sectionID (e.g. "setup", "actions", "settings", "theme").
func (m *btModel) registerAddon(sectionID string, item btOption) {
	if m.addons == nil {
		m.addons = make(map[string][]btItem)
	}
	m.addons[sectionID] = append(m.addons[sectionID], item)
}

// --- Built-in Option Lists per Section ---

// setupOptions returns the options for the First-Time Setup section.
func (m *btModel) setupOptions(steps []btStep) []btItem {
	openers := []func(*btModel) tea.Cmd{
		func(m *btModel) tea.Cmd { return m.openPasswordEdit() },
		func(m *btModel) tea.Cmd { return m.openStorageEdit() },
		func(m *btModel) tea.Cmd { return m.startServer() },
		func(m *btModel) tea.Cmd { return m.toggleStartup() },
		func(m *btModel) tea.Cmd { m.setView(btViewNet); return nil },
		func(m *btModel) tea.Cmd { m.setView(btViewTS); return nil },
	}
	items := make([]btItem, 0, len(steps))
	for i, step := range steps {
		badge := step.badge()
		items = append(items, btItem{
			num:   i + 1,
			label: step.label,
			badge: func(*btModel) string { return badge },
			run:   openers[i],
		})
	}
	return items
}

// quickActionOptions returns the options for the Quick Actions section.
func (m *btModel) quickActionOptions() []btItem {
	return []btItem{
		{num: 7, label: "Open Web App", badge: (*btModel).webBadge, run: (*btModel).openWeb},
		{num: 8, label: "Restart Server", badge: (*btModel).restartBadge, run: (*btModel).restartServer},
		{num: 9, label: "Stop Server", badge: (*btModel).stopBadge, run: (*btModel).stopServer},
		{num: 12, label: "Trash", badge: (*btModel).trashSizeBadge, run: (*btModel).openTrash},
		{num: 16, label: "Diagnostics & Logs", badge: (*btModel).debugBadge,
			run: func(m *btModel) tea.Cmd { m.setView(btViewDiag); return nil }},
	}
}

// settingsOptions returns the options for the Settings section.
func (m *btModel) settingsOptions() []btItem {
	return []btItem{
		{num: 10, label: "Storage Limits", badge: func(m *btModel) string {
			return m.withNotApplied(m.storageBadge(), setStorageLimit, setDiskReserve)
		}, run: (*btModel).openStorageSettings},
		{num: 11, label: "Keep Deleted Files", badge: (*btModel).trashBadge, run: (*btModel).openTrashEdit},
		{num: 13, label: "Video Transcoding", badge: func(m *btModel) string {
			return m.withNotApplied(m.hwAccelBadge(), setHardwareAccel)
		}, run: (*btModel).openHwAccel},
		{num: 14, label: "Junk File Filter", badge: func(m *btModel) string {
			return m.withNotApplied(m.junkBadge(), setIgnoreJunk)
		}, run: (*btModel).openJunkFilter},
		{num: 18, label: "Upload Workers", badge: func(m *btModel) string {
			return m.withNotApplied(m.uploadWorkersBadge(), setUploadWorkers)
		}, run: (*btModel).openUploadWorkers},
		{num: 17, label: "Reset All Settings", badge: func(*btModel) string { return stAmber.Render("[Caution]") },
			run: (*btModel).openResetAll},
		{num: 99, label: "Uninstall CloudVault", badge: func(*btModel) string { return stRed.Render("[Danger]") },
			run: (*btModel).openUninstall},
	}
}

// themeOptions returns the options for the Theme section.
func (m *btModel) themeOptions() []btItem {
	return []btItem{
		{num: 19, label: "Section Gap", badge: (*btModel).sectionGapBadge, run: (*btModel).openSectionGap},
	}
}

// --- Option Badges & Direct Actions ---

// sectionGapBadge shows the configured horizontal padding between adjacent sections.
func (m *btModel) sectionGapBadge() string {
	gap := m.sectionGap()
	if gap == 1 {
		return stWhite.Render("[1 space]")
	}
	return stWhite.Render(fmt.Sprintf("[%d spaces]", gap))
}

// webBadge shows the shortcut, or why the web app cannot be opened.
func (m *btModel) webBadge() string {
	if !m.snap.CVOnline {
		return stMuted.Render("[server stopped]")
	}
	return stCyan.Render("[o]")
}

// stopBadge shows the shortcut, or that there is nothing to stop.
func (m *btModel) stopBadge() string {
	if !m.snap.CVOnline && !m.snap.Sys.Active {
		return stMuted.Render("[already stopped]")
	}
	return stAmber.Render("[x]")
}

// trashBadge is how long deleted files are kept.
func (m *btModel) trashBadge() string {
	return stWhite.Render(fmt.Sprintf("[%d days]", m.cfg.TrashTTLDays))
}

// hwAccelBadge shows the video transcoding mode and the short GPU/CPU name in green.
func (m *btModel) hwAccelBadge() string {
	mode := normalizeHardwareAccel(m.cfg.HardwareAccel)
	name := hardwareAccelShortName(mode)
	prefix := "Auto"
	if mode != "auto" {
		prefix = "Manual"
	}
	return stWhite.Render("["+prefix+" - ") + stGreen.Render(name) + stWhite.Render("]")
}

// junkBadge says whether desktop junk files are filtered.
func (m *btModel) junkBadge() string {
	if m.cfg.IgnoreOSJunk {
		return stGreen.Render("[ON]")
	}
	return stMuted.Render("[OFF]")
}

// debugBadge says whether verbose logging is on.
func (m *btModel) debugBadge() string {
	if m.cfg.Debug || IsVerboseDebug() {
		return stGreen.Render("[d · debug log ON]")
	}
	return stMuted.Render("[d · debug log OFF]")
}

// uploadWorkersBadge shows the parallel upload worker count and system CPU threads.
func (m *btModel) uploadWorkersBadge() string {
	threads := max(runtime.NumCPU(), 1)
	val := normalizeUploadWorkers(m.cfg.UploadWorkers)
	mode := config.NormalizeUploadWorkersMode(m.cfg.UploadWorkersMode)
	if mode == config.UploadWorkersModeAuto {
		return stWhite.Render("[Auto - ") + stGreen.Render(fmt.Sprintf("%d", val)) + stWhite.Render(fmt.Sprintf(" / %d threads]", threads))
	}
	return stWhite.Render(fmt.Sprintf("[%d / %d threads]", val, threads))
}

// openPasswordEdit asks for a new master password.
func (m *btModel) openPasswordEdit() tea.Cmd {
	return m.openEdit(&btEdit{
		key:    setPassword,
		title:  "Set Master Password",
		secret: true,
		help:   "The password for the web app (any length, not empty). The running server uses it after a restart ([8] Restart Server).",
	})
}

// openStorageEdit asks where the files should live.
func (m *btModel) openStorageEdit() tea.Cmd {
	return m.openEdit(&btEdit{
		key:     setStorage,
		title:   "Choose Storage Folder",
		current: m.cfg.StorageDir,
		help:    "Folder where CloudVault keeps the files, e.g. ~/VaultStorage. Existing files are not moved.",
	})
}

// startServer starts the service, or explains that it is already up.
func (m *btModel) startServer() tea.Cmd {
	if m.snap.CVOnline {
		m.setFlash("The server is already running. [8] restarts it, [9] stops it.", false, btFlashHint)
		return nil
	}
	return m.do(actStart, "", "Starting CloudVault…")
}

// toggleStartup turns start-at-boot on or off.
func (m *btModel) toggleStartup() tea.Cmd {
	return m.do(actStartup, "", "Changing start at boot…")
}

// openWeb opens the web app in the desktop browser.
func (m *btModel) openWeb() tea.Cmd {
	return m.do(actOpenWeb, "", "Opening the web app…")
}

// restartServer restarts the service.
func (m *btModel) restartServer() tea.Cmd {
	return m.do(actRestart, "", "Restarting CloudVault…")
}

// stopServer stops the service but leaves the dashboard open.
func (m *btModel) stopServer() tea.Cmd {
	return m.do(actStop, "", "Stopping CloudVault…")
}

// openTrashEdit asks how long deleted files are kept.
func (m *btModel) openTrashEdit() tea.Cmd {
	return m.openEdit(&btEdit{
		key:     setTrashTTL,
		title:   "Keep Deleted Files (days)",
		current: strconv.Itoa(m.cfg.TrashTTLDays),
		help:    "Deleted files stay in the trash this many days, then they are removed for good.",
	})
}

// followJournal hands the terminal to the live service log until the user
// quits it.
func (m *btModel) followJournal() tea.Cmd {
	if !m.snap.Sys.Active {
		m.setFlash("The service is not running, so it has no live log. [2] in Diagnostics shows the app's own log.", false, btFlashResult)
		return nil
	}
	return m.exec("journal", func() error {
		m.b.FollowJournal()
		return nil
	}, func(error) tea.Msg { return btJournalMsg{} })
}

// --- Pop-up Modals ---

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
	cancel func(*btModel) tea.Cmd // Esc: nil just closes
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

// btHwAccel is the two-step Video Transcoding (HLS) selector pop-up:
// step 0 chooses Automatic vs Manual; step 1 chooses from available manual encoders.
type btHwAccel struct {
	step   int // 0 = Automatic vs Manual, 1 = Manual encoder list
	cursor int // highlighted row in the active step
}

// btJunkFilter is the Junk File Filter pop-up: ON or OFF.
type btJunkFilter struct {
	cursor int // 0 = ON, 1 = OFF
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
	m.edit, m.confirm, m.typed, m.login, m.hwAccel, m.junk, m.trash, m.storage, m.uploadWorkers, m.gapModal = nil, nil, nil, nil, nil, nil, nil, nil, nil, nil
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
	case btModalHwAccel:
		return m.hwAccelKey(msg)
	case btModalJunk:
		return m.junkKey(msg)
	case btModalTrash:
		return m.trashKey(msg)
	case btModalStorage:
		return m.storageKey(msg)
	case btModalUploadWorkers:
		return m.uploadWorkersKey(msg)
	case btModalSectionGap:
		return m.sectionGapKey(msg)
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
		if c != nil && c.cancel != nil {
			return c.cancel(m)
		}
	}
	return nil
}

// infoKey scrolls a report viewer and closes it.
func (m *btModel) infoKey(msg tea.KeyPressMsg) tea.Cmd {
	key := btKeyName(msg)
	if m.btScrollKey(key) {
		return nil
	}
	switch key {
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

// openHwAccel opens the Video Transcoding mode selector pop-up.
func (m *btModel) openHwAccel() tea.Cmd {
	cur := 0
	if normalizeHardwareAccel(m.cfg.HardwareAccel) != "auto" {
		cur = 1
	}
	m.modal = btModalHwAccel
	m.hwAccel = &btHwAccel{step: 0, cursor: cur}
	return nil
}

// hwAccelKey handles the Video Transcoding selector pop-up.
func (m *btModel) hwAccelKey(msg tea.KeyPressMsg) tea.Cmd {
	hw := m.hwAccel
	if hw == nil {
		m.closeModal()
		return nil
	}
	key := btKeyName(msg)
	if hw.step == 0 {
		switch key {
		case "up", "k", "down", "j", "tab", "shift+tab":
			hw.cursor = 1 - hw.cursor
		case "1":
			hw.cursor = 0
		case "2":
			hw.cursor = 1
		case "esc", "q":
			m.closeModal()
		case "enter", "space":
			if hw.cursor == 0 {
				return m.applyHwAccel("auto")
			}
			hw.step = 1
			hw.cursor = m.currentManualEncoderIndex()
		}
		return nil
	}

	devs := availableManualDevices()
	n := len(devs)
	if n == 0 {
		m.closeModal()
		return nil
	}
	if hw.cursor < 0 || hw.cursor >= n {
		hw.cursor = 0
	}
	switch key {
	case "up", "k", "shift+tab":
		hw.cursor = (hw.cursor - 1 + n) % n
	case "down", "j", "tab":
		hw.cursor = (hw.cursor + 1) % n
	case "1", "2", "3", "4", "5", "6", "7", "8", "9":
		idx := int(key[0] - '1')
		if idx >= 0 && idx < n {
			hw.cursor = idx
		}
	case "b", "backspace", "left":
		hw.step = 0
		hw.cursor = 1
	case "esc", "q":
		m.closeModal()
	case "enter", "space":
		if hw.cursor >= 0 && hw.cursor < n {
			return m.applyHwAccel(devs[hw.cursor].ID)
		}
	}
	return nil
}

func (m *btModel) currentManualEncoderIndex() int {
	devs := availableManualDevices()
	curMode := normalizeHardwareAccel(m.cfg.HardwareAccel)
	curName := hardwareAccelShortName(curMode)
	for i, dev := range devs {
		if strings.EqualFold(dev.ID, curMode) || strings.EqualFold(dev.Name, curName) {
			return i
		}
	}
	return 0
}

func (m *btModel) applyHwAccel(value string) tea.Cmd {
	norm := normalizeHardwareAccel(value)
	m.closeModal()
	return m.set(setHardwareAccel, norm)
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
	case btModalHwAccel:
		return m.hwAccelBox(cols, rows)
	case btModalJunk:
		return m.junkBox(cols, rows)
	case btModalTrash:
		return m.trashBox(cols, rows)
	case btModalStorage:
		return m.storageBox(cols, rows)
	case btModalUploadWorkers:
		return m.uploadWorkersBox(cols, rows)
	case btModalSectionGap:
		return m.sectionGapBox(cols, rows)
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
	esc := "Cancel"
	if c.cancel != nil {
		esc = "Back"
	}
	if c.accept == "Back" {
		body = append(body, "", stMuted.Render("Enter")+"/"+stMuted.Render("Esc")+" Back")
	} else {
		body = append(body, "", stMuted.Render("Enter")+" "+c.accept+"    "+stMuted.Render("Esc")+" "+esc)
	}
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

// hwAccelBox draws the Video Transcoding (Automatic vs Manual) pop-up.
func (m *btModel) hwAccelBox(cols, rows int) []string {
	hw := m.hwAccel
	if hw == nil {
		return nil
	}
	w := btModalWidth(cols, 68)
	inner := max(w-4, 1)
	curMode := normalizeHardwareAccel(m.cfg.HardwareAccel)
	curName := hardwareAccelShortName(curMode)
	autoName := hardwareAccelShortName("auto")

	topBadge := stWhite.Render("Auto - ") + stGreen.Render(autoName)
	if curMode != "auto" {
		topBadge = stWhite.Render("Manual - ") + stGreen.Render(curName)
	}

	renderChoice := func(num int, labelStyled, badge, detail string, selected bool) []string {
		mark := "  "
		if selected {
			mark = stKey.Render("❯") + " "
		}
		head := mark + stKey.Render(fmt.Sprintf("[%d]", num)) + " "
		line := head + labelStyled
		if badge != "" && btWidth(line)+1+btWidth(badge) <= inner {
			line += " " + badge
		}
		desc := stMuted.Render(btTrunc("      "+detail, inner))
		return []string{btTrunc(line, inner), desc}
	}

	devs := availableManualDevices()
	availNames := make([]string, 0, len(devs))
	for _, dev := range devs {
		availNames = append(availNames, dev.Name)
	}

	if hw.step == 0 {
		body := btWrap("Choose how CloudVault transcodes non-native videos (.mkv, .avi, HEVC) for on-the-fly browser playback:", inner)
		body = append(body, "")

		autoBadge := stWhite.Render("[Auto - ") + stGreen.Render(autoName) + stWhite.Render("]")
		if curMode == "auto" {
			autoBadge = stWhite.Render("[✓ Auto - ") + stGreen.Render(autoName) + stWhite.Render("]")
		}
		autoLbl := "Automatic (Recommended)"
		if hw.cursor == 0 {
			autoLbl = stWhite.Render(autoLbl)
		}
		body = append(body, renderChoice(
			1,
			autoLbl,
			autoBadge,
			"Prioritizes discrete GPU (dGPU) → integrated GPU (iGPU) → CPU",
			hw.cursor == 0,
		)...)

		body = append(body, "")
		manBadge := stCyan.Render("[Select…]")
		if curMode != "auto" {
			manBadge = stWhite.Render("[✓ Manual - ") + stGreen.Render(curName) + stWhite.Render("]")
		}
		manLbl := "Manual Encoder"
		if hw.cursor == 1 {
			manLbl = stWhite.Render(manLbl)
		}
		body = append(body, renderChoice(
			2,
			manLbl,
			manBadge,
			"Available on this system: "+strings.Join(availNames, ", "),
			hw.cursor == 1,
		)...)

		body = append(body, "", btTrunc(stMuted.Render("↑↓")+" Move    "+stMuted.Render("Enter")+" Select    "+stMuted.Render("Esc")+" Cancel", inner))
		return btClipHeight(btPopup("Video Transcoding Mode", topBadge, w, body), rows)
	}

	cursor := min(max(hw.cursor, 0), max(len(devs)-1, 0))
	body := btWrap("Select an available encoder for on-the-fly HLS video streaming (only hardware available on this machine is shown):", inner)
	body = append(body, "")
	for i, dev := range devs {
		badge := ""
		if curMode != "auto" && (strings.EqualFold(curMode, dev.ID) || strings.EqualFold(curName, dev.Name)) {
			badge = stGreen.Render("[✓ active]")
		}
		body = append(body, renderChoice(i+1, stGreen.Render(dev.Name), badge, dev.Detail, cursor == i)...)
	}
	body = append(body, "", btTrunc(stMuted.Render("↑↓")+" Move    "+stMuted.Render("Enter")+" Save    "+stMuted.Render("b")+" Back    "+stMuted.Render("Esc")+" Cancel", inner))
	return btClipHeight(btPopup("Manual Video Encoder", topBadge, w, body), rows)
}

// openJunkFilter opens the Junk File Filter pop-up with the current setting
// highlighted.
func (m *btModel) openJunkFilter() tea.Cmd {
	cur := 0
	if !m.cfg.IgnoreOSJunk {
		cur = 1
	}
	m.modal = btModalJunk
	m.junk = &btJunkFilter{cursor: cur}
	return nil
}

// junkKey handles the Junk File Filter pop-up.
func (m *btModel) junkKey(msg tea.KeyPressMsg) tea.Cmd {
	jf := m.junk
	if jf == nil {
		m.closeModal()
		return nil
	}
	switch btKeyName(msg) {
	case "up", "k", "down", "j", "tab", "shift+tab":
		jf.cursor = 1 - jf.cursor
	case "1":
		jf.cursor = 0
	case "2":
		jf.cursor = 1
	case "esc", "q":
		m.closeModal()
	case "enter", "space":
		return m.applyJunkFilter(jf.cursor == 0)
	}
	return nil
}

// applyJunkFilter saves the choice; choosing what is already set changes
// nothing and does not restart the server.
func (m *btModel) applyJunkFilter(on bool) tea.Cmd {
	m.closeModal()
	if on == m.cfg.IgnoreOSJunk {
		word := "OFF"
		if on {
			word = "ON"
		}
		m.setFlash("The junk file filter is already "+word+".", false, btFlashHint)
		return nil
	}
	value := "off"
	if on {
		value = "on"
	}
	return m.set(setIgnoreJunk, value)
}

// junkBox draws the Junk File Filter pop-up.
func (m *btModel) junkBox(cols, rows int) []string {
	jf := m.junk
	if jf == nil {
		return nil
	}
	w := btModalWidth(cols, 68)
	inner := max(w-4, 1)
	on := m.cfg.IgnoreOSJunk

	topBadge := stMuted.Render("OFF")
	if on {
		topBadge = stGreen.Render("ON")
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

	body := btWrap("Windows and macOS drop hidden helper files into folders by themselves: Thumbs.db, .DS_Store, files starting with ._ and a few more.", inner)
	body = append(body, "")
	body = append(body, btWrap(stGreen.Render("ON")+"  hides them from lists and search, and throws them away when they are uploaded.", inner)...)
	body = append(body, btWrap(stWhite.Render("OFF")+" stores and shows them like any other file.", inner)...)
	body = append(body, btWrap(stMuted.Render("Files that are already stored are never deleted. Saving restarts the server."), inner)...)
	body = append(body, "")

	onBadge, offBadge := "", ""
	if on {
		onBadge = stGreen.Render("[✓ current]")
	} else {
		offBadge = stWhite.Render("[✓ current]")
	}
	body = append(body, choice(1, "ON (Recommended)", onBadge, "Hide junk files and discard them on upload", jf.cursor == 0)...)
	body = append(body, "")
	body = append(body, choice(2, "OFF", offBadge, "Keep every file exactly as it is uploaded", jf.cursor == 1)...)
	body = append(body, "", btTrunc(stMuted.Render("↑↓")+" Move    "+stMuted.Render("Enter")+" Select    "+stMuted.Render("Esc")+" Cancel", inner))
	return btClipHeight(btPopup("Junk File Filter", topBadge, w, body), rows)
}

type btUploadWorkersModal struct {
	step    int // 0: 3 choices, 1: evaluate details
	cursor  int // 0: Evaluate, 1: Auto, 2: Manual
	profile system.SystemProfile
}

// openUploadWorkers opens the 3-choice Upload Workers modal.
func (m *btModel) openUploadWorkers() tea.Cmd {
	prof := system.EvaluateSystem(m.cfg.StorageDir)
	cur := 1 // Default to [2] Auto
	if config.NormalizeUploadWorkersMode(m.cfg.UploadWorkersMode) == config.UploadWorkersModeManual {
		cur = 2 // [3] Manual
	}
	m.modal = btModalUploadWorkers
	m.uploadWorkers = &btUploadWorkersModal{
		step:    0,
		cursor:  cur,
		profile: prof,
	}
	return nil
}

// uploadWorkersKey handles keys inside the Upload Workers modal.
func (m *btModel) uploadWorkersKey(msg tea.KeyPressMsg) tea.Cmd {
	uw := m.uploadWorkers
	if uw == nil {
		m.closeModal()
		return nil
	}
	key := btKeyName(msg)

	if uw.step == 0 {
		switch key {
		case "up", "k", "shift+tab":
			uw.cursor = (uw.cursor - 1 + 3) % 3
		case "down", "j", "tab":
			uw.cursor = (uw.cursor + 1) % 3
		case "1":
			uw.cursor = 0
			uw.step = 1
		case "2":
			uw.cursor = 1
			return m.applyUploadWorkersChoice("auto")
		case "3":
			uw.cursor = 2
			return m.openManualUploadWorkers(uw.profile.CeilingWorkers)
		case "esc", "q":
			m.closeModal()
		case "enter", "space":
			switch uw.cursor {
			case 0:
				uw.step = 1
			case 1:
				return m.applyUploadWorkersChoice("auto")
			case 2:
				return m.openManualUploadWorkers(uw.profile.CeilingWorkers)
			}
		}
		return nil
	}

	// Step 1: Hardware Evaluation report
	switch key {
	case "1":
		return m.applyUploadWorkersChoice(strconv.Itoa(uw.profile.OptimalWorkers))
	case "2":
		return m.applyUploadWorkersChoice("auto")
	case "esc", "b", "q":
		uw.step = 0
	case "enter", "space":
		return m.applyUploadWorkersChoice(strconv.Itoa(uw.profile.OptimalWorkers))
	}
	return nil
}

func (m *btModel) applyUploadWorkersChoice(val string) tea.Cmd {
	m.closeModal()
	return m.set(setUploadWorkers, val)
}

func (m *btModel) openManualUploadWorkers(ceiling int) tea.Cmd {
	current := normalizeUploadWorkers(m.cfg.UploadWorkers)
	return m.openEdit(&btEdit{
		key:     setUploadWorkers,
		title:   "Manual Upload Workers",
		current: fmt.Sprintf("%d (evaluator limit: %d on this system)", current, ceiling),
		help:    fmt.Sprintf("Enter the number of simultaneous upload workers (1 to %d). More workers speed up multi-file transfers on fast networks; fewer workers reduce disk and Wi-Fi contention. Blank keeps current.", ceiling),
		submit: func(m *btModel, value string) tea.Cmd {
			if value == "" {
				m.closeModal()
				m.setFlash("Nothing was changed.", false, btFlashHint)
				return nil
			}
			n, err := strconv.Atoi(strings.TrimSpace(value))
			if err != nil {
				m.edit.err = "Please enter a valid whole number"
				return nil
			}
			if n < 1 {
				m.edit.err = "Must be at least 1 worker"
				return nil
			}
			if n > ceiling {
				m.edit.err = fmt.Sprintf("Cannot exceed the evaluator limit of %d on this system", ceiling)
				return nil
			}
			m.edit.token = m.token + 1
			return m.set(setUploadWorkers, strconv.Itoa(n))
		},
	})
}

// uploadWorkersBox renders the Upload Workers pop-up.
func (m *btModel) uploadWorkersBox(cols, rows int) []string {
	uw := m.uploadWorkers
	if uw == nil {
		return nil
	}
	w := btModalWidth(cols, 68)
	inner := max(w-4, 1)
	curVal := normalizeUploadWorkers(m.cfg.UploadWorkers)
	isAuto := config.NormalizeUploadWorkersMode(m.cfg.UploadWorkersMode) == config.UploadWorkersModeAuto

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

	if uw.step == 0 {
		topBadge := stWhite.Render(fmt.Sprintf("%d threads", curVal))
		if isAuto {
			topBadge = stGreen.Render("Auto") + stWhite.Render(fmt.Sprintf(" (%d)", curVal))
		}

		body := btWrap("Sets how many files can upload simultaneously. More workers speed up multi-file batch transfers on fast networks; fewer workers reduce disk and Wi-Fi contention.", inner)
		body = append(body, "")

		autoBadge, manualBadge := "", ""
		if isAuto {
			autoBadge = stGreen.Render("[✓ active]")
		} else {
			manualBadge = stWhite.Render("[✓ active]")
		}

		body = append(body, choice(1, "Evaluate System", "", "Inspect CPU, storage drive, and network to check optimal tuning", uw.cursor == 0)...)
		body = append(body, "")
		body = append(body, choice(2, "Automatic (Recommended)", autoBadge, "Auto-tune upload workers dynamically on every server startup", uw.cursor == 1)...)
		body = append(body, "")
		body = append(body, choice(3, "Manual Input", manualBadge, fmt.Sprintf("Set custom worker count (1 to %d ceiling on this system)", uw.profile.CeilingWorkers), uw.cursor == 2)...)
		body = append(body, "", btTrunc(stMuted.Render("↑↓")+" Move    "+stMuted.Render("Enter")+" Select    "+stMuted.Render("Esc")+" Cancel", inner))
		return btClipHeight(btPopup("Upload Workers", topBadge, w, body), rows)
	}

	// Step 1: System Evaluation Report
	topBadge := stGreen.Render(fmt.Sprintf("Optimal: %d", uw.profile.OptimalWorkers))
	body := []string{
		stKey.Render("Hardware Evaluation & Bottleneck Analysis:"),
		"",
		btTrunc("  • Storage:  "+uw.profile.DriveDescription, inner),
		btTrunc("  • Network:  "+uw.profile.NetworkDesc, inner),
	}
	cpuStr := fmt.Sprintf("  • CPU:      %d Hardware Threads", uw.profile.CPUThreads)
	if uw.profile.HasHardwareSHA {
		cpuStr += " (SHA-NI hardware accelerated)"
	}
	body = append(body, btTrunc(cpuStr, inner), "")
	body = append(body,
		btTrunc(fmt.Sprintf("  Recommended Optimal: %s", stGreen.Render(fmt.Sprintf("%d workers", uw.profile.OptimalWorkers))), inner),
		btTrunc(fmt.Sprintf("  Safe System Ceiling: %s", stWhite.Render(fmt.Sprintf("%d workers", uw.profile.CeilingWorkers))), inner),
		stMuted.Render(btTrunc("  Tuning reason: "+uw.profile.Reason, inner)),
		"",
	)
	body = append(body, choice(1, fmt.Sprintf("Apply Optimal (%d workers)", uw.profile.OptimalWorkers), "", "Save and apply this evaluated optimal worker count", true)...)
	body = append(body, "")
	body = append(body, btTrunc(stMuted.Render("1")+" Apply Optimal    "+stMuted.Render("Esc/b")+" Back", inner))
	return btClipHeight(btPopup("System Hardware Evaluation", topBadge, w, body), rows)
}

// btSectionGapModal is the slider pop-up for configuring the horizontal gap
// between side-by-side dashboard panels.
type btSectionGapModal struct {
	value int // 0..10
}

// openSectionGap opens the Section Gap slider pop-up initialized to the
// current gap.
func (m *btModel) openSectionGap() tea.Cmd {
	m.modal = btModalSectionGap
	m.gapModal = &btSectionGapModal{
		value: m.sectionGap(),
	}
	return nil
}

// sectionGapKey handles slider movement, saving, and cancellation in the
// Section Gap pop-up.
func (m *btModel) sectionGapKey(msg tea.KeyPressMsg) tea.Cmd {
	sg := m.gapModal
	if sg == nil {
		m.closeModal()
		return nil
	}
	switch key := btKeyName(msg); key {
	case "left", "h", "down", "j", "-":
		sg.value = max(sg.value-1, btSectionGapMin)
	case "right", "l", "up", "k", "+", "=":
		sg.value = min(sg.value+1, btSectionGapMax)
	case "home":
		sg.value = btSectionGapMin
	case "end":
		sg.value = btSectionGapMax
	case "r":
		sg.value = btSectionGapDefault
	case "0", "1", "2", "3", "4", "5", "6", "7", "8", "9":
		sg.value = int(key[0] - '0')
	case "esc", "q":
		m.closeModal()
	case "enter", "space":
		val := sg.value
		m.closeModal()
		m.cfg.SectionGap = config.IntPtr(val)
		btSectionPadding = val
		btSectionGap = val
		return m.set(setSectionGap, strconv.Itoa(val))
	}
	return nil
}

// btSliderBar draws an interactive discrete slider bar from minVal to maxVal.
func btSliderBar(val, minVal, maxVal, maxWidth int) string {
	steps := maxVal - minVal
	if steps <= 0 {
		return stBorder.Render("[") + stKey.Render("●") + stBorder.Render("]")
	}
	// Decide segment width per step so the slider looks balanced.
	segW := 3
	minLabel := fmt.Sprintf("%d (min) ", minVal)
	maxLabel := fmt.Sprintf(" %d (max)", maxVal)
	overhead := btWidth(minLabel) + btWidth(maxLabel) + 3 // brackets + knob
	for segW > 1 && overhead+steps*segW > maxWidth {
		segW--
	}

	var track strings.Builder
	track.WriteString(stBorder.Render("["))
	for i := minVal; i <= maxVal; i++ {
		if i == val {
			track.WriteString(stKey.Render("●"))
		} else if i < val {
			track.WriteString(stGreen.Render("■"))
		} else {
			track.WriteString(stTrack.Render("─"))
		}
		if i < maxVal && segW > 1 {
			fill := strings.Repeat("─", segW-1)
			if i < val {
				track.WriteString(stGreen.Render(fill))
			} else {
				track.WriteString(stTrack.Render(fill))
			}
		}
	}
	track.WriteString(stBorder.Render("]"))

	full := stMuted.Render(minLabel) + track.String() + stMuted.Render(maxLabel)
	if btWidth(full) <= maxWidth {
		return full
	}
	if btWidth(track.String()) <= maxWidth {
		return track.String()
	}
	return btTrunc(track.String(), maxWidth)
}

// sectionGapBox renders the Section Gap slider pop-up.
func (m *btModel) sectionGapBox(cols, rows int) []string {
	sg := m.gapModal
	if sg == nil {
		return nil
	}
	w := btModalWidth(cols, 68)
	inner := max(w-4, 1)

	valWord := fmt.Sprintf("%d spaces", sg.value)
	if sg.value == 1 {
		valWord = "1 space"
	}
	topBadge := stGreen.Render(valWord)

	body := btWrap("Adjusts the horizontal gap between side-by-side panels on Monitor and Quick Actions & Settings.", inner)
	body = append(body, "")

	slider := btSliderBar(sg.value, btSectionGapMin, btSectionGapMax, inner)
	body = append(body, btCenter(slider, inner))

	note := ""
	switch sg.value {
	case btSectionGapMin:
		note = " (panels touch)"
	case btSectionGapDefault:
		note = " (default)"
	case btSectionGapMax:
		note = " (maximum)"
	}
	valLine := stMuted.Render("Selected: ") + stWhite.Render(valWord) + stMuted.Render(note)
	body = append(body, btCenter(valLine, inner))

	// Visual border spacing preview
	gapPreview := stBorder.Render("──╮") + strings.Repeat("·", sg.value) + stBorder.Render("╭──")
	body = append(body, "", btCenter(stMuted.Render("Preview: ")+gapPreview, inner))

	body = append(body, "", btTrunc(stMuted.Render("←→")+" Slide    "+stMuted.Render("r")+" Default (2)    "+stMuted.Render("Enter")+" Save    "+stMuted.Render("Esc")+" Cancel", inner))
	return btClipHeight(btPopup("Section Gap", topBadge, w, body), rows)
}
