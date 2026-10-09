package main

// The interactive dashboard, on the same engine as VaultDrive's pkg/tui: one
// UI loop renders ~4 fps onto a Canvas and handles keys; the dashboard never
// blocks on I/O. Every action runs in the background against the dashBackend
// and reports back in the footer, and every question is a pop-up drawn over
// the live view. Only a sudo password prompt and following the journal live
// (l) hand the terminal over (suspend); [99] Full Uninstall closes the
// dashboard and runs in the normal terminal after its typed confirmation.

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
)

type viewKind int

const (
	viewDash viewKind = iota
	viewDebug
	viewLogs
	viewStreams
	viewTailscale // [6] Remote Access (Tailscale)
	viewPort      // [5] Local Network Access
	viewDrive     // [7] Drive App Passwords
)

type modalKind int

const (
	modalNone modalKind = iota
	// Scrolling information pop-ups of the Diagnostic Center.
	modalDoctor
	modalErrors
	modalExport
	// Questions and forms.
	modalEdit    // one line of text (secrets masked)
	modalConfirm // Enter accepts, Esc cancels
	modalTyped   // type a word (reset, uninstall, yes) to confirm
	modalNotice  // a message to read; Enter or Esc closes
	modalPicker  // choose from a list
	modalLogin   // Tailscale QR code / web link login
	modalStop    // Ctrl+Q
)

type exportResult struct {
	done bool
	path string
	size int
	err  error
}

// exitKind tells runInteractiveDashboard what to do after the loop.
type exitKind int

const (
	exitNormal exitKind = iota
	exitUninstall
)

const (
	frameInterval  = 250 * time.Millisecond // ~4 fps
	cmdWait        = 350 * time.Millisecond // wait for a 2nd digit after "1" / "9"
	flashDuration  = 2500 * time.Millisecond
	resultDuration = 6 * time.Second // results of actions stay a little longer
	invalidOptHint = "Enter [1-7] setup, [8-14] actions, [99], or [q]."
)

// dashCommands are the numbers the "[1-14] select" command line accepts.
var dashCommands = map[string]bool{
	"1": true, "2": true, "3": true, "4": true, "5": true, "6": true, "7": true,
	"8": true, "9": true, "10": true, "11": true, "12": true, "13": true, "14": true, "99": true,
}

type dashApp struct {
	b   dashBackend
	cfg *Config // copy of b.Config(), refreshed every frame
	now func() time.Time

	view        viewKind
	modal       modalKind
	modalScroll int
	export      exportResult

	edit    *editField
	confirm *confirmBox
	typed   *typedBox
	notice  *noticeBox
	picker  *pickerBox
	login   *loginState

	cmd         string
	cmdDeadline time.Time
	flash       string
	flashBad    bool
	flashUntil  time.Time
	spin        int

	quit          bool
	exit          exitKind
	exitMsg       string // printed after the terminal is restored
	deleteStorage bool   // [99]: the user also asked to delete the stored files

	// posts carries results of background work back to the UI loop.
	posts chan func(*dashApp)
	// suspend hands the terminal to fn (sudo password, journalctl -f) and
	// resumes the dashboard afterwards. Tests record instead.
	suspend func(name string, fn func())

	in        *inputReader
	parser    keyParser
	escAt     time.Time
	needClear bool
	lastFrame string
	inChild   atomic.Bool // a foreground child (journalctl -f) owns Ctrl+C
}

func newDashApp(b dashBackend) *dashApp {
	a := &dashApp{
		b:     b,
		now:   time.Now,
		posts: make(chan func(*dashApp), 64),
	}
	a.suspend = a.suspendTerminal
	a.syncConfig()
	return a
}

func (a *dashApp) syncConfig() {
	c := a.b.Config()
	a.cfg = &c
}

// runInteractiveDashboard runs the btop-grade live interactive dashboard.
func runInteractiveDashboard(cfg *Config) {
	restoreSudo := useNonInteractiveSudo()
	a := newDashApp(newRealBackend(cfg))
	a.run()
	restoreSudo()
	if a.exitMsg != "" {
		fmt.Println(a.exitMsg)
	}
	if a.exit == exitUninstall {
		c := a.b.Config()
		runFullUninstall(&c, a.deleteStorage)
	}
}

func (a *dashApp) run() {
	restoreLog := redirectLogging()
	defer restoreLog()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a.b.Start(ctx)
	waitReady(a.b, 1500*time.Millisecond)

	tuiEnter()
	setTUIRestore(restoreTerminal)
	defer func() {
		setTUIRestore(nil)
		restoreTerminal()
	}()
	defer tuiPanicGuard()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer signal.Stop(sigCh)
	go func() {
		for sig := range sigCh {
			if sig == os.Interrupt && a.inChild.Load() {
				continue // Ctrl+C belongs to the foreground child (journalctl -f)
			}
			restoreTerminal()
			os.Exit(0)
		}
	}()
	winch := make(chan os.Signal, 1)
	signal.Notify(winch, syscall.SIGWINCH)
	defer signal.Stop(winch)

	a.in = startInputReader(os.Stdin)
	defer func() { a.in.Stop() }()

	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	lastDraw := time.Time{}
	dirty := true

	for !a.quit {
		now := a.now()
		if dirty || now.Sub(lastDraw) >= frameInterval {
			if now.Sub(lastDraw) >= frameInterval {
				a.spin++
			}
			a.draw()
			lastDraw = now
			dirty = false
		}
		select {
		case chunk := <-a.in.ch:
			if chunk == nil { // stdin closed
				a.quit = true
				break
			}
			for _, ev := range a.parser.feed(chunk) {
				a.handleKey(ev)
			}
			if a.parser.hasPending() {
				a.escAt = a.now().Add(escapeTimeout)
			}
			dirty = true
		case f := <-a.posts:
			f(a)
			dirty = true
		case <-winch:
			a.needClear = true
			dirty = true
		case <-a.b.Updated():
			dirty = true
		case <-tick.C:
			if a.onTick(a.now()) {
				dirty = true
			}
		}
	}

	restoreTerminal()
	if a.exitMsg == "" && a.exit == exitNormal {
		a.exitMsg = "\nExiting CloudVault dashboard."
	}
}

func waitReady(b dashBackend, timeout time.Duration) {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) && !b.Snapshot().Ready {
		time.Sleep(20 * time.Millisecond)
	}
}

// onTick resolves timeouts: a lone Esc after escapeTimeout, a pending
// "1"/"9" command after cmdWait and the login pop-up closing itself after a
// successful login. It reports whether anything changed.
func (a *dashApp) onTick(now time.Time) bool {
	changed := false
	if a.parser.hasPending() && now.After(a.escAt) {
		for _, ev := range a.parser.flush() {
			a.handleKey(ev)
		}
		changed = true
	}
	if a.cmd != "" && !a.cmdDeadline.IsZero() && now.After(a.cmdDeadline) {
		a.submitCommand()
		changed = true
	}
	if a.trackLogin(now) {
		changed = true
	}
	return changed
}

// draw renders the current view at the current terminal size and writes it
// in a single synchronized update (skipped when nothing changed).
func (a *dashApp) draw() {
	cols, rows := getTerminalSize()
	frame := a.render(cols, rows).String()
	if !a.needClear && frame == a.lastFrame {
		return
	}
	out := frame
	if a.needClear || a.lastFrame == "" {
		out = seqSyncBegin + ansiReset + seqClear + seqSyncEnd + frame
	}
	a.needClear = false
	a.lastFrame = frame
	writeAll(os.Stdout, out)
}

// render builds the frame: the live view, and the active pop-up on top.
func (a *dashApp) render(cols, rows int) *Canvas {
	a.syncConfig()
	c := NewCanvas(cols, rows)
	if cols <= 0 || rows <= 0 {
		return c
	}
	var lines []string
	switch a.view {
	case viewDebug:
		lines = a.renderDebugCenter(cols, rows)
	case viewLogs:
		lines = a.renderLogStream(cols, rows)
	case viewStreams:
		lines = a.renderStreams(cols, rows)
	case viewTailscale, viewPort, viewDrive:
		lines = a.renderSubView(cols, rows)
	default:
		lines = a.renderDashboard(cols, rows)
	}
	c.PutBlock(0, lines)
	if a.modal != modalNone && cols >= minCols && rows >= minRows {
		if box := a.modalBox(cols, rows); len(box) > 0 {
			c.OverlayCentered(box)
		}
	}
	return c
}

// ---------------------------------------------------------------------------
// Keys
// ---------------------------------------------------------------------------

// handleKey routes one key: Ctrl+Q everywhere, then the open pop-up, then
// the active view.
func (a *dashApp) handleKey(ev keyEvent) {
	if ev.kind == keyEOF {
		a.quit = true
		return
	}
	if ev.kind == keyCtrlQ {
		if a.modal != modalStop {
			a.closeModal()
			a.cmd, a.cmdDeadline = "", time.Time{}
			a.modal = modalStop
		}
		return
	}
	if a.modal != modalNone {
		a.handleModalKey(ev)
		return
	}
	switch a.view {
	case viewDebug:
		a.handleDebugKey(ev)
	case viewLogs, viewStreams:
		if isBackKey(ev, true) {
			a.setView(viewDebug)
		}
	case viewTailscale, viewPort, viewDrive:
		a.handleSubViewKey(ev)
	default:
		a.handleDashKey(ev)
	}
}

// isBackKey reports q / b / Esc (and Enter / Space when allowEnter).
func isBackKey(ev keyEvent, allowEnter bool) bool {
	switch ev.kind {
	case keyEsc:
		return true
	case keyEnter:
		return allowEnter
	case keyRune:
		switch ev.r {
		case 'q', 'Q', 'b', 'B':
			return true
		case ' ':
			return allowEnter
		}
	}
	return false
}

func (a *dashApp) handleDashKey(ev keyEvent) {
	if a.commandLineKey(ev) {
		return
	}
	if ev.kind == keyRune {
		a.cmd, a.cmdDeadline = "", time.Time{}
		a.dispatch(strings.ToLower(string(ev.r)))
	}
}

// commandLineKey handles the number prompt (digits, Backspace, Esc, Enter)
// and reports whether it used the key.
func (a *dashApp) commandLineKey(ev keyEvent) bool {
	switch ev.kind {
	case keyEnter:
		if a.cmd != "" {
			a.submitCommand()
		} // Enter alone just refreshes
		return true
	case keyBackspace:
		if a.cmd != "" {
			a.cmd = a.cmd[:len(a.cmd)-1]
			a.cmdDeadline = time.Time{}
			if a.cmd != "" {
				a.evalCommand()
			}
		}
		return true
	case keyEsc:
		if a.cmd != "" || a.view == viewDash {
			a.cmd, a.cmdDeadline, a.flash = "", time.Time{}, ""
			return true
		}
		return false
	case keyRune:
		if ev.r >= '0' && ev.r <= '9' {
			a.cmd += string(ev.r)
			a.evalCommand()
			return true
		}
	}
	return false
}

// commands are the numbers valid on the current view.
func (a *dashApp) commands() map[string]bool {
	switch a.view {
	case viewTailscale:
		return numberSet(1, 6)
	case viewPort, viewDrive:
		return numberSet(1, 2)
	}
	return dashCommands
}

func numberSet(lo, hi int) map[string]bool {
	m := map[string]bool{}
	for i := lo; i <= hi; i++ {
		m[fmt.Sprint(i)] = true
	}
	return m
}

// evalCommand runs the typed number as soon as it is unambiguous; "1" and
// "9" wait briefly for a second digit (10-14, 99) — Enter submits at once.
func (a *dashApp) evalCommand() {
	cmds := a.commands()
	extendable := false
	for c := range cmds {
		if c != a.cmd && strings.HasPrefix(c, a.cmd) {
			extendable = true
			break
		}
	}
	switch {
	case extendable && cmds[a.cmd]:
		a.cmdDeadline = a.now().Add(cmdWait)
	case extendable:
		a.cmdDeadline = time.Time{}
	default:
		a.submitCommand()
	}
}

func (a *dashApp) submitCommand() {
	c := a.cmd
	a.cmd, a.cmdDeadline = "", time.Time{}
	if c == "" {
		return
	}
	if a.view == viewDash {
		a.dispatch(c)
	} else {
		a.dispatchSubView(c)
	}
}

func (a *dashApp) setFlash(msg string) { a.showFlash(msg, true, flashDuration) }

func (a *dashApp) showFlash(msg string, bad bool, d time.Duration) {
	a.flash, a.flashBad, a.flashUntil = msg, bad, a.now().Add(d)
}

// flashResult shows the outcome of a background action.
func (a *dashApp) flashResult(msg string, err error) {
	switch {
	case err != nil:
		a.showFlash("✗ "+err.Error(), true, resultDuration)
	case msg != "":
		a.showFlash("✓ "+msg, false, resultDuration)
	}
}

// dispatch maps a key / command on the main view to its action: [1]-[7]
// are the First-Time Setup steps, [8]-[14] and [99] the Quick Actions.
func (a *dashApp) dispatch(key string) {
	switch key {
	// First-Time Setup, in order.
	case "1":
		a.openEdit(&editField{key: setPassword, title: "Set Master Password", secret: true,
			help: "The password for the web app (any length, not empty). The running server uses it after a restart (r)."})
	case "2":
		a.openEdit(&editField{key: setStorage, title: "Choose Storage Folder", current: a.cfg.StorageDir,
			help: "Folder where CloudVault keeps the files, e.g. ~/VaultStorage. Existing files are not moved."})
	case "3", "s", "start":
		if s := a.b.Snapshot(); s.CVOnline {
			a.showFlash("The server is already running. [9] restarts it, [10] stops it.", false, flashDuration)
			return
		}
		a.privileged(actStart, "", "Starting CloudVault…", nil)
	case "4":
		a.privileged(actStartup, "", "Changing start at boot…", nil)
	case "5":
		a.setView(viewPort)
	case "6", "t", "tailscale":
		a.setView(viewTailscale)
	case "7", "drive", "webdav":
		a.setView(viewDrive)

	// Quick Actions & Settings.
	case "8", "o", "open":
		a.background(actOpenWeb, "", "Opening the web app…")
	case "9", "r", "restart":
		a.privileged(actRestart, "", "Restarting CloudVault…", nil)
	case "10", "x", "stop":
		a.privileged(actStop, "", "Stopping CloudVault…", nil)
	case "11":
		help := "Largest file that can be uploaded, in megabytes. 0 = unlimited: uploads then use the free disk space"
		if a.cfg.DiskReserveMB > 0 {
			help += ", minus " + describeMB(a.cfg.DiskReserveMB) + " kept free for the system"
		}
		f := &editField{key: setMaxUpload, title: "Max Upload Size (MB)", current: fmt.Sprint(a.cfg.MaxUploadMB),
			help: help + ". Saving restarts the server so the new limit applies."}
		f.submit = func(a *dashApp, value string) { a.saveMaxUpload(f, value) }
		a.openEdit(f)
	case "12":
		a.openEdit(&editField{key: setTrashTTL, title: "Keep Deleted Files (days)", current: fmt.Sprint(a.cfg.TrashTTLDays),
			help: "Deleted files stay in the trash this many days, then they are removed for good."})
	case "13", "d", "debug", "doctor":
		a.setView(viewDebug)
	case "14", "reset":
		a.openResetAll()
	case "99", "uninstall", "remove":
		a.openUninstall()

	case "m", "monitor":
		a.needClear = true
		a.b.Refresh()
	case "l", "logs":
		a.suspend("journal", func() {
			a.inChild.Store(true)
			defer a.inChild.Store(false)
			a.b.FollowJournal()
		})
	case "q", "exit":
		a.quit = true
	default:
		a.setFlash(fmt.Sprintf("Invalid option: %s. %s", key, invalidOptHint))
	}
}

// ---------------------------------------------------------------------------
// Running work in the background
// ---------------------------------------------------------------------------

// post hands f to the UI loop (results of background work).
func (a *dashApp) post(f func(*dashApp)) { a.posts <- f }

// async runs fn off the UI loop and passes its result to done on the loop.
func (a *dashApp) async(fn func() (string, error), done func(*dashApp, string, error)) {
	go func() {
		defer tuiPanicGuard()
		msg, err := fn()
		a.post(func(a *dashApp) { done(a, msg, err) })
	}()
}

// background runs a backend action and flashes its result.
func (a *dashApp) background(action, arg, pending string) {
	if pending != "" {
		a.showFlash(pending, false, resultDuration)
	}
	a.async(func() (string, error) { return a.b.Do(action, arg) }, func(a *dashApp, msg string, err error) {
		a.flashResult(msg, err)
	})
}

// privileged runs an action that needs sudo: when sudo would ask for a
// password the dashboard is suspended for that prompt only; the action
// itself runs in the background. done may be nil (flash the result).
func (a *dashApp) privileged(action, arg, pending string, done func(*dashApp, string, error)) {
	if a.b.NeedsSudo(action) && !a.b.SudoReady() {
		var err error
		a.suspend("sudo", func() { err = a.b.SudoAuth() })
		if err != nil {
			a.showFlash("✗ Administrator rights (sudo) were not granted; nothing was changed.", true, resultDuration)
			return
		}
	}
	if done == nil {
		done = func(a *dashApp, msg string, err error) { a.flashResult(msg, err) }
	}
	a.showFlash(pending, false, resultDuration)
	a.async(func() (string, error) { return a.b.Do(action, arg) }, done)
}

// saveMaxUpload saves the upload size limit and restarts the server with it.
// The server reads the limit once at startup, so saving alone would leave it
// accepting the old size. A value that did not change restarts nothing, and a
// server that is not running picks the new limit up when it starts.
func (a *dashApp) saveMaxUpload(f *editField, value string) {
	value = strings.TrimSpace(value)
	mb, perr := strconv.ParseInt(value, 10, 64)
	if value == "" || (perr == nil && mb == a.cfg.MaxUploadMB) {
		a.closeModal() // blank or unchanged: nothing to save
		return
	}
	a.async(func() (string, error) { return a.b.SetConfig(setMaxUpload, value) }, func(a *dashApp, msg string, err error) {
		if err != nil {
			if a.edit == f {
				f.err = err.Error()
			}
			return
		}
		if a.edit == f {
			a.closeModal()
		}
		if s := a.b.Snapshot(); !s.CVOnline && !s.Sys.Active {
			a.flashResult(msg+" It applies when the server starts.", nil)
			return
		}
		a.privileged(actRestart, "", "Limit saved. Restarting the server…", func(a *dashApp, _ string, rerr error) {
			if rerr != nil {
				a.showFlash("✗ "+msg+" The server still uses the old limit, restart it with (r): "+rerr.Error(), true, resultDuration)
				return
			}
			a.flashResult(msg+" The server restarted with it.", nil)
		})
	})
}

// suspendTerminal hands the terminal to fn and resumes the TUI afterwards.
// The stdin reader is stopped first so fn owns stdin.
func (a *dashApp) suspendTerminal(_ string, fn func()) {
	a.in.Stop()
	tuiSuspend()

	fn()

	_ = setTerminalRaw(true)
	writeAll(os.Stdout, seqHideCursor+seqWrapOff)
	a.parser = keyParser{}
	a.in = startInputReader(os.Stdin)
	a.needClear = true
	a.b.Refresh()
}

func (a *dashApp) setView(v viewKind) {
	a.view = v
	a.closeModal()
	a.cmd, a.cmdDeadline = "", time.Time{}
	a.b.WantDiag(v == viewDebug || v == viewLogs || v == viewStreams, v == viewLogs)
	a.needClear = true
}

// ---------------------------------------------------------------------------
// Diagnostic Center keys
// ---------------------------------------------------------------------------

func (a *dashApp) handleDebugKey(ev keyEvent) {
	if isBackKey(ev, false) {
		a.setView(viewDash)
		return
	}
	if ev.kind != keyRune {
		return
	}
	switch ev.r {
	case '1':
		a.openInfo(modalDoctor)
	case '2':
		a.setView(viewLogs)
	case '3':
		a.openInfo(modalErrors)
	case '4':
		a.setView(viewStreams)
	case '5':
		a.background(actDebug, "", "")
	case '6':
		a.export = exportResult{}
		a.openInfo(modalExport)
		go func() {
			defer tuiPanicGuard()
			res := a.b.ExportReport()
			a.post(func(a *dashApp) { a.export = res })
		}()
	}
}

func (a *dashApp) openInfo(m modalKind) {
	a.modal = m
	a.modalScroll = 0
	a.b.Refresh()
}

// exportDiagnosticReport writes the full diagnostic report to the home dir.
func exportDiagnosticReport(cfg *Config) exportResult {
	reportText := GenerateDiagnosticReport(cfg)
	filename := fmt.Sprintf("cloudvault-diagnostics-%s.txt", time.Now().Format("20060102-150405"))
	outPath := filepath.Join(getUserHome(), filename)
	err := os.WriteFile(outPath, []byte(reportText), 0644)
	return exportResult{done: true, path: outPath, size: len(reportText), err: err}
}

func actionFollowJournal() {
	cmd := exec.Command("journalctl", "-u", "cloudvault", "-f")
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Stdin = os.Stdin
	_ = cmd.Run()
}
