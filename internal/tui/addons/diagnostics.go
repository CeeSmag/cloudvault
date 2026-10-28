package addons

// [16] Diagnostics & Logs sub-page add-on, scrolling viewers (Live Logs,
// Active Streams), and read-only report modals (Health Check, Recent Errors,
// Diagnostic Report Export).

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"cloudvault/internal/tui"
)

const diagPanelH = 6

// DiagSubView implements tui.SubView for [16] Diagnostics & Logs.
type DiagSubView struct{}

func (DiagSubView) Render(m *tui.Model, cols, rows int) []string {
	body := rows - 2
	secs := DiagSubView{}.Sections(m)
	var lines []string

	menuH := max(body, 3)
	if body >= 14 {
		menuH = max(body-diagPanelH, 3)
	}
	if len(secs[0].Items())+2 <= menuH {
		secs[0].SetOneCol(true)
	}
	if body >= 14 {
		health := tui.Panel("System Health & Diagnostic Overview", healthBadge(m), "automated self-test",
			cols, diagPanelH, healthLines(m))
		lines = tui.VStack(health, m.MenuPanel(secs[0], 0, cols, menuH))
	} else {
		lines = m.MenuPanel(secs[0], 0, cols, menuH)
	}

	mode := "OFF"
	if m.Cfg().Debug || tui.IsVerboseDebug() {
		mode = "ON"
	}
	segs := []tui.Segment{
		tui.NewSegment(tui.StWhite.Render("CloudVault v"+tui.Version), 100),
		tui.NewSegment(tui.StTitle.Render("Diagnostics & Logs"), 90),
		tui.NewSegment(tui.StMuted.Render("Mode: "+mode), 50),
		tui.NewSegment(tui.StMuted.Render(m.Clock()), 40),
	}
	hints := []tui.Hint{
		tui.NewHint("↑↓", "Move", tui.StKey, 60),
		tui.NewHint("↵", "Open", tui.StKey, 55),
		tui.NewHint("Ctrl+Q", "Stop & Exit", tui.StRed, 25),
		tui.NewHint("Esc/b", "Back", tui.StKey, 1000),
	}
	out := append([]string{m.Header(cols, segs)}, tui.Frame(lines, cols, body)...)
	return append(out, m.Footer(cols, "DIAGNOSTICS", hints))
}

func (DiagSubView) Sections(_ *tui.Model) []tui.Section {
	return []tui.Section{tui.NewSection(
		"diag",
		"Diagnostic Tools & Inspections",
		tui.CountBadge(6, "tools"),
		"↑↓ move • ↵ open • [Esc/b] back to dashboard",
		false,
		tui.NewItem(1, "Health Check",
			func(*tui.Model) string { return tui.StMuted.Render("[tests storage, ports, service]") },
			func(m *tui.Model) tea.Cmd { return OpenInfoModal(m, tui.ModalDoctor) }),
		tui.NewItem(2, "Live Logs",
			func(*tui.Model) string { return tui.StMuted.Render("[requests & events as they happen]") },
			func(m *tui.Model) tea.Cmd { m.SetView(tui.ViewLogs); return nil }),
		tui.NewItem(3, "Recent Errors & Warnings",
			errorBadge,
			func(m *tui.Model) tea.Cmd { return OpenInfoModal(m, tui.ModalErrors) }),
		tui.NewItem(4, "Active Streams & Background Jobs",
			streamBadge,
			func(m *tui.Model) tea.Cmd { m.SetView(tui.ViewStreams); return nil }),
		tui.NewItem(5, "Detailed Debug Logging On / Off",
			DebugBadge,
			func(m *tui.Model) tea.Cmd { return m.Do(tui.ActDebug, "", "") }),
		tui.NewItem(6, "Save Diagnostic Report to a File",
			func(*tui.Model) string { return tui.StMuted.Render("[.txt in your home folder]") },
			func(m *tui.Model) tea.Cmd { return OpenInfoModal(m, tui.ModalExport) }),
	)}
}

func (DiagSubView) HandleKey(m *tui.Model, key string) tea.Cmd {
	return m.PageKey(key)
}

func (DiagSubView) ScrollSurface(_ *tui.Model) (tui.Scroll, bool) {
	return tui.Scroll{}, false
}

func (DiagSubView) OnDataUpdated(_ *tui.Model) {}

func healthBadge(m *tui.Model) string {
	r := m.Diag().Report
	if r == nil {
		return tui.StMuted.Render("● running…")
	}
	switch r.OverallStatus {
	case "HEALTHY":
		return tui.StGreen.Render("● PASS (Healthy)")
	case "DEGRADED":
		return tui.StAmber.Render("● WARN (Degraded)")
	case "CRITICAL":
		return tui.StRed.Render("● CRITICAL")
	default:
		return tui.StMuted.Render("● " + r.OverallStatus)
	}
}

func healthLines(m *tui.Model) []string {
	r := m.Diag().Report
	if r == nil {
		return []string{tui.Row("Health", tui.StMuted.Render("Running diagnostics…"))}
	}
	errs, warns := countLevels(r.RecentErrors)
	debug := tui.StMuted.Render("OFF (Standard Logging)")
	if r.VerboseDebug {
		debug = tui.StGreen.Render("ON (Verbose Trace & Diagnostics)")
	}
	sep := tui.StBorder.Render(" │ ")
	return []string{
		tui.Row("Health", healthBadge(m)),
		tui.Row("Counts", strings.Join([]string{
			tui.StMuted.Render("Errors: ") + numStyle(errs, tui.StRed).Render(fmt.Sprint(errs)),
			tui.StMuted.Render("Warnings: ") + numStyle(warns, tui.StAmber).Render(fmt.Sprint(warns)),
			tui.StMuted.Render("Streams: ") + fmt.Sprint(len(r.ActiveStreams)),
			tui.StMuted.Render("Trash: ") + fmt.Sprint(m.Diag().Trashed),
		}, sep)),
		tui.Row("Runtime", strings.Join([]string{
			tui.StMuted.Render("Goroutines: ") + fmt.Sprint(m.Snap().Met.Goroutines),
			tui.StMuted.Render("Heap: ") + fmt.Sprintf("%.1f MB", metricFloat(r.Metrics, "heap_alloc_mb")),
			tui.StMuted.Render("Sys RAM: ") + fmt.Sprintf("%.1f MB", metricFloat(r.Metrics, "sys_memory_mb")),
		}, sep)),
		tui.Row("Debug", debug),
	}
}

func numStyle(n int, hot lipgloss.Style) lipgloss.Style {
	if n == 0 {
		return tui.StMuted
	}
	return hot
}

func countLevels(entries []tui.LogEntry) (int, int) {
	errs, warns := 0, 0
	for _, e := range entries {
		switch e.Level {
		case tui.LevelError:
			errs++
		case tui.LevelWarn:
			warns++
		}
	}
	return errs, warns
}

func metricFloat(metrics map[string]interface{}, key string) float64 {
	switch v := metrics[key].(type) {
	case float64:
		return v
	case int:
		return float64(v)
	case int64:
		return float64(v)
	default:
		return 0
	}
}

func errorBadge(m *tui.Model) string {
	entries := recentErrors(m)
	errs, warns := countLevels(entries)
	if errs == 0 && warns == 0 {
		return tui.StGreen.Render("[All clear]")
	}
	return numStyle(errs, tui.StRed).Render(fmt.Sprintf("[%d Errors ✗]", errs)) + " " +
		numStyle(warns, tui.StAmber).Render(fmt.Sprintf("[%d Warnings ⚠]", warns))
}

func streamBadge(m *tui.Model) string {
	n := 0
	if r := m.Diag().Report; r != nil {
		n = len(r.ActiveStreams) + len(r.ActiveOptimizations)
	}
	if n == 0 {
		return tui.StMuted.Render("[Idle]")
	}
	return tui.StGreen.Render(fmt.Sprintf("[%d Active]", n))
}

func recentErrors(m *tui.Model) []tui.LogEntry {
	if r := m.Diag().Report; r != nil && len(r.RecentErrors) > 0 {
		return r.RecentErrors
	}
	return tui.GlobalLogBuffer.GetErrors(25)
}

// --- Scrolling Text Sub-Views (ViewLogs and ViewStreams) ---

// TextPageSubView implements tui.SubView for ViewLogs and ViewStreams.
type TextPageSubView struct{}

func (TextPageSubView) Render(m *tui.Model, cols, rows int) []string {
	body := rows - 2
	title, badge, lines := logsContent(m, cols-4)
	mode, tail := "LIVE STREAM", true
	if m.CurrentView() == tui.ViewStreams {
		title, badge, lines = streamsContent(m, cols-4)
		mode, tail = "STREAM MONITOR", false
	}

	visible := max(body-2, 1)
	off := min(max(m.ScrollOffset(), 0), max(len(lines)-visible, 0))
	window, first := lines, 0
	if len(window) > visible {
		if tail {
			end := len(lines) - off
			first = max(end-visible, 0)
			window = lines[first:end]
		} else {
			first = off
			window = lines[off : off+visible]
		}
	}
	sub := "[q / b / ↵] return to diagnostics"
	switch {
	case len(lines) <= visible:
	case tail && off == 0:
		sub = fmt.Sprintf("live • %d lines • ↑ older • [q / b / ↵] return", len(lines))
	case tail:
		sub = fmt.Sprintf("scrolled −%d • %d-%d of %d • [End] live • [q / b / ↵] return",
			off, first+1, first+len(window), len(lines))
	default:
		sub = fmt.Sprintf("%d-%d of %d • ↑↓ scroll • [q / b / ↵] return",
			first+1, first+len(window), len(lines))
	}
	panel := tui.Panel(title, badge, sub, cols, body, window)

	segs := []tui.Segment{
		tui.NewSegment(tui.StWhite.Render("CloudVault v"+tui.Version), 100),
		tui.NewSegment(tui.StTitle.Render(title), 90),
		tui.NewSegment(tui.StMuted.Render(m.Clock()), 40),
	}
	hints := []tui.Hint{
		tui.NewHint("↑↓", "Scroll", tui.StKey, 60),
		tui.NewHint("Ctrl+Q", "Stop & Exit", tui.StRed, 25),
		tui.NewHint("q/b/↵", "Return", tui.StKey, 1000),
	}
	if tail {
		hints[0] = tui.NewHint("↑↓", "Older/Newer", tui.StKey, 60)
		hints = append(hints, tui.NewHint("Home/End", "Oldest/Live", tui.StKey, 20))
	}
	out := append([]string{m.Header(cols, segs)}, tui.Frame(panel, cols, body)...)
	return append(out, m.Footer(cols, mode, hints))
}

func (TextPageSubView) Sections(_ *tui.Model) []tui.Section { return nil }

func (TextPageSubView) HandleKey(m *tui.Model, key string) tea.Cmd {
	return m.TextPageKey(key)
}

func (TextPageSubView) ScrollSurface(m *tui.Model) (tui.Scroll, bool) {
	tail := m.CurrentView() == tui.ViewLogs
	return tui.NewScroll(m.ScrollPtr(), pageScrollMax(m), tail), true
}

func (TextPageSubView) OnDataUpdated(m *tui.Model) {
	if m.CurrentView() != tui.ViewLogs || m.Cols() <= 4 {
		m.SetLogRows(0)
		return
	}
	_, _, rows := logsContent(m, m.Cols()-4)
	if m.ScrollOffset() > 0 && m.LogRows() > 0 && len(rows) > m.LogRows() {
		m.SetScrollOffset(min(m.ScrollOffset()+len(rows)-m.LogRows(), max(pageScrollMax(m), 0)))
	}
	m.SetLogRows(len(rows))
}

func pageScrollMax(m *tui.Model) int {
	if m.Cols() <= 4 || m.Rows() <= 4 {
		return 0
	}
	_, _, lines := logsContent(m, m.Cols()-4)
	if m.CurrentView() == tui.ViewStreams {
		_, _, lines = streamsContent(m, m.Cols()-4)
	}
	return max(len(lines)-max(m.Rows()-4, 1), 0)
}

func logsContent(m *tui.Model, inner int) (string, string, []string) {
	lines := m.Diag().LogLines
	if len(lines) == 0 {
		for _, e := range reverseEntries(tui.GlobalLogBuffer.GetEntries(300, tui.LevelDebug, "")) {
			lines = append(lines, formatLogLine(e))
		}
	}
	if len(lines) == 0 {
		lines = []string{tui.StMuted.Render("No log entries recorded yet. Waiting for events…")}
	}
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		out = append(out, wrapLogRows(line, inner)...)
	}
	return "Live Activity & Event Stream", tui.StGreen.Render("● STREAMING (1s)"), out
}

const logIndent = 2

func wrapLogRows(line string, inner int) []string {
	if inner <= 0 {
		return nil
	}
	if inner <= logIndent+8 {
		return tui.Wrap(line, inner)
	}
	rows := tui.Wrap(line, inner-logIndent)
	for i := 1; i < len(rows); i++ {
		rows[i] = strings.Repeat(" ", logIndent) + rows[i]
	}
	return rows
}

func formatLogLine(e tui.LogEntry) string {
	head := tui.StMuted.Render(e.Timestamp.Format("15:04:05.000")) + " " + levelStyle(e.Level).Render(string(e.Level))
	if e.Category != "" {
		head += " " + tui.StCyan.Render("["+e.Category+"]")
	}
	if e.Method != "" && e.Path != "" {
		tail := fmt.Sprintf(" %s %s", e.Method, e.Path)
		if e.StatusCode != 0 {
			tail += fmt.Sprintf(" -> %d", e.StatusCode)
		}
		if e.LatencyMs != 0 {
			tail += fmt.Sprintf(" (%dms)", e.LatencyMs)
		}
		return head + tail
	}
	return head + " " + e.Message
}

func levelStyle(level tui.LogLevel) lipgloss.Style {
	switch level {
	case tui.LevelError:
		return tui.StRed
	case tui.LevelWarn:
		return tui.StAmber
	case tui.LevelInfo:
		return tui.StCyan
	default:
		return tui.StMuted
	}
}

func reverseEntries(entries []tui.LogEntry) []tui.LogEntry {
	out := make([]tui.LogEntry, 0, len(entries))
	for i := len(entries) - 1; i >= 0; i-- {
		out = append(out, entries[i])
	}
	return out
}

func streamsContent(m *tui.Model, inner int) (string, string, []string) {
	r := m.Diag().Report
	var lines []string
	active := 0
	if r != nil {
		active = len(r.ActiveStreams) + len(r.ActiveOptimizations)
		lines = append(lines, tui.Divider(fmt.Sprintf("ACTIVE VIDEO STREAMS (%d in flight)", len(r.ActiveStreams))))
		if len(r.ActiveStreams) == 0 {
			lines = append(lines, tui.StMuted.Render("none"))
		}
		for _, s := range r.ActiveStreams {
			lines = append(lines,
				tui.StWhite.Render(tui.Trunc(baseName(s.Path), inner-2)),
				tui.Row("  Path", tui.StMuted.Render(tui.Trunc(s.Path, max(inner-tui.LabelW-3, 8)))),
				tui.Row("  Client", fmt.Sprintf("%s %s %s %s %s", s.ClientIP, tui.StBorder.Render("│"),
					s.Quality, tui.StBorder.Render("│"), s.Duration)),
			)
		}
		lines = append(lines, tui.Divider(fmt.Sprintf("OPTIMIZATIONS / TRANSCODES (%d in flight)", len(r.ActiveOptimizations))))
		if len(r.ActiveOptimizations) == 0 {
			lines = append(lines, tui.StMuted.Render("none"))
		}
		for _, j := range r.ActiveOptimizations {
			lines = append(lines,
				tui.StWhite.Render(tui.Trunc(j.DestFilename, inner-2)),
				tui.Row("  Progress", fmt.Sprintf("%s %.0f%% %s %s %s ETA %ds",
					j.Status, j.Progress, tui.StBorder.Render("│"), j.Speed, tui.StBorder.Render("│"), j.ETASeconds)),
			)
		}
	}
	lines = append(lines, tui.Divider("BACKGROUND WORKERS"))
	lines = append(lines, tui.Row("Trash", fmt.Sprintf("Auto-cleaner active %s %s",
		tui.StBorder.Render("│"), tui.StMuted.Render(fmt.Sprintf("%d items in the bin, %d-day retention",
			m.Diag().Trashed, m.Cfg().TrashTTLDays)))))

	badge := tui.StMuted.Render("● Idle (0 Active)")
	if active > 0 {
		badge = tui.StGreen.Render(fmt.Sprintf("● %d In-Flight", active))
	}
	return "Active Streaming & Background Workers", badge, lines
}

func baseName(path string) string {
	if i := strings.LastIndex(path, "/"); i >= 0 && i+1 < len(path) {
		return path[i+1:]
	}
	return path
}

// --- Read-Only Report Viewers (ModalDoctor, ModalErrors, ModalExport) ---

// InfoModal is a read-only scrollable diagnostic pop-up viewer.
type InfoModal struct {
	ModalKind tui.ModalKind
}

func (im *InfoModal) Kind() tui.ModalKind { return im.ModalKind }

// OpenInfoModal opens one of the read-only diagnostic viewers.
func OpenInfoModal(m *tui.Model, kind tui.ModalKind) tea.Cmd {
	m.OpenModal(&InfoModal{ModalKind: kind})
	if kind == tui.ModalExport {
		m.SetExportState(tui.ExportResult{})
		return m.ExportReport()
	}
	return nil
}

func (im *InfoModal) ScrollMax(m *tui.Model, cols, rows int) int {
	if cols <= 4 || rows <= 4 {
		return 0
	}
	_, _, lines, _ := im.content(m, cols)
	h := min(len(lines)+2, max(rows-2, 3))
	return max(len(lines)-max(h-2, 1), 0)
}

func (im *InfoModal) HandleKey(m *tui.Model, msg tea.KeyPressMsg) tea.Cmd {
	switch tui.KeyName(msg) {
	case "esc", "q", "b", "enter", "space":
		m.CloseModal()
	}
	return nil
}

func (im *InfoModal) Render(m *tui.Model, cols, rows int) []string {
	title, badge, lines, w := im.content(m, cols)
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

func (im *InfoModal) content(m *tui.Model, cols int) (string, string, []string, int) {
	w := min(cols-4, 96)
	if w < 30 {
		w = cols
	}
	inner := w - 4
	switch im.ModalKind {
	case tui.ModalDoctor:
		title, badge, lines := doctorBody(m, inner)
		return title, badge, lines, w
	case tui.ModalErrors:
		title, badge, lines := errorsBody(m, inner)
		return title, badge, lines, w
	default:
		title, badge, lines := exportBody(m, inner)
		return title, badge, lines, w
	}
}

func doctorBody(m *tui.Model, inner int) (string, string, []string) {
	r := m.Diag().Report
	if r == nil {
		return "CloudVault Health Check", tui.StMuted.Render("● running…"),
			[]string{tui.StMuted.Render("Running diagnostics…")}
	}
	lines := []string{}
	for _, c := range r.Checks {
		lines = append(lines, fmt.Sprintf("%s %s %s",
			statusTag(c.Status), tui.StWhite.Render(c.Name), tui.StMuted.Render(tui.Trunc(c.Details, max(inner-tui.Width(c.Name)-10, 8)))))
		if c.Error != "" {
			lines = append(lines, tui.StRed.Render("  └─ "+tui.Trunc(tui.OneLine(c.Error), max(inner-6, 8))))
		}
	}
	s := m.Snap()
	lines = append(lines, tui.Divider("SYSTEM & RUNTIME METRICS"))
	lines = append(lines,
		tui.Row("Goroutines", fmt.Sprint(s.Met.Goroutines)),
		tui.Row("Heap", fmt.Sprintf("%.1f MB", metricFloat(r.Metrics, "heap_alloc_mb"))),
		tui.Row("Sys RAM", fmt.Sprintf("%.1f MB", metricFloat(r.Metrics, "sys_memory_mb"))),
		tui.Row("Disk", fmt.Sprintf("%.1f GB total · %.1f GB free", s.Storage.TotalGB, s.Storage.FreeGB)),
	)
	return "CloudVault Health Check", healthBadge(m), lines
}

func statusTag(status string) string {
	switch status {
	case "PASS":
		return tui.StGreen.Render("[PASS]")
	case "WARN":
		return tui.StAmber.Render("[WARN]")
	case "FAIL":
		return tui.StRed.Render("[FAIL]")
	default:
		return tui.StMuted.Render("[" + status + "]")
	}
}

func errorsBody(m *tui.Model, inner int) (string, string, []string) {
	entries := recentErrors(m)
	errs, warns := countLevels(entries)
	badge := tui.StGreen.Render("● All Clear")
	if errs > 0 || warns > 0 {
		badge = fmt.Sprintf("%s %s %s",
			numStyle(errs, tui.StRed).Render(fmt.Sprintf("● %d Errors", errs)), tui.StBorder.Render("│"),
			numStyle(warns, tui.StAmber).Render(fmt.Sprintf("● %d Warnings", warns)))
	}
	if len(entries) == 0 {
		return "Recent Errors & Warnings", badge, []string{tui.StGreen.Render("Nothing has gone wrong since the server started.")}
	}
	lines := []string{}
	for i, e := range entries {
		head := fmt.Sprintf("%s %s %s", tui.StMuted.Render(fmt.Sprintf("[%d]", i+1)),
			levelStyle(e.Level).Render("["+string(e.Level)+"]"), tui.StMuted.Render(e.Timestamp.Format("15:04:05")))
		if e.Category != "" {
			head += " " + tui.StCyan.Render(e.Category)
		}
		lines = append(lines, head)
		lines = append(lines, "  "+tui.Trunc(e.Message, max(inner-2, 8)))
		meta := []string{}
		if e.StatusCode != 0 {
			meta = append(meta, fmt.Sprintf("Status %d %s", e.StatusCode, statusDesc(e.StatusCode)))
		}
		if e.ClientIP != "" {
			meta = append(meta, "Client "+e.ClientIP)
		}
		if len(meta) > 0 {
			lines = append(lines, tui.StMuted.Render("  "+tui.Trunc(strings.Join(meta, " · "), max(inner-2, 8))))
		}
		if e.Details != "" {
			lines = append(lines, tui.StMuted.Render("  Cause: "+tui.Trunc(tui.OneLine(e.Details), max(inner-9, 8))))
		}
	}
	return "Recent Errors & Warnings", badge, lines
}

func statusDesc(code int) string {
	switch code {
	case 401:
		return "(not logged in)"
	case 403:
		return "(refused)"
	case 404:
		return "(not found)"
	case 412:
		return "(changed since)"
	case 413:
		return "(too large)"
	case 429:
		return "(too many tries)"
	case 500:
		return "(server error)"
	case 502:
		return "(bad gateway)"
	case 507:
		return "(out of space)"
	default:
		return ""
	}
}

func exportBody(m *tui.Model, inner int) (string, string, []string) {
	res := m.ExportState()
	switch {
	case res.Err() != nil:
		return "Diagnostic Report Export", tui.StRed.Render("● ERROR"),
			tui.Wrap(tui.StRed.Render("✗ "+tui.OneLine(res.Err().Error())), inner)
	case res.Done():
		return "Diagnostic Report Export", tui.StGreen.Render("● SAVED"), []string{
			tui.StGreen.Render("✓ The report was written."),
			"",
			tui.Row("File", tui.StCyan.Render(tui.Trunc(res.Path(), max(inner-tui.LabelW-1, 8)))),
			tui.Row("Size", fmt.Sprintf("%d bytes", res.Size())),
			"",
			tui.StMuted.Render("Read it with: cat \"" + tui.Trunc(res.Path(), max(inner-20, 8)) + "\""),
		}
	default:
		return "Diagnostic Report Export", tui.StMuted.Render("● working…"),
			[]string{tui.StMuted.Render("Writing the diagnostic report…")}
	}
}
