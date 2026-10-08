package main

// Diagnostic Center ([6] / d) and its sub-views, rendered by the TUI engine.
// Doctor, Errors and Export are centred modals over the Diagnostic Center;
// Live Logs and Streams are full views.

import (
	"fmt"
	"path/filepath"
)

func debugModeOn(cfg *Config, rep *DoctorReport) bool {
	return cfg.Debug || IsVerboseDebug() || (rep != nil && rep.VerboseDebug)
}

func doctorBadge(rep *DoctorReport) string {
	if rep == nil {
		return fmt.Sprintf("%s● …%s", colMuted, ansiReset)
	}
	switch rep.OverallStatus {
	case "DEGRADED":
		return fmt.Sprintf("%s● WARN (Degraded)%s", colYellow, ansiReset)
	case "CRITICAL":
		return fmt.Sprintf("%s● CRITICAL%s", colRed, ansiReset)
	}
	return fmt.Sprintf("%s● PASS (Healthy)%s", colNeonGreen, ansiReset)
}

func countLevels(entries []LogEntry) (errs, warns int) {
	for _, e := range entries {
		switch e.Level {
		case LevelError:
			errs++
		case LevelWarn:
			warns++
		}
	}
	return
}

func plural(n int, one, many string) string {
	if n > 1 {
		return many
	}
	return one
}

func (a *dashApp) renderDebugCenter(cols, rows int) []string {
	if cols < minCols || rows < minRows {
		return tooSmall(cols, rows)
	}
	rep := a.data.Diag().Report
	debugStatus := "OFF"
	if a.cfg.Debug || IsVerboseDebug() {
		debugStatus = "ON"
	}
	header := panelTop(fitSegments([]stripSeg{
		{"CloudVault v" + Version, 100},
		{"Debugging & Diagnostic Center", 90},
		{"Mode: " + debugStatus, 50},
		{a.now().Format("15:04:05"), 40},
	}, " │ ", cols-8), "", cols)

	var errCount, warnCount, streams, logCount int
	var overview []string
	if rep == nil {
		overview = []string{colMuted + "Running diagnostics…" + ansiReset}
	} else {
		errCount, warnCount = countLevels(rep.RecentErrors)
		streams = len(rep.ActiveStreams) + len(rep.ActiveOptimizations)
		logCount = len(GlobalLogBuffer.GetEntries(100, LevelDebug, ""))
		if c, ok := rep.Metrics["log_buffer_count"].(float64); ok && int(c) > 0 {
			logCount = int(c)
		} else if c, ok := rep.Metrics["log_buffer_count"].(int); ok && c > 0 {
			logCount = c
		}
		errStr := fmt.Sprintf("%s0 ✓%s", colNeonGreen, ansiReset)
		if errCount > 0 {
			errStr = fmt.Sprintf("%s%d ✗%s", colRed, errCount, ansiReset)
		}
		warnStr := fmt.Sprintf("%s0%s", colWhite, ansiReset)
		if warnCount > 0 {
			warnStr = fmt.Sprintf("%s%d ⚠%s", colYellow, warnCount, ansiReset)
		}
		streamStr := fmt.Sprintf("%s0%s", colWhite, ansiReset)
		if streams > 0 {
			streamStr = fmt.Sprintf("%s%d ●%s", colBrightCyan, streams, ansiReset)
		}
		debugModeTag := colRed + "OFF (Standard Logging)" + ansiReset
		if debugModeOn(a.cfg, rep) {
			debugModeTag = colNeonGreen + "ON (Verbose Trace & Diagnostics)" + ansiReset
		}
		overview = []string{
			fmt.Sprintf("%sOverall Health%s   %s", colMuted, ansiReset, doctorBadge(rep)),
			fmt.Sprintf("%sDiagnostics%s      Logs: %s%d%s  %s│%s  Errors: %s  %s│%s  Warnings: %s  %s│%s  Streams: %s",
				colMuted, ansiReset, colWhite, logCount, ansiReset,
				colBorder, ansiReset, errStr, colBorder, ansiReset, warnStr, colBorder, ansiReset, streamStr),
			fmt.Sprintf("%sRuntime Metrics%s  Goroutines: %s%v%s threads  %s│%s  Heap: %s%.1f MB%s  %s│%s  Sys RAM: %s%.1f MB%s",
				colMuted, ansiReset, colWhite, rep.Metrics["goroutines"], ansiReset, colBorder, ansiReset,
				colWhite, rep.Metrics["heap_alloc_mb"], ansiReset, colBorder, ansiReset, colWhite, rep.Metrics["sys_ram_mb"], ansiReset),
			fmt.Sprintf("%sDebug Mode%s       %s", colMuted, ansiReset, debugModeTag),
		}
	}

	errPart := fmt.Sprintf("%s[0 Errors ✓]%s", colNeonGreen, ansiReset)
	if errCount > 0 {
		errPart = fmt.Sprintf("%s[%d %s ✗]%s", colRed, errCount, plural(errCount, "Error", "Errors"), ansiReset)
	}
	errorsBadge := errPart
	if warnCount > 0 {
		errorsBadge += fmt.Sprintf("  %s[%d %s ⚠]%s", colYellow, warnCount, plural(warnCount, "Warning", "Warnings"), ansiReset)
	}
	streamsBadge := fmt.Sprintf("%s[%d Active]%s", colCyan, streams, ansiReset)
	if streams == 0 {
		streamsBadge = fmt.Sprintf("%s[0 Active]%s", colMuted, ansiReset)
	}
	debugToggleBadge := fmt.Sprintf("%s[Currently: OFF ✗]%s", colRed, ansiReset)
	if debugModeOn(a.cfg, rep) {
		debugToggleBadge = fmt.Sprintf("%s[Currently: ON ✓]%s", colNeonGreen, ansiReset)
	}
	tools := renderMenuItems([]menuItem{
		{"[1] Run System Health Check (\"Doctor\")", fmt.Sprintf("%s[Self-Test Storage, Ports, Systemd]%s", colMuted, ansiReset)},
		{"[2] Live Real-Time Logs & Activity Stream", fmt.Sprintf("%s[Stream HTTP Requests & Events]%s", colNeonGreen, ansiReset)},
		{"[3] Recent Errors & Warnings Inspector", errorsBadge},
		{"[4] Active Streaming & Background Jobs", streamsBadge},
		{"[5] Toggle Verbose Debug Mode", debugToggleBadge},
		{"[6] Export Full Diagnostic Report (.txt)", fmt.Sprintf("%s[Bundle Diagnostics to File]%s", colMuted, ansiReset)},
	}, cols-4)

	footer := a.renderFooter(cols, "DIAGNOSTICS", []stripSeg{
		hint("1", "Doctor", colBrightCyan, 60), hint("2", "Logs", colNeonGreen, 50),
		hint("3", "Errors", colYellow, 40), hint("4", "Streams", colCyan, 30),
		hint("5", "Toggle", colOrange, 20), hint("6", "Export", colBrightCyan, 10),
		hint("b", "Back", colRed, 1000),
	})

	bodyH := rows - 2
	toolsPanel := func(h int) []string {
		return Panel("Diagnostic Tools & Inspections", "[6 Tools]", "[1-6] select • [b/q/Esc] back to dashboard", cols, h, tools)
	}
	var body []string
	if bodyH >= 6+8 {
		body = VStack(
			Panel("System Health & Diagnostic Overview", doctorBadge(rep), "automated self-test", cols, 6, overview),
			toolsPanel(bodyH-6))
	} else {
		body = toolsPanel(bodyH)
	}
	return VStack([]string{header}, body, []string{footer})
}

// returnFooter is the footer of the full-screen sub-views.
func (a *dashApp) returnFooter(cols int, mode string) string {
	return a.renderFooter(cols, mode, []stripSeg{
		{fmt.Sprintf("Press %s[q]%s, %s[b]%s, or %s[Enter]%s to return", colBrightCyan, ansiReset, colBrightCyan, ansiReset, colBrightCyan, ansiReset), 1000},
	})
}

// renderLogStream is the Live Activity & Event Stream view.
func (a *dashApp) renderLogStream(cols, rows int) []string {
	if cols < minCols || rows < minRows {
		return tooSmall(cols, rows)
	}
	visible := rows - 3
	lines := a.data.Diag().LogLines
	if len(lines) == 0 {
		entries := GlobalLogBuffer.GetEntries(max(visible, 1), LevelDebug, "")
		if len(entries) == 0 {
			lines = []string{fmt.Sprintf("%sNo log entries recorded yet. Waiting for events...%s", colMuted, ansiReset)}
		}
		for i := len(entries) - 1; i >= 0; i-- {
			e := entries[i]
			lvlCol := ansiReset
			switch e.Level {
			case LevelError:
				lvlCol = colRed
			case LevelWarn:
				lvlCol = colYellow
			case LevelInfo:
				lvlCol = colBrightCyan
			case LevelDebug:
				lvlCol = colMuted
			}
			if e.Method != "" {
				lines = append(lines, fmt.Sprintf("[%s] %s%-5s%s [%s] %s %s -> %d (%dms)",
					e.Timestamp.Format("15:04:05.000"), lvlCol, e.Level, ansiReset, e.Category, e.Method, e.Path, e.StatusCode, e.LatencyMs))
			} else {
				lines = append(lines, fmt.Sprintf("[%s] %s%-5s%s [%s] %s",
					e.Timestamp.Format("15:04:05.000"), lvlCol, e.Level, ansiReset, e.Category, e.Message))
			}
		}
	}
	if len(lines) > visible {
		lines = lines[len(lines)-visible:]
	}
	badge := fmt.Sprintf("%s● STREAMING (1s)%s", colNeonGreen, ansiReset)
	panel := Panel("Live Activity & Event Stream", badge, "[q / b / Enter] return to debug menu", cols, rows-1, lines)
	return VStack(panel, []string{a.returnFooter(cols, "LIVE STREAM")})
}

// renderStreams is the Active Streaming & Background Workers view.
func (a *dashApp) renderStreams(cols, rows int) []string {
	if cols < minCols || rows < minRows {
		return tooSmall(cols, rows)
	}
	d := a.data.Diag()
	var streams []ActiveStreamInfo
	var opts []ActiveOptimizeInfo
	if d.Report != nil {
		streams, opts = d.Report.ActiveStreams, d.Report.ActiveOptimizations
	}
	total := len(streams) + len(opts)
	badge := fmt.Sprintf("%s● %d In-Flight%s", colBrightCyan, total, ansiReset)
	if total == 0 {
		badge = fmt.Sprintf("%s● Idle (0 Active)%s", colNeonGreen, ansiReset)
	}
	lines := []string{fmt.Sprintf(" %sACTIVE VIDEO STREAMS (%d in-flight):%s", ansiBold+colBrightCyan, len(streams), ansiReset)}
	if len(streams) == 0 {
		lines = append(lines, fmt.Sprintf("   %s• No active video streaming sessions right now.%s", colMuted, ansiReset))
	}
	for idx, s := range streams {
		displayID := s.ID
		if len(displayID) > 28 {
			displayID = displayID[:27] + "…"
		}
		lines = append(lines,
			fmt.Sprintf("   %s[%d]%s %s• [%s]%s File: %s", ansiBold+colWhite, idx+1, ansiReset, colBrightCyan, displayID, ansiReset, filepath.Base(s.Path)),
			fmt.Sprintf("       Full Path: %s", s.Path),
			fmt.Sprintf("       Quality: %s%s%s │ Client IP: %s%s%s │ Streamed: %s%s%s",
				colBrightCyan, s.Quality, ansiReset, colWhite, s.ClientIP, ansiReset, colNeonGreen, s.Duration, ansiReset))
	}
	lines = append(lines, "", fmt.Sprintf(" %sACTIVE VIDEO OPTIMIZATIONS / TRANSCODES (%d in-flight):%s", ansiBold+colBrightCyan, len(opts), ansiReset))
	if len(opts) == 0 {
		lines = append(lines, fmt.Sprintf("   %s• No video optimization or transcoding workers active right now.%s", colMuted, ansiReset))
	}
	for idx, opt := range opts {
		etaStr := fmt.Sprintf("%ds", opt.ETASeconds)
		if opt.ETASeconds >= 60 {
			etaStr = fmt.Sprintf("%dm %ds", opt.ETASeconds/60, opt.ETASeconds%60)
		}
		lines = append(lines,
			fmt.Sprintf("   %s[%d]%s %s• [%s]%s %s", ansiBold+colWhite, idx+1, ansiReset, colBrightCyan, opt.Status, ansiReset, opt.DestFilename),
			fmt.Sprintf("       Progress: %s%.1f%%%s │ Speed: %s%s%s │ ETA: ~%s │ Running: %s%s%s",
				colBrightCyan, opt.Progress, ansiReset, colWhite, opt.Speed, ansiReset, etaStr, colNeonGreen, opt.Duration, ansiReset))
	}
	lines = append(lines, "",
		fmt.Sprintf(" %sBACKGROUND WORKERS & DAEMONS:%s", ansiBold+colBrightCyan, ansiReset),
		fmt.Sprintf("   • Trash Auto-Cleaner: Active (%d items in bin, %d-day TTL retention)", d.Trashed, a.cfg.TrashTTLDays))
	if room := rows - 3; len(lines) > room {
		lines = append(lines[:max(room-1, 0)], fmt.Sprintf("%s… %d more lines (enlarge the window)%s", colMuted, len(lines)-room+1, ansiReset))
	}
	panel := Panel("Active Streaming & Background Workers", badge, "[q / b / Enter] return to debug menu", cols, rows-1, lines)
	return VStack(panel, []string{a.returnFooter(cols, "STREAM MONITOR")})
}

// ---------------------------------------------------------------------------
// Modals
// ---------------------------------------------------------------------------

const modalReturnHint = "press [Enter], [b], or [q] to return"

// renderModal builds the centred modal box for the active modal. It never
// exceeds cols-2 × rows-2 and scrolls when the content is taller.
func (a *dashApp) renderModal(cols, rows int) []string {
	title, badge, body := a.modalContent()
	w := min(cols-4, 96)
	maxH := rows - 2
	h := min(len(body)+2, maxH)
	room := h - 2
	if len(body) > room {
		maxScroll := len(body) - (room - 1)
		a.modalScroll = min(max(a.modalScroll, 0), maxScroll)
		rest := len(body) - a.modalScroll - (room - 1)
		view := append([]string(nil), body[a.modalScroll:a.modalScroll+room-1]...)
		more := fmt.Sprintf("%s↑/↓ scroll · %d more%s", colMuted, rest, ansiReset)
		if rest == 0 {
			more = fmt.Sprintf("%s↑/↓ scroll · end%s", colMuted, ansiReset)
		}
		body = append(view, more)
	} else {
		a.modalScroll = 0
	}
	return Panel(title, badge, modalReturnHint, w, h, body)
}

func (a *dashApp) modalContent() (title, badge string, body []string) {
	rep := a.data.Diag().Report
	switch a.modal {
	case modalDoctor:
		return doctorModal(rep)
	case modalErrors:
		return errorsModal(rep)
	case modalExport:
		return exportModal(a.export)
	}
	return "", "", nil
}

func doctorModal(rep *DoctorReport) (string, string, []string) {
	title := "CloudVault System Health Check (\"Doctor\")"
	if rep == nil {
		return title, doctorBadge(nil), []string{colMuted + "Running health checks…" + ansiReset}
	}
	overallColor := colNeonGreen
	switch rep.OverallStatus {
	case "DEGRADED":
		overallColor = colYellow
	case "CRITICAL":
		overallColor = colRed
	}
	badge := fmt.Sprintf("%s● %s%s", overallColor, rep.OverallStatus, ansiReset)
	var body []string
	for _, c := range rep.Checks {
		mark := colNeonGreen + "[PASS]" + ansiReset
		switch c.Status {
		case "WARN":
			mark = colYellow + "[WARN]" + ansiReset
		case "FAIL":
			mark = colRed + "[FAIL]" + ansiReset
		}
		body = append(body, fmt.Sprintf(" %s  %-26s %s", mark, c.Name, c.Details))
		if c.Error != "" {
			body = append(body, fmt.Sprintf("        %s└─ Error: %s%s", colRed, c.Error, ansiReset))
		}
	}
	body = append(body, Divider("SYSTEM & RUNTIME METRICS"),
		fmt.Sprintf("  • Goroutines:    %v threads        • CPU Cores:      %v cores", rep.Metrics["goroutines"], rep.Metrics["cpu_cores"]),
		fmt.Sprintf("  • Heap Alloc:    %.2f MB            • Sys Memory:     %.2f MB", rep.Metrics["heap_alloc_mb"], rep.Metrics["sys_ram_mb"]))
	if tot, ok := rep.Metrics["disk_total_gb"]; ok {
		body = append(body, fmt.Sprintf("  • Storage Disk:  %.2f GB total (%.2f GB free)", tot, rep.Metrics["disk_free_gb"]))
	}
	return title, badge, body
}

func errorsModal(rep *DoctorReport) (string, string, []string) {
	title := "Recent Errors & Warnings Inspector"
	var errors []LogEntry
	if rep != nil {
		errors = rep.RecentErrors
	}
	if len(errors) == 0 {
		errors = GlobalLogBuffer.GetErrors(25)
	}
	errCount, warnCount := countLevels(errors)
	var badge string
	if len(errors) == 0 {
		badge = fmt.Sprintf("%s● All Clear%s", colNeonGreen, ansiReset)
	} else {
		errPart := fmt.Sprintf("%s● 0 Errors%s", colNeonGreen, ansiReset)
		if errCount > 0 {
			errPart = fmt.Sprintf("%s● %d %s%s", colRed, errCount, plural(errCount, "Error", "Errors"), ansiReset)
		}
		warnPart := fmt.Sprintf("%s● %d %s%s", colYellow, warnCount, plural(warnCount, "Warning", "Warnings"), ansiReset)
		badge = fmt.Sprintf("%s │ %s", errPart, warnPart)
	}
	if len(errors) == 0 {
		return title, badge, []string{fmt.Sprintf(" %s✓ No errors or warnings captured! All backend operations healthy.%s", colNeonGreen, ansiReset)}
	}
	var body []string
	for idx, e := range errors {
		lvlCol := colYellow
		if e.Level == LevelError {
			lvlCol = colRed
		}
		body = append(body, fmt.Sprintf(" [%d] %s[%s]%s %s │ Category: %s", idx+1, lvlCol, e.Level, ansiReset, e.Timestamp.Format("15:04:05"), e.Category))
		statusStr, clientStr := "", ""
		if e.StatusCode > 0 {
			statusStr = fmt.Sprintf(" │ Status: %d%s", e.StatusCode, httpStatusDesc(e.StatusCode))
		}
		if e.ClientIP != "" {
			clientStr = fmt.Sprintf(" │ Client: %s", e.ClientIP)
		}
		body = append(body, fmt.Sprintf("     Event: %s%s%s", e.Message, statusStr, clientStr))
		if e.Details != "" {
			body = append(body, fmt.Sprintf("     %sCause: %s%s", colRed, e.Details, ansiReset))
		}
	}
	return title, badge, body
}

func httpStatusDesc(code int) string {
	switch code {
	case 401:
		return " (Unauthorized / Auth Check)"
	case 403:
		return " (Forbidden / Access Denied)"
	case 404:
		return " (Not Found)"
	case 429:
		return " (Rate Limited)"
	case 500:
		return " (Internal Server Error)"
	case 502:
		return " (Bad Gateway)"
	}
	return ""
}

func exportModal(res exportResult) (string, string, []string) {
	title := "Diagnostic Report Export"
	if !res.done {
		return title, fmt.Sprintf("%s● …%s", colMuted, ansiReset), []string{colMuted + " Exporting diagnostic report…" + ansiReset}
	}
	if res.err != nil {
		return title, fmt.Sprintf("%s● ERROR%s", colRed, ansiReset), []string{fmt.Sprintf(" Failed to write diagnostic report: %v", res.err)}
	}
	return title, fmt.Sprintf("%s● SAVED%s", colNeonGreen, ansiReset), []string{
		fmt.Sprintf(" %s✓ Complete diagnostic bundle saved successfully!%s", colNeonGreen, ansiReset),
		fmt.Sprintf(" File Location: %s%s%s", ansiBrightCyan, res.path, ansiReset),
		fmt.Sprintf(" File Size:     %d bytes", res.size),
		fmt.Sprintf(" Quick command: cat \"%s\"", res.path),
	}
}
