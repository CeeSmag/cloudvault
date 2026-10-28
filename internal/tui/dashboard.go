package tui

// Top-level dashboard shell and Bubble Tea model.
//
// Hierarchy:
//   dashboard.go -> top-level shell, header, tab bar, footer, and Bubble Tea loop
//   page.go      -> page abstraction and 1-to-4 section layout engine
//   section.go   -> section model, menu rendering, and cursor/panel navigation
//   sections.go  -> concrete page & section registry and telemetry builders
//   options.go   -> section options, add-ons/extensions, badges, actions, and modals

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
)

// btView is one full-screen view (the main dashboard or a sub-screen).
type btView int

const (
	btViewDash btView = iota
	btViewNet
	btViewTS
	btViewDiag
	btViewLogs
	btViewStreams
)

// btDashPage identifies a page in the main dashboard tab bar.
type btDashPage int

const (
	btDashMonitor btDashPage = iota // Page 1: CloudVault System & Tailscale Mesh & Proxy
	btDashSetup                     // Page 2: First-Time Setup
	btDashActions                   // Page 3: Quick Actions & Settings
	btDashTheme                     // Page 4: Theme
)

const btDashPageCount = 4

// btModalKind is the pop-up on top of the page, if any.
type btModalKind int

const (
	btModalNone btModalKind = iota
	btModalEdit
	btModalConfirm
	btModalTyped
	btModalStop
	btModalDoctor
	btModalErrors
	btModalExport
	btModalLogin
	btModalHwAccel
	btModalJunk
	btModalTrash
	btModalStorage
	btModalUploadWorkers
	btModalSectionGap
)

// btExitKind is what the caller should do once the program has quit.
type btExitKind int

const (
	btExitNormal btExitKind = iota
	btExitUninstall
)

// Flash durations: a hint is a nudge, an action result is something the user
// may want to read twice.
const (
	btFlashHint   = 2500 * time.Millisecond
	btFlashResult = 6 * time.Second
)

// btModel is the whole dashboard state.
type btModel struct {
	b      dashBackend
	now    func() time.Time
	done   chan struct{}
	exec   btHandover
	ticker func(time.Duration) tea.Cmd

	cols, rows int

	view     btView
	stack    []btView // views to come back to
	dashPage btDashPage
	pageSect [btDashPageCount]int
	pageCur  [btDashPageCount][]int

	// addons holds dynamically registered options/plugins/extensions keyed by section id.
	addons map[string][]btItem

	snap dashSnapshot
	diag diagSnapshot
	net  []tsSample
	cfg  Config

	ticks int // wake-ups so far, for the spinner

	sect   int    // which interactive section has the cursor
	cur    []int  // cursor row per interactive section
	digits string // the number typed so far, e.g. "1" waiting for "0"

	scroll      int // scroll offset of the open page
	modalScroll int // scroll offset of the open pop-up
	logRows     int // log rows at the last refresh, so a scrolled-up view can hold still

	flash      string
	flashBad   bool
	flashUntil time.Time

	modal         btModalKind
	edit          *btEdit
	confirm       *btConfirm
	typed         *btTyped
	login         *btLogin
	hwAccel       *btHwAccel
	junk          *btJunkFilter
	trash         *btTrash
	storage       *btStorage
	uploadWorkers *btUploadWorkersModal
	gapModal      *btSectionGapModal
	export        exportResult

	token int // request counter; answers carry the token they belong to

	// pendingApply is the setting just saved whose restart is under way, so
	// a failed restart can say the value is saved but not in effect.
	pendingApply string

	afterReset    bool // a reset just happened, so a new password is being set
	exit          btExitKind
	exitMsg       string
	deleteStorage bool
	quitting      bool
}

// newBTModel builds the dashboard on a backend.
func newBTModel(b dashBackend) *btModel {
	m := &btModel{
		b:      b,
		now:    time.Now,
		done:   make(chan struct{}),
		exec:   btRealHandover,
		ticker: btTickCmd,
		cur:    []int{0, 0},
	}
	m.sync()
	return m
}

// sync copies the latest data out of the backend. It is the only place the
// model reads from it outside a command.
func (m *btModel) sync() {
	m.snap = m.b.Snapshot()
	m.diag = m.b.Diag()
	m.net = m.b.NetSamples()
	m.cfg = m.b.Config()
	if m.cfg.SectionGap != nil {
		gap := m.cfg.EffectiveSectionGap()
		btSectionPadding = gap
		btSectionGap = gap
	}
}

// holdLogView keeps the lines being read in place when new ones arrive. The
// log offset counts the rows hidden below the window, so without this every
// new entry would slide a scrolled-up view one row towards the present. At
// the live edge nothing moves and the page keeps following the newest line.
func (m *btModel) holdLogView() {
	if m.view != btViewLogs || m.cols <= 4 {
		m.logRows = 0
		return
	}
	_, _, rows := m.logsContent(m.cols - 4)
	if m.scroll > 0 && m.logRows > 0 && len(rows) > m.logRows {
		m.scroll = min(m.scroll+len(rows)-m.logRows, max(m.pageScrollMax(), 0))
	}
	m.logRows = len(rows)
}

// Init starts the clock and subscribes to the collectors. The collectors
// themselves are started by the caller, so a test can drive the model without
// probing the machine.
func (m *btModel) Init() tea.Cmd {
	return tea.Batch(m.ticker(btFrameInterval), btWaitUpdated(m.b, m.done))
}

// Update handles one message. Every state change in the dashboard happens
// here, on the Bubble Tea loop.
func (m *btModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.cols, m.rows = msg.Width, msg.Height
		return m, nil
	case btTickMsg:
		return m, m.onTick(time.Time(msg))
	case btDataMsg:
		m.sync()
		m.holdLogView()
		return m, btWaitUpdated(m.b, m.done)
	case btResultMsg:
		return m, m.onResult(msg)
	case btExportMsg:
		m.export = msg.res
		return m, nil
	case btSudoMsg:
		return m, m.onSudo(msg)
	case btJournalMsg:
		return m, btRefreshCmd(m.b)
	case tea.KeyPressMsg:
		return m, m.onKey(msg)
	}
	return m, nil
}

// View renders the current frame. The highlighted row is the cursor, so the
// terminal's own cursor stays hidden.
//
// The mouse is never captured (see btEnableAltScroll): with mouse reporting
// off the terminal keeps the mouse, so text can be selected by dragging on
// every page, and the wheel reaches the dashboard as arrow keys.
func (m *btModel) View() tea.View {
	v := tea.NewView(m.render(m.cols, m.rows))
	v.AltScreen = true
	v.MouseMode = tea.MouseModeNone
	v.WindowTitle = "CloudVault"
	return v
}

// render is the frame as one string: rows cols wide, joined by newlines.
func (m *btModel) render(cols, rows int) string {
	if cols <= 0 || rows <= 0 {
		return ""
	}
	return strings.Join(btFrame(m.screen(cols, rows), cols, rows), "\n")
}

// screen builds the active page and, when one is open, the pop-up over it.
func (m *btModel) screen(cols, rows int) []string {
	if cols < btMinCols || rows < btMinRows {
		return btTooSmallNotice(cols, rows)
	}
	var s []string
	switch m.view {
	case btViewNet, btViewTS:
		s = m.subScreen(cols, rows)
	case btViewDiag:
		s = m.diagScreen(cols, rows)
	case btViewLogs, btViewStreams:
		s = m.textPageScreen(cols, rows)
	default:
		s = m.dashScreen(cols, rows)
	}
	if m.modal != btModalNone {
		return btOverlay(btFrame(s, cols, rows), m.modalBox(cols, rows), cols, rows)
	}
	return s
}

// dashScreen draws the active dashboard page with header, tab bar, body, and footer.
func (m *btModel) dashScreen(cols, rows int) []string {
	body := rows - 3 // 1 header, 1 tab bar, 1 footer
	if body < 1 {
		body = 1
	}
	tabBar := m.dashTabBar(cols)
	lines := m.renderPage(m.currentDashPage(), cols, body)
	out := append([]string{m.dashHeader(cols), tabBar}, btFrame(lines, cols, body)...)
	return append(out, m.dashFooter(cols))
}

// header is the strip along the top of every page.
func (m *btModel) header(cols int, segs []btSegment) string {
	return btPanelTop("", btFitSegments(segs, cols-8), cols)
}

// dashHeader names the program, the machine and the time, dropping the least
// useful part first when the terminal narrows.
func (m *btModel) dashHeader(cols int) string {
	met := m.snap.Met
	segs := []btSegment{
		{text: stWhite.Render("CloudVault v" + Version), prio: 100},
		{text: stCyan.Render(met.Hostname), prio: 60},
		{text: stMuted.Render(fmt.Sprintf("%s (%d Cores)", met.OSName, max(met.CloudThreads, 0))), prio: 20},
		{text: stMuted.Render(fmt.Sprintf("Load: %.2f", met.Load1m)), prio: 40},
		{text: stGreen.Render(m.clock()), prio: 80},
	}
	return m.header(cols, segs)
}

// dashTabBar renders the tab navigation bar across the top of the dashboard pages.
func (m *btModel) dashTabBar(cols int) string {
	pages := m.dashPages()
	active := m.dashPage

	parts := make([]string, 0, len(pages))
	for i, p := range pages {
		num := strconv.Itoa(i + 1)
		label := p.tabLabel(m, cols, p.id == active)
		if p.id == active {
			parts = append(parts, stBorder.Render("[")+stWhite.Render(num)+" "+stGreen.Render("●")+" "+stTitle.Render(label)+stBorder.Render("]"))
		} else {
			parts = append(parts, stMuted.Render(num+" "+label))
		}
	}

	sep := stBorder.Render(" │ ")
	tabs := " " + strings.Join(parts, sep)
	hint := stKey.Render("[Tab]") + " " + stMuted.Render("Next Page") + " "

	if btWidth(tabs)+btWidth(hint)+2 <= cols {
		return btPad(tabs, cols-btWidth(hint)) + hint
	}
	hint = stKey.Render("[Tab]") + " "
	if btWidth(tabs)+btWidth(hint)+1 <= cols {
		return btPad(tabs, cols-btWidth(hint)) + hint
	}
	return btFit(tabs, cols)
}

// footer is the bottom row: a live spinner, the key hints (or the latest
// result, which takes their place), and the number being typed.
func (m *btModel) footer(cols int, mode string, hints []btHint) string {
	left := " " + stGreen.Render(btSpinner(m.ticks)) + " " + stWhite.Render(mode)
	right := ""
	if m.digits != "" {
		right = stKey.Render("#"+m.digits) + " "
	}
	budget := cols - btWidth(left) - btWidth(right) - 3
	body := btFitHints(hints, budget)
	if m.flash != "" {
		style := stMint
		if m.flashBad {
			style = stAmber
		}
		body = style.Render(btTrunc(m.flash, max(budget, 0)))
	}
	row := left + stBorder.Render(" │ ") + body
	return btFit(btPad(row, cols-btWidth(right))+right, cols)
}

// dashFooter is the dashboard's hint bar. Quit has the highest priority, so
// it is the one hint that never disappears.
func (m *btModel) dashFooter(cols int) string {
	pages := m.dashPages()
	cur := m.currentDashPage()
	nextNum := (int(cur.id)+1)%len(pages) + 1
	nextLabel := fmt.Sprintf("Page %d/%d", nextNum, len(pages))
	var hints []btHint
	if cur.hints != nil {
		hints = cur.hints(m, nextLabel)
	}
	return m.footer(cols, "LIVE 1s", hints)
}

// onTick advances everything that moves on its own.
func (m *btModel) onTick(now time.Time) tea.Cmd {
	m.ticks++
	if m.flash != "" && now.After(m.flashUntil) {
		m.flash, m.flashBad = "", false
	}
	cmds := []tea.Cmd{m.ticker(btFrameInterval)}
	if cmd := m.trackLogin(now); cmd != nil {
		cmds = append(cmds, cmd)
	}
	return tea.Batch(cmds...)
}

// btRestartSettings are read by the server when it starts: saving one
// restarts a running server so it takes effect.
var btRestartSettings = map[string]bool{
	setStorageLimit: true, setDiskReserve: true, setIgnoreJunk: true, setHardwareAccel: true, setUploadWorkers: true,
}

// onResult turns a backend answer into a footer message, and carries on the
// few flows that need a second step: some settings only take effect after a
// restart, and a reset leaves the server with no password at all.
func (m *btModel) onResult(msg btResultMsg) tea.Cmd {
	// An editor still waiting for this answer shows the error itself, so the
	// value stays on screen to be corrected.
	if msg.kind == "set" && m.modal == btModalEdit && m.edit != nil && m.edit.token == msg.token {
		if msg.err != nil {
			m.edit.err = btOneLine(msg.err.Error())
			return nil
		}
		m.closeModal()
	}

	switch {
	case msg.tag == actStopForExit:
		m.exitMsg = msg.text
		if msg.err != nil {
			m.exitMsg = "CloudVault could not be stopped: " + btOneLine(msg.err.Error())
		}
		m.quitting = true
		return tea.Quit

	case msg.kind == "set" && btRestartSettings[msg.tag] && msg.err == nil:
		if m.snap.CVOnline {
			m.pendingApply = btOneLine(msg.text)
			return m.do(actRestart, "", m.pendingApply+" Restarting the server…")
		}
		m.setFlash("✓ "+btOneLine(msg.text)+" It applies when the server starts.", false, btFlashResult)
		return btRefreshCmd(m.b)

	case msg.kind == "do" && msg.tag == actRestart && errors.Is(msg.err, errRestartNeedsSudo):
		// The server could not restart itself: the sudo restart is left.
		return m.do(actRestartSudo, "", "Restarting needs administrator rights…")

	case msg.kind == "do" && (msg.tag == actRestart || msg.tag == actRestartSudo) && m.pendingApply != "":
		saved := m.pendingApply
		m.pendingApply = ""
		if msg.err != nil {
			m.setFlash("✗ "+saved+" It is saved, but the server did not restart ("+btOneLine(msg.err.Error())+
				"), so it still uses the old value. [8] Restart Server tries again.", true, btFlashResult)
		} else {
			m.setFlash("✓ "+saved+" The server restarted and uses it now.", false, btFlashResult)
		}
		return btRefreshCmd(m.b)

	case msg.kind == "set" && msg.tag == setPassword && msg.err == nil && m.afterReset:
		m.afterReset = false
		m.flashResult(msg.text, nil)
		if m.snap.CVOnline {
			return m.confirmRestartAfterPassword()
		}
		return btRefreshCmd(m.b)

	case msg.kind == "do" && msg.tag == actResetAll && msg.err == nil:
		m.flashResult(msg.text, nil)
		m.afterReset = true
		return m.askNewPassword()
	}

	m.flashResult(msg.text, msg.err)
	if msg.err == nil {
		return btRefreshCmd(m.b)
	}
	return nil
}

// onSudo continues (or abandons) the action that needed administrator rights.
func (m *btModel) onSudo(msg btSudoMsg) tea.Cmd {
	if msg.err != nil {
		if saved := m.pendingApply; saved != "" && msg.action == actRestartSudo {
			// The setting was saved before the restart was attempted.
			m.pendingApply = ""
			m.setFlash("✗ "+saved+" It is saved, but the server was not restarted: administrator rights (sudo) were not granted. "+
				"It still uses the old value until [8] Restart Server.", true, btFlashResult)
			return btRefreshCmd(m.b)
		}
		m.setFlash("✗ Administrator rights (sudo) were not granted; nothing was changed.", true, btFlashResult)
		return nil
	}
	m.token++
	return btDoCmd(m.b, m.token, msg.action, msg.arg)
}

// do runs a backend action, asking for administrator rights first when the
// action needs them and they are not cached yet.
func (m *btModel) do(action, arg, pending string) tea.Cmd {
	if pending != "" {
		m.setFlash(pending, false, btFlashHint)
	}
	if m.b.NeedsSudo(action) && !m.b.SudoReady() {
		return m.exec("sudo", m.b.SudoAuth, func(err error) tea.Msg {
			return btSudoMsg{action: action, arg: arg, err: err}
		})
	}
	m.token++
	return btDoCmd(m.b, m.token, action, arg)
}

// set saves one setting and reports the result in the footer.
func (m *btModel) set(key, value string) tea.Cmd {
	m.token++
	return btSetCmd(m.b, m.token, key, value)
}

// setFlash shows a message in the footer for d.
func (m *btModel) setFlash(text string, bad bool, d time.Duration) {
	m.flash, m.flashBad = text, bad
	m.flashUntil = m.now().Add(d)
}

// flashResult shows the outcome of an action: a tick for success, a cross and
// the reason for a failure.
func (m *btModel) flashResult(text string, err error) {
	switch {
	case err != nil:
		msg := btOneLine(err.Error())
		if text != "" {
			msg = btOneLine(text) + " " + msg
		}
		m.setFlash("✗ "+msg, true, btFlashResult)
	case text != "":
		m.setFlash("✓ "+btOneLine(text), false, btFlashResult)
	}
}

// setView opens a page, remembering the one it came from, and tells the
// backend which extra probes the new page needs.
func (m *btModel) setView(v btView) {
	if v != m.view {
		m.stack = append(m.stack, m.view)
	}
	m.view = v
	m.sect = 0
	m.cur = make([]int, len(m.sections()))
	if len(m.cur) == 0 {
		m.cur = []int{0}
	}
	m.digits = ""
	m.scroll = 0
	m.b.WantDiag(v == btViewDiag || v == btViewLogs || v == btViewStreams, v == btViewLogs)
}

// back returns to the page the current one was opened from.
func (m *btModel) back() {
	if len(m.stack) == 0 {
		m.gotoView(btViewDash)
		return
	}
	prev := m.stack[len(m.stack)-1]
	m.stack = m.stack[:len(m.stack)-1]
	m.gotoView(prev)
}

// gotoView switches page without touching the back stack.
func (m *btModel) gotoView(v btView) {
	m.view = v
	m.sect = 0
	m.cur = make([]int, max(len(m.sections()), 1))
	m.digits = ""
	m.scroll = 0
	m.b.WantDiag(v == btViewDiag || v == btViewLogs || v == btViewStreams, v == btViewLogs)
}

// setInitialView configures the opening page of the dashboard and prepares
// the navigation stack so exiting/returning behaves naturally.
func (m *btModel) setInitialView(v btView) {
	if v == btViewDash {
		return
	}
	if v == btViewLogs {
		// When starting directly on live logs, set up the back-stack so
		// going back walks [15] Diagnostics & Logs -> Dashboard.
		m.stack = []btView{btViewDash, btViewDiag}
		m.gotoView(btViewLogs)
		return
	}
	m.stack = []btView{btViewDash}
	m.gotoView(v)
}

// sections returns the current view's interactive menu sections, panel by panel.
func (m *btModel) sections() []btSection {
	switch m.view {
	case btViewNet:
		return m.netSections()
	case btViewTS:
		return m.tsSections()
	case btViewDiag:
		return m.diagSections()
	case btViewLogs, btViewStreams:
		return nil
	default:
		return m.interactiveSections(m.currentDashPage().sections(m))
	}
}

// nextDashPage cycles between the dashboard pages.
func (m *btModel) nextDashPage(delta int) {
	m.digits = ""
	oldPage := m.dashPage
	if oldPage >= 0 && int(oldPage) < btDashPageCount {
		m.pageSect[oldPage] = m.sect
		m.pageCur[oldPage] = append([]int(nil), m.cur...)
	}

	m.dashPage = (m.dashPage + btDashPage(delta)%btDashPageCount + btDashPageCount) % btDashPageCount

	newPage := m.dashPage
	secs := m.sections()
	m.sect = 0
	if newPage >= 0 && int(newPage) < btDashPageCount && m.pageSect[newPage] < len(secs) {
		m.sect = m.pageSect[newPage]
	}
	m.cur = make([]int, max(len(secs), 1))
	if newPage >= 0 && int(newPage) < btDashPageCount && len(m.pageCur[newPage]) == len(secs) {
		copy(m.cur, m.pageCur[newPage])
	}
}

// setDashPage switches directly to a dashboard page and focuses a section and item.
func (m *btModel) setDashPage(page btDashPage, sect, idx int) {
	if page < 0 || int(page) >= btDashPageCount {
		return
	}
	if m.dashPage != page {
		oldPage := m.dashPage
		if oldPage >= 0 && int(oldPage) < btDashPageCount {
			m.pageSect[oldPage] = m.sect
			m.pageCur[oldPage] = append([]int(nil), m.cur...)
		}
		m.dashPage = page
	}
	secs := m.sections()
	m.sect = 0
	if sect >= 0 && sect < len(secs) {
		m.sect = sect
	}
	m.cur = make([]int, max(len(secs), 1))
	m.setCursor(m.sect, idx)
}

// btOneLine flattens a backend message so it cannot break the footer.
func btOneLine(s string) string {
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, "\r", " ")
	return strings.Join(strings.Fields(s), " ")
}

// clock is the time in the header.
func (m *btModel) clock() string { return m.now().Format("15:04:05") }
