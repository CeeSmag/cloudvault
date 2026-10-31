package tui

// Exported Engine API for add-on plugins (internal/tui/addons).
//
// The engine in internal/tui defines only the generic dashboard shell, page
// layout engine, section renderer, and backend bridge. Add-on packages import
// cloudvault/internal/tui and use this API to register sections, options,
// modals, sub-views, and keyboard shortcuts without the engine ever importing
// the add-on packages.

import (
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

// Type aliases for add-on plugins.
type (
	Model           = btModel
	Backend         = dashBackend
	View            = btView
	DashPage        = btDashPage
	ModalKind       = btModalKind
	ExitKind        = btExitKind
	Section         = btSection
	Item            = btItem
	Option          = btItem
	Page            = btPage
	PageChrome      = btPageChrome
	Hint            = btHint
	Segment         = btSegment
	Scroll          = btScroll
	ResultMsg       = btResultMsg
	JournalMsg      = btJournalMsg
	ExportResult    = exportResult
	Snapshot        = dashSnapshot
	DiagSnapshot    = diagSnapshot
	TSServiceStatus = tsServiceStatus
	Sample          = tsSample
	ColorPalette    = btColorPalette
	WaveScaler      = btWaveScaler
	WaveScalerOpts  = btWaveScalerOpts
)

// View constants.
const (
	ViewDash    = btViewDash
	ViewNet     = btViewNet
	ViewTS      = btViewTS
	ViewDiag    = btViewDiag
	ViewLogs    = btViewLogs
	ViewStreams = btViewStreams
)

// Dashboard page constants.
const (
	DashMonitor = btDashMonitor
	DashSetup   = btDashSetup
	DashActions = btDashActions
	DashTheme   = btDashTheme
)

// Modal kind constants.
const (
	ModalNone          = btModalNone
	ModalEdit          = btModalEdit
	ModalConfirm       = btModalConfirm
	ModalTyped         = btModalTyped
	ModalStop          = btModalStop
	ModalDoctor        = btModalDoctor
	ModalErrors        = btModalErrors
	ModalExport        = btModalExport
	ModalLogin         = btModalLogin
	ModalHwAccel       = btModalHwAccel
	ModalJunk          = btModalJunk
	ModalWebapp        = btModalWebapp
	ModalTrash         = btModalTrash
	ModalStorage       = btModalStorage
	ModalUploadWorkers = btModalUploadWorkers
	ModalSectionGap    = btModalSectionGap
	ModalColorTheme    = btModalColorTheme
	ModalNotice        = btModalKind(20)
)

// Exit kinds.
const (
	ExitNormal    = btExitNormal
	ExitUninstall = btExitUninstall
)

// Flash duration and layout constants.
const (
	FlashHint   = btFlashHint
	FlashResult = btFlashResult

	TerminalPageGapMin     = btTerminalPageGapMin
	TerminalPageGapMax     = btTerminalPageGapMax
	TerminalPageGapDefault = btTerminalPageGapDefault

	PageSectionGapMin     = btPageSectionGapMin
	PageSectionGapMax     = btPageSectionGapMax
	PageSectionGapDefault = btPageSectionGapDefault

	SectionGapMin     = btSectionGapMin
	SectionGapMax     = btSectionGapMax
	SectionGapDefault = btSectionGapDefault

	SectionOptionGapMin     = btSectionOptionGapMin
	SectionOptionGapMax     = btSectionOptionGapMax
	SectionOptionGapDefault = btSectionOptionGapDefault

	LabelW       = btLabelW
	StatusPanelH = btStatusPanelH
	GraphWindow  = btGraphWindow
)

// Backend action and setting key constants.
const (
	ActStart        = actStart
	ActStop         = actStop
	ActStopForExit  = actStopForExit
	ActRestart      = actRestart
	ActRestartSudo  = actRestartSudo
	ActStartup      = actStartup
	ActOpenWeb      = actOpenWeb
	ActFirewallOpen = actFirewallOpen
	ActFirewallShut = actFirewallShut
	ActTSEnabled    = actTSEnabled
	ActTSHTTPS      = actTSHTTPS
	ActTSLogin      = actTSLogin
	ActTSLoginStop  = actTSLoginStop
	ActTSOpenedLink = actTSOpenedLink
	ActTSResetNode  = actTSResetNode
	ActDebug        = actDebug
	ActTrashEmpty   = actTrashEmpty
	ActResetAll     = actResetAll

	SetPassword         = setPassword
	SetStorage          = setStorage
	SetListen           = setListen
	SetStorageLimit     = setStorageLimit
	SetDiskReserve      = setDiskReserve
	SetTrashTTL         = setTrashTTL
	SetIgnoreJunk       = setIgnoreJunk
	SetWebapp           = setWebapp
	SetHardwareAccel    = setHardwareAccel
	SetUploadWorkers    = setUploadWorkers
	SetTerminalPageGap  = setTerminalPageGap
	SetPageSectionGap   = setPageSectionGap
	SetSectionGap       = setSectionGap
	SetSectionOptionGap = setSectionOptionGap
	SetColorPalette     = setColorPalette
	SetTSKey            = setTSKey
	SetTSKeyReplace     = setTSKeyReplace
	SetTSHostname       = setTSHostname
)

// Exported Lipgloss styles and palette colors from the dashboard theme.
const (
	HexCyan  = hexCyan
	HexWhite = hexWhite
)

var (
	StBorder = stBorder
	StTitle  = stTitle
	StCyan   = stCyan
	StKey    = stKey
	StGreen  = stGreen
	StMint   = stMint
	StAmber  = stAmber
	StOrange = stOrange
	StRed    = stRed
	StMuted  = stMuted
	StWhite  = stWhite
	StTrack  = stTrack
	StCursor = stCursor
)

// Exported text, panel, and widget helpers.
var (
	Width           = btWidth
	Trunc           = btTrunc
	Pad             = btPad
	Fit             = btFit
	Center          = btCenter
	Wrap            = btWrap
	Slice           = btSlice
	LogRows         = btLogRows
	Panel           = btPanel
	PanelRule       = btPanelRule
	Divider         = btDivider
	VStack          = btVStack
	HJoin           = btHJoin
	Frame           = btFrame
	ClipHeight      = btClipHeight
	Bytes           = btBytes
	KeyName         = btKeyName
	OneLine         = btOneLine
	OnOff           = btOnOff
	StateBadge      = btState
	CountBadge      = btCount
	Row             = btRow
	ChoiceRows      = btChoiceRows
	SliderBar       = btSliderBar
	Meter           = btMeter
	MeterWidth      = btMeterWidth
	Braille         = btBraille
	BrailleCell     = btBrailleCell
	BrailleUpCell   = btBrailleCell
	BrailleDownCell = btBrailleDownCell
	ClampDots       = btClampDots
	TotalWaveDots   = btTotalWaveDots
	SampleHistory   = btSampleHistory
	Rate            = btRate
	RateShort       = btRateShort
	GraphScale      = btGraphScale
	Resample        = btResample
	GraphRows       = btGraphRows
	NewWaveScaler   = btNewWaveScaler
	IsTTY           = btIsTTY
	SetTTYMode      = btSetTTYMode
	ResetTTYMode    = btResetTTYMode
)

// MenuSubView is an embeddable base struct for menu-driven SubView implementations
// that use standard PageKey navigation and do not have a custom scroll surface.
type MenuSubView struct{}

func (MenuSubView) HandleKey(m *btModel, key string) tea.Cmd {
	return m.PageKey(key)
}

func (MenuSubView) ScrollSurface(_ *btModel) (btScroll, bool) {
	return btScroll{}, false
}

func (MenuSubView) OnDataUpdated(_ *btModel) {}

// Self-registering ID constructors so add-ons can define new Pages, Sub-Views,
// and Modals without editing central enum constants in the engine.
func NewDashPageID(id int) DashPage { return DashPage(id) }
func NewViewID(id int) View         { return View(id) }
func NewModalKind(id int) ModalKind { return ModalKind(id) }

func intPtr(v int) *int { return &v }

// SetTerminalPageGap updates the model's config and runtime terminal-to-page gap.
func (m *btModel) SetTerminalPageGap(val int) {
	m.cfg.TerminalPageGap = intPtr(val)
	btTerminalPageGap = val
}

// SetPageSectionGap updates the model's config and runtime page-to-section gap.
func (m *btModel) SetPageSectionGap(val int) {
	m.cfg.PageSectionGap = intPtr(val)
	btPageSectionGap = val
}

// SetSectionGap updates the model's config and runtime section padding and gap variables.
func (m *btModel) SetSectionGap(val int) {
	m.cfg.SectionGap = intPtr(val)
	btSectionPadding = val
	btSectionGap = val
}

// SetSectionOptionGap updates the model's config and runtime section-to-option gap.
func (m *btModel) SetSectionOptionGap(val int) {
	m.cfg.SectionOptionGap = intPtr(val)
	btSectionOptionGap = val
}

// RefreshInterval returns the model's current tick and redraw interval.
func (m *btModel) RefreshInterval() time.Duration {
	return m.tickInterval()
}

// SetRefreshInterval updates the model's tick and redraw interval.
func (m *btModel) SetRefreshInterval(d time.Duration) {
	if d <= 0 {
		d = btFrameInterval
	}
	m.frameInterval = d
	if m.b != nil {
		m.b.SetRefreshRate(d)
	}
}

// RegisterPalette registers one or more color palettes globally in the theme registry.
func RegisterPalette(palettes ...ColorPalette) {
	btRegisterPalette(palettes...)
}

// RegisterPalette registers one or more color palettes on the model.
func (m *btModel) RegisterPalette(palettes ...ColorPalette) {
	btRegisterPalette(palettes...)
}

// ColorPalettes returns all registered terminal color palettes.
func ColorPalettes() []ColorPalette {
	return btAllPalettes()
}

// LookupColorPalette resolves a palette ID to its definition, defaulting to CloudVault Teal.
func LookupColorPalette(id string) ColorPalette {
	return btLookupPalette(id)
}

// ApplyColorPalette applies a palette globally by ID.
func ApplyColorPalette(id string) {
	btApplyPalette(btLookupPalette(id))
}

// PaletteSwatch renders a bracketed preview swatch of a palette.
func PaletteSwatch(p ColorPalette) string {
	return btPaletteSwatch(p)
}

// ColorPalette returns the active color palette ID.
func (m *btModel) ColorPalette() string {
	if m.cfg.ColorPalette == "" {
		return btPaletteDefault.ID
	}
	return m.cfg.ColorPalette
}

// SetColorPalette updates the model's configured palette and applies it immediately.
func (m *btModel) SetColorPalette(id string) {
	p := btLookupPalette(id)
	m.cfg.ColorPalette = p.ID
	btApplyPalette(p)
}

// ModalWidth picks a pop-up width up to want that fits inside cols with a margin.
func ModalWidth(cols, want int) int {
	w := min(want, cols-4)
	if w < 30 {
		return cols
	}
	return w
}

// Popup frames a pop-up body into a panel tall enough to hold it.
func Popup(title, badge string, w int, body []string) []string {
	return btPanel(title, badge, "", w, len(body)+2, body)
}

// Domain helper wrappers for add-ons.
var (
	ListenPort              = listenPort
	ListensOnNetwork        = listensOnNetwork
	GetUserHome             = getUserHome
	AvailableManualDevices  = availableManualDevices
	NormalizeHardwareAccel  = normalizeHardwareAccel
	HardwareAccelShortName  = hardwareAccelShortName
	NormalizeUploadWorkers  = normalizeUploadWorkers
	RenderQR                = renderQR
	LoginMethodText         = loginMethodText
	TailscaleHostnamePrefix = tailscaleHostnamePrefix
)

// ErrStalePasswordText returns the error message used when the running server
// still has an older master password in memory.
func ErrStalePasswordText() string {
	return errStalePassword.Error()
}

// LoggedIn reports whether the Tailscale node is logged in.
func (s tsServiceStatus) LoggedIn() bool {
	return s.loggedIn()
}

// ResultMsg accessors.
func (r btResultMsg) Token() int   { return r.token }
func (r btResultMsg) Kind() string { return r.kind }
func (r btResultMsg) Tag() string  { return r.tag }
func (r btResultMsg) Text() string { return r.text }
func (r btResultMsg) Err() error   { return r.err }

// ExportResult accessors.
func (e exportResult) Done() bool   { return e.done }
func (e exportResult) Path() string { return e.path }
func (e exportResult) Size() int    { return e.size }
func (e exportResult) Err() error   { return e.err }

// Constructors for Section, Item, PageChrome, Hint, Segment, Scroll.

// NewDashboardModel constructs an initialized Bubble Tea dashboard model on any Backend.
func NewDashboardModel(b Backend) *Model {
	return newBTModel(b)
}

func NewItem(num int, label string, badge func(*Model) string, run func(*Model) tea.Cmd) Item {
	return btItem{num: num, label: label, badge: badge, run: run}
}

func NewSection(id, title, badge, subtitle string, oneCol bool, items ...Item) Section {
	return btSection{
		id:       id,
		title:    title,
		badge:    badge,
		subtitle: subtitle,
		oneCol:   oneCol,
		items:    items,
	}
}

func NewCustomSection(id, title, badge, subtitle string, minH int, render func(m *Model, innerW, innerH int) []string) Section {
	return btSection{
		id:       id,
		title:    title,
		badge:    badge,
		subtitle: subtitle,
		minH:     minH,
		render:   render,
	}
}

func NewPage(id DashPage, title, shortTitle, tinyTitle string, layout SectionLayoutMode, sections func(*Model) []Section, tabBadge func(*Model) string, fallback func(m *Model, cols, body int) []string) Page {
	return btPage{
		id:         id,
		title:      title,
		shortTitle: shortTitle,
		tinyTitle:  tinyTitle,
		layout:     layout,
		sections:   sections,
		tabBadge:   tabBadge,
		fallback:   fallback,
	}
}

func (s btSection) Items() []Item       { return s.items }
func (s *btSection) SetOneCol(v bool)   { s.oneCol = v }
func (s *btSection) SetBadge(b string)  { s.badge = b }
func (s *btSection) SetItems(it []Item) { s.items = it }
func (s *btSection) SetItemWord(singular, plural string) {
	s.singular = singular
	s.plural = plural
}
func (it btItem) Num() int              { return it.num }
func (it btItem) Label() string         { return it.label }
func (it btItem) Badge(m *Model) string { return it.badge(m) }
func (it btItem) Run(m *Model) tea.Cmd  { return it.run(m) }

func NewPageChrome(title, badge, subtitle, mode string, status []string) PageChrome {
	return btPageChrome{
		title:    title,
		badge:    badge,
		subtitle: subtitle,
		status:   status,
		mode:     mode,
	}
}

func NewHint(key, label string, style lipgloss.Style, prio int) Hint {
	return btHint{key: key, label: label, style: style, prio: prio}
}

func NewSegment(text string, prio int) Segment {
	return btSegment{text: text, prio: prio}
}

func NewScroll(at *int, max int, tail bool) Scroll {
	return btScroll{at: at, max: max, tail: tail}
}

// --- Plugin Registration & Host Methods on Model ---

func (m *btModel) SetWindowTitle(title string) {
	m.windowTitle = title
}

func (m *btModel) RegisterHeaderBuilder(fn func(*Model) []Segment) {
	m.headerBuilder = fn
}

func (m *btModel) RegisterPage(pages ...Page) {
	m.pages = append(m.pages, pages...)
}

func (m *btModel) RegisterPageSection(page DashPage, sectionIDs ...string) {
	if m.registeredPageSections == nil {
		m.registeredPageSections = make(map[btDashPage][]string)
	}
	m.registeredPageSections[page] = append(m.registeredPageSections[page], sectionIDs...)
}

func (m *btModel) RegisterRestartSettings(keys ...string) {
	if m.restartSettings == nil {
		m.restartSettings = make(map[string]bool)
	}
	for _, k := range keys {
		m.restartSettings[k] = true
	}
}

func (m *btModel) Section(id string) Section {
	return m.section(id)
}

func (m *btModel) SectionsByID(ids ...string) func(*Model) []Section {
	return m.sectionsByID(ids...)
}

func (m *btModel) RegisterSectionBuilder(id string, fn func(*Model) Section) {
	if m.sectionBuilders == nil {
		m.sectionBuilders = make(map[string]func(*Model) Section)
	}
	m.sectionBuilders[id] = fn
}

func (m *btModel) RegisterTabBadge(id string, fn func(*Model) string) {
	if m.tabBadges == nil {
		m.tabBadges = make(map[string]func(*Model) string)
	}
	m.tabBadges[id] = fn
}

func (m *btModel) RegisterAddon(sectionID string, items ...Item) {
	m.registerAddon(sectionID, items...)
}

func (m *btModel) RegisterSubView(v View, sv SubView) {
	if m.subViews == nil {
		m.subViews = make(map[View]SubView)
	}
	m.subViews[v] = sv
}

func (m *btModel) RegisterShortcut(key string, fn func(*Model) tea.Cmd) {
	if m.shortcuts == nil {
		m.shortcuts = make(map[string]func(*Model) tea.Cmd)
	}
	m.shortcuts[key] = fn
}

func (m *btModel) RegisterCtrlQ(fn func(*Model) tea.Cmd) {
	m.ctrlQHandler = fn
}

func (m *btModel) RegisterInvalidKeyHint(fn func(*Model, string) string) {
	m.invalidKeyHint = fn
}

func (m *btModel) RegisterTickHook(fn func(*Model, time.Time) tea.Cmd) {
	m.tickHooks = append(m.tickHooks, fn)
}

func (m *btModel) RegisterResultHook(fn func(*Model, ResultMsg) (bool, tea.Cmd)) {
	m.resultHooks = append(m.resultHooks, fn)
}

func (m *btModel) RegisterServiceOnlineChecker(fn func(*Model) bool) {
	m.serviceOnlineChecker = fn
}

func (m *btModel) RegisterDataHook(fn func(*Model)) {
	m.dataHooks = append(m.dataHooks, fn)
}

func (m *btModel) RegisterExitHandler(kind ExitKind, fn func(b Backend, deleteStorage bool)) {
	m.registerExitHandler(kind, fn)
}

// RegisterExitHandler registers a global exit handler invoked after the Bubble Tea dashboard quits.
func RegisterExitHandler(kind ExitKind, fn func(b Backend, deleteStorage bool)) {
	btRegisterExitHandler(kind, fn)
}

func (m *btModel) IsServiceOnline() bool {
	return m.isServiceOnline()
}

func (m *btModel) SetPluginState(key string, val any) {
	if m.pluginState == nil {
		m.pluginState = make(map[string]any)
	}
	m.pluginState[key] = val
}

func (m *btModel) PluginState(key string) any {
	if m.pluginState == nil {
		return nil
	}
	return m.pluginState[key]
}

// State accessors.
func (m *btModel) Snap() Snapshot              { return m.snap }
func (m *btModel) SetSnap(s Snapshot)          { m.snap = s }
func (m *btModel) Diag() DiagSnapshot          { return m.diag }
func (m *btModel) Cfg() Config                 { return m.cfg }
func (m *btModel) Now() time.Time              { return m.now() }
func (m *btModel) Clock() string               { return m.clock() }
func (m *btModel) Ticks() int                  { return m.ticks }
func (m *btModel) Cols() int                   { return m.cols }
func (m *btModel) Rows() int                   { return m.rows }
func (m *btModel) CurrentView() View           { return m.view }
func (m *btModel) CurrentDashPage() DashPage   { return m.dashPage }
func (m *btModel) CurrentModalKind() ModalKind { return m.modal }
func (m *btModel) ActiveModal() Modal          { return m.activeModal }
func (m *btModel) ScrollOffset() int           { return m.scroll }
func (m *btModel) SetScrollOffset(v int)       { m.scroll = v }
func (m *btModel) ScrollPtr() *int             { return &m.scroll }
func (m *btModel) ModalScrollOffset() int      { return m.modalScroll }
func (m *btModel) SetModalScrollOffset(v int)  { m.modalScroll = v }
func (m *btModel) ModalScrollPtr() *int        { return &m.modalScroll }
func (m *btModel) LogRows() int                { return m.logRows }
func (m *btModel) SetLogRows(v int)            { m.logRows = v }
func (m *btModel) ExportState() ExportResult   { return m.export }
func (m *btModel) SetExportState(e ExportResult) {
	m.export = e
}
func (m *btModel) AfterReset() bool      { return m.afterReset }
func (m *btModel) SetAfterReset(v bool)  { m.afterReset = v }
func (m *btModel) Token() int            { return m.token }
func (m *btModel) NextToken() int        { m.token++; return m.token }
func (m *btModel) TerminalPageGap() int  { return m.terminalPageGap() }
func (m *btModel) PageSectionGap() int   { return m.pageSectionGap() }
func (m *btModel) SectionGap() int       { return m.sectionGap() }
func (m *btModel) SectionOptionGap() int { return m.sectionOptionGap() }
func (m *btModel) StorageUsed() int64    { return m.storageUsed() }
func (m *btModel) StorageRoom() int64    { return m.storageRoom() }
func (m *btModel) ExitKind() ExitKind    { return m.exit }
func (m *btModel) DeleteStorage() bool   { return m.deleteStorage }
func (m *btModel) ExitWith(kind ExitKind, msg string) tea.Cmd {
	m.exit = kind
	m.exitMsg = msg
	m.quitting = true
	return tea.Quit
}
func (m *btModel) NetSamples() []Sample { return append([]Sample(nil), m.net...) }

// Engine actions.
func (m *btModel) OpenModal(modal Modal) { m.openModal(modal) }
func (m *btModel) CloseModal()           { m.closeModal() }

func (m *btModel) Do(action, arg, pending string) tea.Cmd {
	return m.do(action, arg, pending)
}

func (m *btModel) DoDirect(action, arg string) tea.Cmd {
	m.token++
	return btDoCmd(m.b, m.token, action, arg)
}

// RegisterBackendAction registers a custom backend action handler so self-contained
// add-on files can define their own actions without modifying backend.go.
func RegisterBackendAction(action string, fn func(cfg *Config, arg string) (string, error)) {
	registerBackendAction(action, fn)
}

// RunTask executes fn asynchronously with the current Config, showing pending
// in the footer while running and reporting the returned message (or error)
// when complete.
func (m *btModel) RunTask(tag, pending string, fn func(cfg Config) (string, error)) tea.Cmd {
	if pending != "" {
		m.setFlash(pending, false, 30*time.Second)
	}
	m.token++
	return btTaskCmd(m.b, m.token, tag, fn)
}

func (m *btModel) Set(key, value string) tea.Cmd {
	return m.set(key, value)
}

func (m *btModel) Refresh() tea.Cmd {
	return btRefreshCmd(m.b)
}

func (m *btModel) OpenURL(url string) tea.Cmd {
	return btOpenURLCmd(m.b, url)
}

func (m *btModel) ExportReport() tea.Cmd {
	return btExportCmd(m.b)
}

func (m *btModel) SetFlash(text string, bad bool, d time.Duration) {
	m.setFlash(text, bad, d)
}

func (m *btModel) FlashResult(text string, err error) {
	m.flashResult(text, err)
}

func (m *btModel) SetView(v View) {
	m.setView(v)
}

func (m *btModel) Back() {
	m.back()
}

func (m *btModel) Quit() tea.Cmd {
	return m.quit()
}

func (m *btModel) LeaveForUninstall(deleteStorage bool) tea.Cmd {
	m.deleteStorage = deleteStorage
	m.exit = btExitUninstall
	m.quitting = true
	return tea.Quit
}

func (m *btModel) FollowJournal() tea.Cmd {
	if !m.isServiceOnline() {
		m.setFlash("The service is not running, so it has no live log. [2] in Diagnostics shows the app's own log.", false, btFlashResult)
		return nil
	}
	return m.exec("journal", func() error {
		m.b.FollowJournal()
		return nil
	}, func(error) tea.Msg { return btJournalMsg{} })
}

func (m *btModel) CanOpenBrowser() bool {
	return m.b.CanOpenBrowser()
}

func (m *btModel) SpaceFacts() (SpaceFacts, error) {
	return m.b.SpaceFacts()
}

func (m *btModel) WithNotApplied(badge string, keys ...string) string {
	return m.withNotApplied(badge, keys...)
}

func (m *btModel) RestartBadge() string {
	return m.restartBadge()
}

func (m *btModel) PageKey(key string) tea.Cmd {
	return m.pageKey(key)
}

func (m *btModel) TextPageKey(key string) tea.Cmd {
	return m.textPageKey(key)
}

func (m *btModel) RenderSubScreen(cols, rows int, ch PageChrome) []string {
	return m.renderSubScreen(cols, rows, ch)
}

func (m *btModel) Header(cols int, segs []Segment) string {
	return m.header(cols, segs)
}

func (m *btModel) Footer(cols int, mode string, hints []Hint) string {
	return m.footer(cols, mode, hints)
}

func (m *btModel) MenuPanel(sec Section, sectIdx, w, h int) []string {
	return m.btMenuPanel(sec, sectIdx, w, h)
}
