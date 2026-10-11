package main

// Diagnostics & Logs: the page for when something is wrong.
//
// It has a health panel at the top (the automated self-test, runtime numbers,
// whether verbose logging is on) and six tools below it. Four of the tools
// open a read-only viewer over the page; two open a scrolling page of their
// own, because logs and streams are long and want the whole window.

import (
	"fmt"
	"strings"

	"charm.land/lipgloss/v2"

	tea "charm.land/bubbletea/v2"
)

// btDiagPanelH is the height of the health panel: four rows and its borders.
const btDiagPanelH = 6

// diagScreen draws the Diagnostics & Logs page.
func (m *btModel) diagScreen(cols, rows int) []string {
	body := rows - 2
	secs := m.diagSections()
	var lines []string

	menuH := max(body, 3)
	if body >= 14 {
		menuH = max(body-btDiagPanelH, 3)
	}
	if len(secs[0].items)+2 <= menuH {
		secs[0].oneCol = true
	}
	if body >= 14 {
		health := btPanel("System Health & Diagnostic Overview", m.healthBadge(), "automated self-test",
			cols, btDiagPanelH, m.healthLines())
		lines = btVStack(health, m.btMenuPanel(secs[0], 0, cols, menuH))
	} else {
		lines = m.btMenuPanel(secs[0], 0, cols, menuH)
	}

	mode := "OFF"
	if m.cfg.Debug || IsVerboseDebug() {
		mode = "ON"
	}
	segs := []btSegment{
		{text: stWhite.Render("CloudVault v" + Version), prio: 100},
		{text: stTitle.Render("Diagnostics & Logs"), prio: 90},
		{text: stMuted.Render("Mode: " + mode), prio: 50},
		{text: stMuted.Render(m.clock()), prio: 40},
	}
	hints := []btHint{
		{key: "↑↓", label: "Move", style: stKey, prio: 60},
		{key: "↵", label: "Open", style: stKey, prio: 55},
		{key: "Ctrl+Q", label: "Stop & Exit", style: stRed, prio: 25},
		{key: "Esc/b", label: "Back", style: stKey, prio: 1000},
	}
	out := append([]string{m.header(cols, segs)}, btFrame(lines, cols, body)...)
	return append(out, m.footer(cols, "DIAGNOSTICS", hints))
}

// healthBadge is the self-test's verdict.
func (m *btModel) healthBadge() string {
	r := m.diag.Report
	if r == nil {
		return stMuted.Render("● running…")
	}
	switch r.OverallStatus {
	case "HEALTHY":
		return stGreen.Render("● PASS (Healthy)")
	case "DEGRADED":
		return stAmber.Render("● WARN (Degraded)")
	case "CRITICAL":
		return stRed.Render("● CRITICAL")
	default:
		return stMuted.Render("● " + r.OverallStatus)
	}
}

// healthLines are the health panel's rows.
func (m *btModel) healthLines() []string {
	r := m.diag.Report
	if r == nil {
		return []string{btRow("Health", stMuted.Render("Running diagnostics…"))}
	}
	errs, warns := btCountLevels(r.RecentErrors)
	debug := stMuted.Render("OFF (Standard Logging)")
	if r.VerboseDebug {
		debug = stGreen.Render("ON (Verbose Trace & Diagnostics)")
	}
	sep := stBorder.Render(" │ ")
	return []string{
		btRow("Health", m.healthBadge()),
		btRow("Counts", strings.Join([]string{
			stMuted.Render("Errors: ") + btNumStyle(errs, stRed).Render(fmt.Sprint(errs)),
			stMuted.Render("Warnings: ") + btNumStyle(warns, stAmber).Render(fmt.Sprint(warns)),
			stMuted.Render("Streams: ") + fmt.Sprint(len(r.ActiveStreams)),
			stMuted.Render("Trash: ") + fmt.Sprint(m.diag.Trashed),
		}, sep)),
		btRow("Runtime", strings.Join([]string{
			stMuted.Render("Goroutines: ") + fmt.Sprint(m.snap.Met.Goroutines),
			stMuted.Render("Heap: ") + fmt.Sprintf("%.1f MB", btMetricFloat(r.Metrics, "heap_alloc_mb")),
			stMuted.Render("Sys RAM: ") + fmt.Sprintf("%.1f MB", btMetricFloat(r.Metrics, "sys_memory_mb")),
		}, sep)),
		btRow("Debug", debug),
	}
}

// btNumStyle keeps a zero count quiet and colours anything above it.
func btNumStyle(n int, hot lipgloss.Style) lipgloss.Style {
	if n == 0 {
		return stMuted
	}
	return hot
}

// btCountLevels splits log entries into errors and warnings.
func btCountLevels(entries []LogEntry) (int, int) {
	errs, warns := 0, 0
	for _, e := range entries {
		switch e.Level {
		case LevelError:
			errs++
		case LevelWarn:
			warns++
		}
	}
	return errs, warns
}

// btMetricFloat reads one number out of the report's metric map.
func btMetricFloat(metrics map[string]interface{}, key string) float64 {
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

// diagSections is the list of tools.
func (m *btModel) diagSections() []btSection {
	return []btSection{{
		title:    "Diagnostic Tools & Inspections",
		badge:    btCount(6, "tools"),
		subtitle: "↑↓ move • ↵ open • [Esc/b] back to dashboard",
		items: []btItem{
			{num: 1, label: "Health Check",
				badge: func(*btModel) string { return stMuted.Render("[tests storage, ports, service]") },
				run:   func(m *btModel) tea.Cmd { return m.openInfo(btModalDoctor) }},
			{num: 2, label: "Live Logs",
				badge: func(*btModel) string { return stMuted.Render("[requests & events as they happen]") },
				run:   func(m *btModel) tea.Cmd { m.setView(btViewLogs); return nil }},
			{num: 3, label: "Recent Errors & Warnings",
				badge: (*btModel).errorBadge,
				run:   func(m *btModel) tea.Cmd { return m.openInfo(btModalErrors) }},
			{num: 4, label: "Active Streams & Background Jobs",
				badge: (*btModel).streamBadge,
				run:   func(m *btModel) tea.Cmd { m.setView(btViewStreams); return nil }},
			{num: 5, label: "Detailed Debug Logging On / Off",
				badge: (*btModel).debugBadge,
				run:   func(m *btModel) tea.Cmd { return m.do(actDebug, "", "") }},
			{num: 6, label: "Save Diagnostic Report to a File",
				badge: func(*btModel) string { return stMuted.Render("[.txt in your home folder]") },
				run:   func(m *btModel) tea.Cmd { return m.openInfo(btModalExport) }},
		},
	}}
}

// errorBadge counts what the errors viewer would show.
func (m *btModel) errorBadge() string {
	entries := m.recentErrors()
	errs, warns := btCountLevels(entries)
	if errs == 0 && warns == 0 {
		return stGreen.Render("[All clear]")
	}
	return btNumStyle(errs, stRed).Render(fmt.Sprintf("[%d Errors ✗]", errs)) + " " +
		btNumStyle(warns, stAmber).Render(fmt.Sprintf("[%d Warnings ⚠]", warns))
}

// streamBadge counts what is in flight.
func (m *btModel) streamBadge() string {
	n := 0
	if r := m.diag.Report; r != nil {
		n = len(r.ActiveStreams) + len(r.ActiveOptimizations)
	}
	if n == 0 {
		return stMuted.Render("[Idle]")
	}
	return stGreen.Render(fmt.Sprintf("[%d Active]", n))
}

// recentErrors is the report's error list, or the app's own log buffer when
// the report has not arrived yet.
func (m *btModel) recentErrors() []LogEntry {
	if r := m.diag.Report; r != nil && len(r.RecentErrors) > 0 {
		return r.RecentErrors
	}
	return GlobalLogBuffer.GetErrors(25)
}

// --- the two scrolling pages ---

// textPageScreen draws the live logs or the active streams: one panel filling
// the window, scrolled by the arrow keys or the wheel.
//
// The log is anchored to the bottom, the way a log reads: it opens on the
// newest line and the offset counts the lines hidden below the window, so
// scrolling up walks into older entries and End comes back to live. The
// streams page is a list of what is running now, so it stays anchored to the
// top.
func (m *btModel) textPageScreen(cols, rows int) []string {
	body := rows - 2
	title, badge, lines := m.logsContent(cols - 4)
	mode, tail := "LIVE STREAM", true
	if m.view == btViewStreams {
		title, badge, lines = m.streamsContent(cols - 4)
		mode, tail = "STREAM MONITOR", false
	}

	visible := max(body-2, 1)
	off := min(max(m.scroll, 0), max(len(lines)-visible, 0))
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
	panel := btPanel(title, badge, sub, cols, body, window)

	segs := []btSegment{
		{text: stWhite.Render("CloudVault v" + Version), prio: 100},
		{text: stTitle.Render(title), prio: 90},
		{text: stMuted.Render(m.clock()), prio: 40},
	}
	hints := []btHint{
		{key: "↑↓", label: "Scroll", style: stKey, prio: 60},
		{key: "Ctrl+Q", label: "Stop & Exit", style: stRed, prio: 25},
		{key: "q/b/↵", label: "Return", style: stKey, prio: 1000},
	}
	if tail {
		hints[0] = btHint{key: "↑↓", label: "Older/Newer", style: stKey, prio: 60}
		hints = append(hints, btHint{key: "Home/End", label: "Oldest/Live", style: stKey, prio: 20})
	}
	out := append([]string{m.header(cols, segs)}, btFrame(panel, cols, body)...)
	return append(out, m.footer(cols, mode, hints))
}

// logsContent is the live log, from the service's journal when it is running
// and from the app's own buffer otherwise.
func (m *btModel) logsContent(inner int) (string, string, []string) {
	lines := m.diag.LogLines
	if len(lines) == 0 {
		for _, e := range btReverse(GlobalLogBuffer.GetEntries(300, LevelDebug, "")) {
			lines = append(lines, btLogLine(e))
		}
	}
	if len(lines) == 0 {
		lines = []string{stMuted.Render("No log entries recorded yet. Waiting for events…")}
	}
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		out = append(out, btLogRows(line, inner)...)
	}
	return "Live Activity & Event Stream", stGreen.Render("● STREAMING (1s)"), out
}

// btLogIndent is how far the rest of a long log line is set in, so a wrapped
// entry reads as one entry and not as several.
const btLogIndent = 2

// btLogRows breaks one log line into the rows it needs. A log line is worth
// reading whole - a cut-off path or error says nothing - so it wraps instead
// of being truncated.
func btLogRows(line string, inner int) []string {
	if inner <= 0 {
		return nil
	}
	if inner <= btLogIndent+8 {
		// Too narrow to set anything in; wrap on the full width instead.
		return btWrap(line, inner)
	}
	rows := btWrap(line, inner-btLogIndent)
	for i := 1; i < len(rows); i++ {
		rows[i] = strings.Repeat(" ", btLogIndent) + rows[i]
	}
	return rows
}

// btLogLine formats one buffered log entry.
func btLogLine(e LogEntry) string {
	head := stMuted.Render(e.Timestamp.Format("15:04:05.000")) + " " + btLevelStyle(e.Level).Render(string(e.Level))
	if e.Category != "" {
		head += " " + stCyan.Render("["+e.Category+"]")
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

// btLevelStyle colours a log level.
func btLevelStyle(level LogLevel) lipgloss.Style {
	switch level {
	case LevelError:
		return stRed
	case LevelWarn:
		return stAmber
	case LevelInfo:
		return stCyan
	default:
		return stMuted
	}
}

// btReverse returns entries oldest first, which is how a log reads.
func btReverse(entries []LogEntry) []LogEntry {
	out := make([]LogEntry, 0, len(entries))
	for i := len(entries) - 1; i >= 0; i-- {
		out = append(out, entries[i])
	}
	return out
}

// streamsContent lists what the server is busy with.
func (m *btModel) streamsContent(inner int) (string, string, []string) {
	r := m.diag.Report
	var lines []string
	active := 0
	if r != nil {
		active = len(r.ActiveStreams) + len(r.ActiveOptimizations)
		lines = append(lines, btDivider(fmt.Sprintf("ACTIVE VIDEO STREAMS (%d in flight)", len(r.ActiveStreams))))
		if len(r.ActiveStreams) == 0 {
			lines = append(lines, stMuted.Render("none"))
		}
		for _, s := range r.ActiveStreams {
			lines = append(lines,
				stWhite.Render(btTrunc(btBase(s.Path), inner-2)),
				btRow("  Path", stMuted.Render(btTrunc(s.Path, max(inner-btLabelW-3, 8)))),
				btRow("  Client", fmt.Sprintf("%s %s %s %s %s", s.ClientIP, stBorder.Render("│"),
					s.Quality, stBorder.Render("│"), s.Duration)),
			)
		}
		lines = append(lines, btDivider(fmt.Sprintf("OPTIMIZATIONS / TRANSCODES (%d in flight)", len(r.ActiveOptimizations))))
		if len(r.ActiveOptimizations) == 0 {
			lines = append(lines, stMuted.Render("none"))
		}
		for _, j := range r.ActiveOptimizations {
			lines = append(lines,
				stWhite.Render(btTrunc(j.DestFilename, inner-2)),
				btRow("  Progress", fmt.Sprintf("%s %.0f%% %s %s %s ETA %ds",
					j.Status, j.Progress, stBorder.Render("│"), j.Speed, stBorder.Render("│"), j.ETASeconds)),
			)
		}
	}
	lines = append(lines, btDivider("BACKGROUND WORKERS"))
	lines = append(lines, btRow("Trash", fmt.Sprintf("Auto-cleaner active %s %s",
		stBorder.Render("│"), stMuted.Render(fmt.Sprintf("%d items in the bin, %d-day retention",
			m.diag.Trashed, m.cfg.TrashTTLDays)))))

	badge := stMuted.Render("● Idle (0 Active)")
	if active > 0 {
		badge = stGreen.Render(fmt.Sprintf("● %d In-Flight", active))
	}
	return "Active Streaming & Background Workers", badge, lines
}

// btBase is the last component of a path.
func btBase(path string) string {
	if i := strings.LastIndex(path, "/"); i >= 0 && i+1 < len(path) {
		return path[i+1:]
	}
	return path
}

// --- the read-only viewers ---

// infoContent is the open report viewer's text, and how wide its box is.
func (m *btModel) infoContent(cols int) (string, string, []string, int) {
	w := min(cols-4, 96)
	if w < 30 {
		w = cols
	}
	inner := w - 4
	switch m.modal {
	case btModalDoctor:
		title, badge, lines := m.doctorBody(inner)
		return title, badge, lines, w
	case btModalErrors:
		title, badge, lines := m.errorsBody(inner)
		return title, badge, lines, w
	default:
		title, badge, lines := m.exportBody(inner)
		return title, badge, lines, w
	}
}

// infoBox draws whichever report viewer is open, scrolled to modalScroll.
func (m *btModel) infoBox(cols, rows int) []string {
	title, badge, lines, w := m.infoContent(cols)
	h := min(len(lines)+2, max(rows-2, 3))
	visible := max(h-2, 1)
	scroll := min(m.modalScroll, max(len(lines)-visible, 0))
	window := lines
	if len(window) > visible {
		window = window[scroll : scroll+visible]
	}
	sub := "press [↵], [b] or [q] to return"
	if len(lines) > visible {
		sub = fmt.Sprintf("↑↓ scroll • %d more • [↵] return", len(lines)-scroll-visible)
	}
	return btPanel(title, badge, sub, w, h, window)
}

// pageScrollMax is how far the open scrolling page can go, so a key or a
// wheel notch cannot scroll past the end of the text.
func (m *btModel) pageScrollMax() int {
	if m.cols <= 4 || m.rows <= 4 {
		return 0
	}
	_, _, lines := m.logsContent(m.cols - 4)
	if m.view == btViewStreams {
		_, _, lines = m.streamsContent(m.cols - 4)
	}
	return max(len(lines)-max(m.rows-4, 1), 0)
}

// modalScrollMax is the same limit for an open report viewer.
func (m *btModel) modalScrollMax() int {
	if m.cols <= 4 || m.rows <= 4 {
		return 0
	}
	_, _, lines, _ := m.infoContent(m.cols)
	h := min(len(lines)+2, max(m.rows-2, 3))
	return max(len(lines)-max(h-2, 1), 0)
}

// doctorBody is the self-test, check by check.
func (m *btModel) doctorBody(inner int) (string, string, []string) {
	r := m.diag.Report
	if r == nil {
		return "CloudVault Health Check", stMuted.Render("● running…"),
			[]string{stMuted.Render("Running diagnostics…")}
	}
	lines := []string{}
	for _, c := range r.Checks {
		lines = append(lines, fmt.Sprintf("%s %s %s",
			btStatusTag(c.Status), stWhite.Render(c.Name), stMuted.Render(btTrunc(c.Details, max(inner-btWidth(c.Name)-10, 8)))))
		if c.Error != "" {
			lines = append(lines, stRed.Render("  └─ "+btTrunc(btOneLine(c.Error), max(inner-6, 8))))
		}
	}
	lines = append(lines, btDivider("SYSTEM & RUNTIME METRICS"))
	lines = append(lines,
		btRow("Goroutines", fmt.Sprint(m.snap.Met.Goroutines)),
		btRow("Heap", fmt.Sprintf("%.1f MB", btMetricFloat(r.Metrics, "heap_alloc_mb"))),
		btRow("Sys RAM", fmt.Sprintf("%.1f MB", btMetricFloat(r.Metrics, "sys_memory_mb"))),
		btRow("Disk", fmt.Sprintf("%.1f GB total · %.1f GB free", m.snap.Storage.TotalGB, m.snap.Storage.FreeGB)),
	)
	return "CloudVault Health Check", m.healthBadge(), lines
}

// btStatusTag is a check's verdict as a tag.
func btStatusTag(status string) string {
	switch status {
	case "PASS":
		return stGreen.Render("[PASS]")
	case "WARN":
		return stAmber.Render("[WARN]")
	case "FAIL":
		return stRed.Render("[FAIL]")
	default:
		return stMuted.Render("[" + status + "]")
	}
}

// errorsBody lists recent errors and warnings with what caused them.
func (m *btModel) errorsBody(inner int) (string, string, []string) {
	entries := m.recentErrors()
	errs, warns := btCountLevels(entries)
	badge := stGreen.Render("● All Clear")
	if errs > 0 || warns > 0 {
		badge = fmt.Sprintf("%s %s %s",
			btNumStyle(errs, stRed).Render(fmt.Sprintf("● %d Errors", errs)), stBorder.Render("│"),
			btNumStyle(warns, stAmber).Render(fmt.Sprintf("● %d Warnings", warns)))
	}
	if len(entries) == 0 {
		return "Recent Errors & Warnings", badge, []string{stGreen.Render("Nothing has gone wrong since the server started.")}
	}
	lines := []string{}
	for i, e := range entries {
		head := fmt.Sprintf("%s %s %s", stMuted.Render(fmt.Sprintf("[%d]", i+1)),
			btLevelStyle(e.Level).Render("["+string(e.Level)+"]"), stMuted.Render(e.Timestamp.Format("15:04:05")))
		if e.Category != "" {
			head += " " + stCyan.Render(e.Category)
		}
		lines = append(lines, head)
		lines = append(lines, "  "+btTrunc(e.Message, max(inner-2, 8)))
		meta := []string{}
		if e.StatusCode != 0 {
			meta = append(meta, fmt.Sprintf("Status %d %s", e.StatusCode, btStatusDesc(e.StatusCode)))
		}
		if e.ClientIP != "" {
			meta = append(meta, "Client "+e.ClientIP)
		}
		if len(meta) > 0 {
			lines = append(lines, stMuted.Render("  "+btTrunc(strings.Join(meta, " · "), max(inner-2, 8))))
		}
		if e.Details != "" {
			lines = append(lines, stMuted.Render("  Cause: "+btTrunc(btOneLine(e.Details), max(inner-9, 8))))
		}
	}
	return "Recent Errors & Warnings", badge, lines
}

// btStatusDesc names the HTTP statuses that show up in CloudVault's own logs.
func btStatusDesc(code int) string {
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

// exportBody reports where the diagnostic report was written.
func (m *btModel) exportBody(inner int) (string, string, []string) {
	res := m.export
	switch {
	case res.err != nil:
		return "Diagnostic Report Export", stRed.Render("● ERROR"),
			btWrap(stRed.Render("✗ "+btOneLine(res.err.Error())), inner)
	case res.done:
		return "Diagnostic Report Export", stGreen.Render("● SAVED"), []string{
			stGreen.Render("✓ The report was written."),
			"",
			btRow("File", stCyan.Render(btTrunc(res.path, max(inner-btLabelW-1, 8)))),
			btRow("Size", fmt.Sprintf("%d bytes", res.size)),
			"",
			stMuted.Render("Read it with: cat \"" + btTrunc(res.path, max(inner-20, 8)) + "\""),
		}
	default:
		return "Diagnostic Report Export", stMuted.Render("● working…"),
			[]string{stMuted.Render("Writing the diagnostic report…")}
	}
}
