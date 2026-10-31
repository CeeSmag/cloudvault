package tui

// Top-level dashboard shell and plugin-driven Bubble Tea engine.
//
// Hierarchy:
//   dashboard.go  -> top-level shell, header, tab bar, footer, and plugin registries
//   page.go       -> page abstraction and 1-to-4 section layout engine
//   section.go    -> section model, menu rendering, and cursor/panel navigation
//   sections.go   -> dashboard page registry and Monitor telemetry sections
//   engine_api.go -> exported engine API for the internal/tui/addons package

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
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
	btDashSetup                     // Page 2: First-Time Setup, Quick Actions & Settings
	btDashTheme                     // Page 3: Theme

	// btDashActions aliases btDashSetup since Quick Actions and Settings live on Page 2.
	btDashActions = btDashSetup
)

// btModalKind identifies the kind of pop-up open on top of the page, if any.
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
	btModalWebapp
	btModalTrash
	btModalStorage
	btModalUploadWorkers
	btModalSectionGap
	btModalColorTheme
)

// btExitKind is what the caller should do once the program has quit.
type btExitKind int

const (
	btExitNormal btExitKind = iota
	btExitUninstall
)

var (
	exitHandlersMu     sync.RWMutex
	globalExitHandlers = make(map[btExitKind]func(b dashBackend, deleteStorage bool))
)

// btRegisterExitHandler registers a global callback invoked after the program terminates.
func btRegisterExitHandler(kind btExitKind, fn func(b dashBackend, deleteStorage bool)) {
	exitHandlersMu.Lock()
	defer exitHandlersMu.Unlock()
	globalExitHandlers[kind] = fn
}

// Flash durations: a hint is a nudge, an action result is something the user
// may want to read twice.
const (
	btFlashHint   = 2500 * time.Millisecond
	btFlashResult = 6 * time.Second
)

// Modal is an interactive pop-up overlay managed by the engine and implemented
// by an add-on plugin.
type Modal interface {
	Kind() btModalKind
	HandleKey(m *btModel, msg tea.KeyPressMsg) tea.Cmd
	Render(m *btModel, cols, rows int) []string
}

// ScrollableModal is an optional interface implemented by modals whose body can
// be scrolled with arrow/page/home/end keys or the mouse wheel.
type ScrollableModal interface {
	Modal
	ScrollMax(m *btModel, cols, rows int) int
}

// ResultModal is an optional interface implemented by modals that inspect
// backend result messages while open (such as an input editor displaying an error).
type ResultModal interface {
	Modal
	OnResult(m *btModel, msg btResultMsg) (handled bool, cmd tea.Cmd)
}

// SubView is a full-screen sub-page plugin registered with the dashboard engine.
type SubView interface {
	Render(m *btModel, cols, rows int) []string
	Sections(m *btModel) []btSection
	HandleKey(m *btModel, key string) tea.Cmd
	ScrollSurface(m *btModel) (btScroll, bool)
	OnDataUpdated(m *btModel)
}

var (
	pluginInstallersMu sync.RWMutex
	pluginInstallers   []func(*btModel)
)

// RegisterPluginInstaller registers an initializer that attaches add-on
// options, sections, modals, sub-views, and shortcuts to every new dashboard model.
func RegisterPluginInstaller(fn func(*btModel)) {
	pluginInstallersMu.Lock()
	defer pluginInstallersMu.Unlock()
	pluginInstallers = append(pluginInstallers, fn)
}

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
	pageSect map[btDashPage]int
	pageCur  map[btDashPage][]int

	// Plugin registries populated by add-ons (or tests).
	windowTitle            string
	headerBuilder          func(*btModel) []btSegment
	pages                  []btPage
	sectionBuilders        map[string]func(*btModel) btSection
	tabBadges              map[string]func(*btModel) string
	addons                 map[string][]btItem
	subViews               map[btView]SubView
	shortcuts              map[string]func(*btModel) tea.Cmd
	restartSettings        map[string]bool
	ctrlQHandler           func(*btModel) tea.Cmd
	invalidKeyHint         func(*btModel, string) string
	registeredPageSections map[btDashPage][]string
	tickHooks              []func(*btModel, time.Time) tea.Cmd
	resultHooks            []func(*btModel, btResultMsg) (bool, tea.Cmd)
	serviceOnlineChecker   func(*btModel) bool
	dataHooks              []func(*btModel)
	pluginState            map[string]any

	snap dashSnapshot
	diag diagSnapshot
	net  []tsSample
	cfg  Config

	ticks         int // wake-ups so far, for the spinner
	frameInterval time.Duration

	sect   int    // which interactive section has the cursor
	cur    []int  // cursor row per interactive section
	digits string // the number typed so far, e.g. "1" waiting for "0"

	scroll      int // scroll offset of the open page
	modalScroll int // scroll offset of the open pop-up
	logRows     int // log rows at the last refresh, so a scrolled-up view can hold still

	flash      string
	flashBad   bool
	flashUntil time.Time

	modal       btModalKind
	activeModal Modal
	export      exportResult

	token int // request counter; answers carry the token they belong to

	// pendingApply is the setting just saved whose restart is under way, so
	// a failed restart can say the value is saved but not in effect.
	pendingApply string

	afterReset    bool // a reset just happened, so a new password is being set
	exit          btExitKind
	exitMsg       string
	deleteStorage bool
	exitHandlers  map[btExitKind]func(b dashBackend, deleteStorage bool)
	quitting      bool
}

// newBTModel builds the dashboard on a backend and runs any registered plugin installers.
func newBTModel(b dashBackend) *btModel {
	exitHandlersMu.RLock()
	handlers := make(map[btExitKind]func(b dashBackend, deleteStorage bool), len(globalExitHandlers))
	for k, v := range globalExitHandlers {
		handlers[k] = v
	}
	exitHandlersMu.RUnlock()

	m := &btModel{
		b:                      b,
		now:                    time.Now,
		done:                   make(chan struct{}),
		exec:                   btRealHandover,
		ticker:                 btTickCmd,
		frameInterval:          btFrameInterval,
		cur:                    []int{0, 0},
		pageSect:               make(map[btDashPage]int),
		pageCur:                make(map[btDashPage][]int),
		sectionBuilders:        make(map[string]func(*btModel) btSection),
		tabBadges:              make(map[string]func(*btModel) string),
		addons:                 make(map[string][]btItem),
		subViews:               make(map[btView]SubView),
		shortcuts:              make(map[string]func(*btModel) tea.Cmd),
		restartSettings:        make(map[string]bool),
		registeredPageSections: make(map[btDashPage][]string),
		pluginState:            make(map[string]any),
		exitHandlers:           handlers,
	}
	pluginInstallersMu.RLock()
	installers := append([]func(*btModel){}, pluginInstallers...)
	pluginInstallersMu.RUnlock()
	for _, fn := range installers {
		fn(m)
	}
	m.sync()
	return m
}

func (m *btModel) registerExitHandler(kind btExitKind, fn func(b dashBackend, deleteStorage bool)) {
	if m.exitHandlers == nil {
		m.exitHandlers = make(map[btExitKind]func(b dashBackend, deleteStorage bool))
	}
	m.exitHandlers[kind] = fn
}

// openModal opens a plugin modal on top of the active page.
func (m *btModel) openModal(modal Modal) {
	m.modalScroll = 0
	if modal == nil {
		m.modal = btModalNone
		m.activeModal = nil
		return
	}
	m.modal = modal.Kind()
	m.activeModal = modal
}

// closeModal dismisses any open pop-up modal.
func (m *btModel) closeModal() {
	m.modal = btModalNone
	m.activeModal = nil
	m.modalScroll = 0
}

// modalBox renders the currently open pop-up modal.
func (m *btModel) modalBox(cols, rows int) []string {
	if m.activeModal == nil {
		return nil
	}
	return m.activeModal.Render(m, cols, rows)
}

// isServiceOnline reports whether the managed backend service is online.
func (m *btModel) isServiceOnline() bool {
	if m.serviceOnlineChecker != nil {
		return m.serviceOnlineChecker(m)
	}
	return m.snap.CVOnline && m.snap.Sys.Active
}

// sync copies the latest data out of the backend. It is the only place the
// model reads from it outside a command.
func (m *btModel) sync() {
	m.snap = m.b.Snapshot()
	m.diag = m.b.Diag()
	m.net = m.b.NetSamples()
	m.cfg = m.b.Config()
	for _, hook := range m.dataHooks {
		hook(m)
	}
	if m.cfg.TerminalPageGap != nil {
		btTerminalPageGap = m.cfg.EffectiveTerminalPageGap()
	}
	if m.cfg.PageSectionGap != nil {
		btPageSectionGap = m.cfg.EffectivePageSectionGap()
	}
	if m.cfg.SectionGap != nil {
		gap := m.cfg.EffectiveSectionGap()
		btSectionPadding = gap
		btSectionGap = gap
	}
	if m.cfg.SectionOptionGap != nil {
		btSectionOptionGap = m.cfg.EffectiveSectionOptionGap()
	}
	if m.cfg.ColorPalette != "" {
		btApplyPalette(btLookupPalette(m.cfg.ColorPalette))
	}
}

// holdLogView notifies the active sub-view when new collector data arrives so
// scrolled views can hold their reading position.
func (m *btModel) holdLogView() {
	if sv, ok := m.subViews[m.view]; ok && sv != nil {
		sv.OnDataUpdated(m)
		return
	}
	m.logRows = 0
}

// Init starts the clock and subscribes to the collectors. The collectors
// themselves are started by the caller, so a test can drive the model without
// probing the machine.
func (m *btModel) Init() tea.Cmd {
	if m.b != nil {
		m.b.SetRefreshRate(m.tickInterval())
	}
	return tea.Batch(m.ticker(m.tickInterval()), btWaitUpdated(m.b, m.done))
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
	title := m.windowTitle
	if title == "" {
		title = "Dashboard"
	}
	v.WindowTitle = title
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
	if m.view != btViewDash {
		if sv, ok := m.subViews[m.view]; ok && sv != nil {
			s = sv.Render(m, cols, rows)
		}
	} else {
		s = m.dashScreen(cols, rows)
	}
	if m.modal != btModalNone && m.activeModal != nil {
		return btOverlay(btFrame(s, cols, rows), m.modalBox(cols, rows), cols, rows)
	}
	return s
}

// dashScreen draws the active dashboard page with header, tab bar, body, and footer,
// inset on all 4 sides (top, bottom, left, right) by m.terminalPageGap().
func (m *btModel) dashScreen(cols, rows int) []string {
	hPad := m.terminalPageGap()
	if cols-2*hPad < btMinCols {
		hPad = max((cols-btMinCols)/2, 0)
	}
	vPad := m.terminalPageGap()
	if rows-2*vPad < btMinRows {
		vPad = max((rows-btMinRows)/2, 0)
	}
	pageCols := cols - 2*hPad
	pageRows := rows - 2*vPad

	body := pageRows - 3 // 1 header, 1 tab bar, 1 footer
	if body < 1 {
		body = 1
	}
	tabBar := m.dashTabBar(pageCols)
	lines := m.renderPage(m.currentDashPage(), pageCols, body)
	pageOut := append([]string{m.dashHeader(pageCols), tabBar}, btFrame(lines, pageCols, body)...)
	pageOut = append(pageOut, m.dashFooter(pageCols))

	if hPad > 0 {
		margin := strings.Repeat(" ", hPad)
		for i, line := range pageOut {
			pageOut[i] = btFit(margin+btFit(line, pageCols)+margin, cols)
		}
	}
	if vPad > 0 {
		blankRow := strings.Repeat(" ", max(cols, 0))
		out := make([]string, 0, rows)
		for i := 0; i < vPad; i++ {
			out = append(out, blankRow)
		}
		out = append(out, pageOut...)
		for i := 0; i < vPad; i++ {
			out = append(out, blankRow)
		}
		return out
	}
	return pageOut
}

// header is the strip along the top of every page.
func (m *btModel) header(cols int, segs []btSegment) string {
	return btPanelTop("", btFitSegments(segs, cols-8), cols)
}

// dashHeader names the program, the machine and the time, dropping the least
// useful part first when the terminal narrows.
func (m *btModel) dashHeader(cols int) string {
	if m.headerBuilder != nil {
		return m.header(cols, m.headerBuilder(m))
	}
	title := m.windowTitle
	if title == "" {
		title = "Dashboard"
	}
	met := m.snap.Met
	segs := []btSegment{
		{text: stWhite.Render(title), prio: 100},
		{text: stCyan.Render(met.Hostname), prio: 60},
		{text: stMuted.Render(fmt.Sprintf("%s (%d Cores)", met.OSName, max(met.Cores, 1))), prio: 20},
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
// it is the one hint that never disappears. When a page does not define a
// custom hints callback, hints are derived automatically from the page's
// sections (Move/Open when >=1 interactive section, Panel when >=2, and
// Diagnostics/Web/Restart shortcuts on Monitor or pages with Quick Actions).
func (m *btModel) dashFooter(cols int) string {
	pages := m.dashPages()
	cur := m.currentDashPage()
	curIdx := m.dashPageIndex(cur.id)
	nextNum := (curIdx+1)%max(len(pages), 1) + 1
	nextLabel := fmt.Sprintf("Page %d/%d", nextNum, len(pages))
	var hints []btHint
	if cur.hints != nil {
		hints = cur.hints(m, nextLabel)
	} else {
		hints = m.autoPageHints(cur, nextLabel)
	}
	return m.footer(cols, "LIVE 1s", hints)
}

// autoPageHints builds the footer hint strip automatically from a page's sections.
func (m *btModel) autoPageHints(p btPage, nextLabel string) []btHint {
	secs := m.pageSections(p)
	inter := m.interactiveSections(secs)
	var hints []btHint
	if len(inter) >= 1 {
		hints = append(hints, btHint{key: "↑↓", label: "Move", style: stKey, prio: 60})
	}
	if len(inter) >= 2 {
		hints = append(hints, btHint{key: "←→", label: "Panel", style: stKey, prio: 50})
	}
	if len(inter) >= 1 {
		hints = append(hints, btHint{key: "↵", label: "Open", style: stKey, prio: 55})
	}
	hints = append(hints, btHint{key: "Tab", label: nextLabel, style: stKey, prio: 70})

	hasActionsOrMonitor := p.id == btDashMonitor
	for _, s := range secs {
		if s.id == "actions" {
			hasActionsOrMonitor = true
			break
		}
	}
	if hasActionsOrMonitor {
		hints = append(hints,
			btHint{key: "d", label: "Diagnostics", style: stKey, prio: 40},
		)
		if m.cfg.WebappEnabled {
			hints = append(hints, btHint{key: "o", label: "Web", style: stCyan, prio: 30})
		}
		hints = append(hints,
			btHint{key: "r", label: "Restart", style: stOrange, prio: 20},
		)
	}
	hints = append(hints,
		btHint{key: "+/-", label: "Rate", style: stKey, prio: 35},
		btHint{key: "Ctrl+Q", label: "Stop & Exit", style: stRed, prio: 25},
		btHint{key: "q", label: "Quit", style: stRed, prio: 1000},
	)
	return hints
}

const (
	// btDefaultRefreshIndex selects the default 1s interval from btRefreshIntervals.
	btDefaultRefreshIndex = 3
	// btFrameInterval is the single canonical default dashboard refresh and tick interval.
	btFrameInterval = 1000 * time.Millisecond
)

var btRefreshIntervals = []time.Duration{
	100 * time.Millisecond,  // 10 Hz  (Fastest)
	250 * time.Millisecond,  // 4 Hz   (Fast)
	500 * time.Millisecond,  // 2 Hz   (Smooth)
	btFrameInterval,         // 1 Hz   (Default / 1 second)
	2000 * time.Millisecond, // 0.5 Hz (2 seconds)
	5000 * time.Millisecond, // 0.2 Hz (5 seconds - low CPU)
}

func (m *btModel) tickInterval() time.Duration {
	if m.frameInterval <= 0 {
		return btFrameInterval
	}
	return m.frameInterval
}

func (m *btModel) currentRefreshIndex() int {
	cur := m.tickInterval()
	bestIdx := btDefaultRefreshIndex
	bestDiff := time.Duration(1<<62 - 1)
	for i, interval := range btRefreshIntervals {
		diff := cur - interval
		if diff < 0 {
			diff = -diff
		}
		if diff < bestDiff {
			bestDiff = diff
			bestIdx = i
		}
	}
	return bestIdx
}

func formatRefreshRate(d time.Duration) string {
	switch d {
	case 100 * time.Millisecond:
		return "10/s (100ms)"
	case 250 * time.Millisecond:
		return "4/s (250ms)"
	case 500 * time.Millisecond:
		return "2/s (500ms)"
	case 1000 * time.Millisecond:
		return "1/s (1.0s)"
	case 2000 * time.Millisecond:
		return "0.5/s (2.0s)"
	case 5000 * time.Millisecond:
		return "0.2/s (5.0s)"
	default:
		if d < time.Second {
			hz := float64(time.Second) / float64(d)
			return fmt.Sprintf("%.1f/s (%dms)", hz, d.Milliseconds())
		}
		secs := d.Seconds()
		hz := 1.0 / secs
		return fmt.Sprintf("%.1f/s (%.1fs)", hz, secs)
	}
}

// changeRefreshRate adjusts the dashboard tick and redraw rate.
// delta > 0 increases rate (faster, shorter interval); delta < 0 decreases rate (slower).
func (m *btModel) changeRefreshRate(delta int) tea.Cmd {
	idx := m.currentRefreshIndex()
	newIdx := idx - delta
	if newIdx < 0 {
		m.setFlash("Refresh rate: "+formatRefreshRate(btRefreshIntervals[0])+" [fastest]", false, btFlashHint)
		return nil
	}
	if newIdx >= len(btRefreshIntervals) {
		last := btRefreshIntervals[len(btRefreshIntervals)-1]
		m.setFlash("Refresh rate: "+formatRefreshRate(last)+" [slowest]", false, btFlashHint)
		return nil
	}

	m.frameInterval = btRefreshIntervals[newIdx]
	if m.b != nil {
		m.b.SetRefreshRate(m.frameInterval)
	}
	if delta > 0 {
		m.setFlash("Refresh rate increased: "+formatRefreshRate(m.frameInterval), false, btFlashResult)
	} else {
		m.setFlash("Refresh rate decreased: "+formatRefreshRate(m.frameInterval), false, btFlashResult)
	}
	return nil
}

// onTick advances everything that moves on its own.
func (m *btModel) onTick(now time.Time) tea.Cmd {
	m.ticks++
	if m.flash != "" && now.After(m.flashUntil) {
		m.flash, m.flashBad = "", false
	}
	if m.b != nil {
		m.net = m.b.NetSamples()
	}
	cmds := []tea.Cmd{m.ticker(m.tickInterval())}
	for _, hook := range m.tickHooks {
		if cmd := hook(m, now); cmd != nil {
			cmds = append(cmds, cmd)
		}
	}
	return tea.Batch(cmds...)
}

// btRestartSettings are read by the server when it starts: saving one
// restarts a running server so it takes effect.
var btRestartSettings = map[string]bool{
	setStorageLimit: true, setDiskReserve: true, setIgnoreJunk: true, setHardwareAccel: true, setUploadWorkers: true,
}

// requiresRestartOnSave reports whether saving key requires a service restart.
func (m *btModel) requiresRestartOnSave(key string) bool {
	if len(m.restartSettings) > 0 {
		return m.restartSettings[key]
	}
	return btRestartSettings[key]
}

// onResult turns a backend answer into a footer message, and carries on the
// few flows that need a second step.
func (m *btModel) onResult(msg btResultMsg) tea.Cmd {
	// Let an open modal inspect the result first (e.g. an editor waiting for validation).
	if rm, ok := m.activeModal.(ResultModal); ok {
		if handled, cmd := rm.OnResult(m, msg); handled {
			return cmd
		}
	}

	switch {
	case msg.tag == actStopForExit:
		m.exitMsg = msg.text
		if msg.err != nil {
			title := m.windowTitle
			if title == "" {
				title = "Service"
			}
			m.exitMsg = title + " could not be stopped: " + btOneLine(msg.err.Error())
		}
		m.quitting = true
		return tea.Quit

	case msg.kind == "set" && m.requiresRestartOnSave(msg.tag) && msg.err == nil:
		if m.isServiceOnline() {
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
	}

	for _, hook := range m.resultHooks {
		if handled, cmd := hook(m, msg); handled {
			return cmd
		}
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
		// going back walks [16] Diagnostics & Logs -> Dashboard.
		m.stack = []btView{btViewDash, btViewDiag}
		m.gotoView(btViewLogs)
		return
	}
	m.stack = []btView{btViewDash}
	m.gotoView(v)
}

// sections returns the current view's interactive menu sections, panel by panel.
func (m *btModel) sections() []btSection {
	if m.view != btViewDash {
		if sv, ok := m.subViews[m.view]; ok && sv != nil {
			return sv.Sections(m)
		}
		return nil
	}
	return m.interactiveSections(m.pageSections(m.currentDashPage()))
}

// dashPageIndex returns the 0-based position of page in m.dashPages(), or -1 if not found.
func (m *btModel) dashPageIndex(page btDashPage) int {
	for i, p := range m.dashPages() {
		if p.id == page {
			return i
		}
	}
	return -1
}

// nextDashPage cycles between the registered dashboard pages in m.dashPages().
func (m *btModel) nextDashPage(delta int) {
	pages := m.dashPages()
	n := len(pages)
	if n == 0 {
		return
	}
	m.digits = ""
	oldPage := m.dashPage
	if m.pageSect == nil {
		m.pageSect = make(map[btDashPage]int)
		m.pageCur = make(map[btDashPage][]int)
	}
	m.pageSect[oldPage] = m.sect
	m.pageCur[oldPage] = append([]int(nil), m.cur...)

	curIdx := max(m.dashPageIndex(oldPage), 0)
	nextIdx := ((curIdx+delta)%n + n) % n
	newPage := pages[nextIdx].id
	m.dashPage = newPage

	secs := m.sections()
	m.sect = 0
	if savedSect, ok := m.pageSect[newPage]; ok && savedSect >= 0 && savedSect < len(secs) {
		m.sect = savedSect
	}
	m.cur = make([]int, max(len(secs), 1))
	if savedCur := m.pageCur[newPage]; len(savedCur) == len(secs) {
		copy(m.cur, savedCur)
	}
}

// setDashPage switches directly to a dashboard page and focuses a section and item,
// preserving the remembered cursor rows of all other sections on that page.
func (m *btModel) setDashPage(page btDashPage, sect, idx int) {
	if m.dashPageIndex(page) < 0 {
		return
	}
	if m.pageSect == nil {
		m.pageSect = make(map[btDashPage]int)
		m.pageCur = make(map[btDashPage][]int)
	}
	switched := m.dashPage != page
	if switched {
		oldPage := m.dashPage
		m.pageSect[oldPage] = m.sect
		m.pageCur[oldPage] = append([]int(nil), m.cur...)
		m.dashPage = page
	}
	secs := m.sections()
	if switched {
		m.cur = make([]int, max(len(secs), 1))
		if savedCur := m.pageCur[page]; len(savedCur) == len(secs) {
			copy(m.cur, savedCur)
		}
	} else {
		for len(m.cur) < max(len(secs), 1) {
			m.cur = append(m.cur, 0)
		}
	}
	m.sect = 0
	if sect >= 0 && sect < len(secs) {
		m.sect = sect
	}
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
