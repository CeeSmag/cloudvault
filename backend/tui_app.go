package main

// The interactive dashboard application: one UI loop that renders ~4 fps,
// handles keys and never blocks on I/O. Actions that need a normal terminal
// (text prompts, sudo, journalctl -f, the [99] uninstall flow) suspend the
// TUI, run unchanged in cooked mode, then resume with a full redraw.

import (
	"bufio"
	"context"
	"fmt"
	"io"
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
)

type modalKind int

const (
	modalNone modalKind = iota
	modalDoctor
	modalErrors
	modalExport
)

type exportResult struct {
	done bool
	path string
	size int
	err  error
}

const (
	frameInterval  = 250 * time.Millisecond // ~4 fps
	cmdWait        = 350 * time.Millisecond // wait for a 2nd digit after "1" / "9"
	flashDuration  = 2500 * time.Millisecond
	invalidOptHint = "Enter [1-14], [d], [r], [o], [99], or [q]."
)

// dashCommands are the numbers the "[1-14] select" command line accepts.
var dashCommands = map[string]bool{
	"1": true, "2": true, "3": true, "4": true, "5": true, "6": true, "7": true,
	"8": true, "9": true, "10": true, "11": true, "12": true, "13": true, "14": true, "99": true,
}

type dashApp struct {
	cfg  *Config
	data *dashData
	now  func() time.Time

	view        viewKind
	modal       modalKind
	modalScroll int
	export      exportResult
	exportCh    chan exportResult

	cmd         string
	cmdDeadline time.Time
	flash       string
	flashUntil  time.Time
	spin        int

	quit bool

	// runAction executes a line-oriented flow with the TUI suspended.
	// Tests replace it to record which action a key triggered.
	runAction func(name string, fn func(*bufio.Reader))

	in        *inputReader
	parser    keyParser
	escAt     time.Time
	needClear bool
	lastFrame string
	inChild   atomic.Bool // a foreground child (journalctl -f) owns Ctrl+C
}

func newDashApp(cfg *Config) *dashApp {
	a := &dashApp{
		cfg:      cfg,
		data:     newDashData(cfg),
		now:      time.Now,
		exportCh: make(chan exportResult, 1),
	}
	a.runAction = a.suspendAndRun
	return a
}

// runInteractiveDashboard runs the btop-grade live interactive dashboard.
func runInteractiveDashboard(cfg *Config) {
	newDashApp(cfg).run()
}

func (a *dashApp) run() {
	restoreLog := redirectLogging()
	defer restoreLog()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	a.data.Start(ctx)
	a.data.WaitReady(1500 * time.Millisecond)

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
		case <-winch:
			a.needClear = true
			dirty = true
		case <-a.data.updated:
			dirty = true
		case res := <-a.exportCh:
			a.export = res
			dirty = true
		case <-tick.C:
			if a.onTick(a.now()) {
				dirty = true
			}
		}
	}

	restoreTerminal()
	fmt.Println("\nExiting CloudVault dashboard.")
}

// onTick resolves timeouts: a lone Esc after escapeTimeout and a pending
// "1"/"9" command after cmdWait. It reports whether anything changed.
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
	return changed
}

// draw renders the current view at the current terminal size and writes it
// in a single synchronized update (skipped when nothing changed).
func (a *dashApp) draw() {
	cols, rows := getTerminalSize()
	frame := composeFrame(a.render(cols, rows), a.needClear || a.lastFrame == "")
	if frame == a.lastFrame && !a.needClear {
		return
	}
	a.needClear = false
	a.lastFrame = frame
	writeAll(os.Stdout, frame)
}

// render builds the complete frame: exactly rows lines of exactly cols columns.
func (a *dashApp) render(cols, rows int) []string {
	if cols <= 0 || rows <= 0 {
		return nil
	}
	var lines []string
	switch a.view {
	case viewDebug:
		lines = a.renderDebugCenter(cols, rows)
	case viewLogs:
		lines = a.renderLogStream(cols, rows)
	case viewStreams:
		lines = a.renderStreams(cols, rows)
	default:
		lines = a.renderDashboard(cols, rows)
	}
	if a.modal != modalNone && cols >= minCols && rows >= minRows {
		lines = Overlay(lines, a.renderModal(cols, rows), cols)
	}
	return normalizeFrame(lines, cols, rows)
}

// normalizeFrame guarantees exactly rows lines of exactly cols columns.
func normalizeFrame(lines []string, cols, rows int) []string {
	out := make([]string, rows)
	for i := range out {
		if i < len(lines) {
			out[i] = FitWidth(lines[i], cols)
		} else {
			out[i] = strings.Repeat(" ", cols)
		}
	}
	return out
}

// ---------------------------------------------------------------------------
// Keys
// ---------------------------------------------------------------------------

func (a *dashApp) handleKey(ev keyEvent) {
	if ev.kind == keyEOF {
		a.quit = true
		return
	}
	if ev.kind == keyCtrlQ {
		a.stopAndQuit()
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
	switch ev.kind {
	case keyEnter:
		if a.cmd != "" {
			a.submitCommand()
		} // Enter alone just refreshes
	case keyBackspace:
		if a.cmd != "" {
			a.cmd = a.cmd[:len(a.cmd)-1]
			a.cmdDeadline = time.Time{}
			if a.cmd != "" {
				a.evalCommand()
			}
		}
	case keyEsc:
		a.cmd, a.cmdDeadline, a.flash = "", time.Time{}, ""
	case keyRune:
		if ev.r >= '0' && ev.r <= '9' {
			a.cmd += string(ev.r)
			a.evalCommand()
			return
		}
		a.cmd, a.cmdDeadline = "", time.Time{}
		a.dispatch(strings.ToLower(string(ev.r)))
	}
}

// evalCommand runs the typed number as soon as it is unambiguous; "1" and
// "9" wait briefly for a second digit (10-13, 99) — Enter submits at once.
func (a *dashApp) evalCommand() {
	extendable := false
	for c := range dashCommands {
		if c != a.cmd && strings.HasPrefix(c, a.cmd) {
			extendable = true
			break
		}
	}
	switch {
	case extendable && dashCommands[a.cmd]:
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
	if c != "" {
		a.dispatch(c)
	}
}

func (a *dashApp) setFlash(msg string) {
	a.flash = msg
	a.flashUntil = a.now().Add(flashDuration)
}

// stopService stops the CloudVault service and reports whether it is down,
// and stopTray closes the tray icon (variables so tests never touch real ones).
var (
	stopService = handleStopCloudVault
	stopTray    = stopTrayProcesses
)

// confirmStopAndQuit warns what Ctrl+Q does and returns true only on "y"/"yes".
func confirmStopAndQuit(out io.Writer, reader *bufio.Reader) bool {
	fmt.Fprintf(out, "\n%s╭───────────────────────────────────────────────────────────────╮%s\n", colRed, ansiReset)
	fmt.Fprintf(out, "%s│              Stop CloudVault and Exit (Ctrl+Q)                │%s\n", ansiBold+colRed, ansiReset)
	fmt.Fprintf(out, "%s╰───────────────────────────────────────────────────────────────╯%s\n\n", colRed, ansiReset)
	fmt.Fprintf(out, "%sWarning:%s this STOPS the CloudVault service, not just the dashboard.\n", ansiBold+colYellow, ansiReset)
	fmt.Fprintln(out, "  • The web app stops answering on every device.")
	fmt.Fprintln(out, "  • VaultDrive drives and WebDAV clients disconnect; uploads in progress fail.")
	fmt.Fprintln(out, "  • Remote access over Tailscale stops.")
	fmt.Fprintln(out, "  • The tray icon closes too.")
	fmt.Fprintln(out, "Your files are not affected, and startup at boot is NOT changed.")
	fmt.Fprintln(out, "The next time you open the dashboard, the service and the tray start again.")
	fmt.Fprintln(out, "\nTo leave the dashboard and keep CloudVault running, press [q] instead.")
	fmt.Fprint(out, "\nStop the service and exit? [y/N]: ")
	answer, _ := reader.ReadString('\n')
	a := strings.ToLower(strings.TrimSpace(answer))
	return a == "y" || a == "yes"
}

// stopAndQuit is Ctrl+Q: after a warning and confirmation, stop the
// CloudVault service and leave the dashboard. If the service could not be
// stopped the dashboard still exits, saying so. Declining returns to the
// dashboard with nothing changed.
func (a *dashApp) stopAndQuit() {
	cfg := a.cfg
	confirmed := false
	a.runAction("stop-and-quit", func(r *bufio.Reader) {
		if !confirmStopAndQuit(os.Stdout, r) {
			fmt.Printf("%sCancelled. CloudVault keeps running.%s\n", colYellow, ansiReset)
			time.Sleep(1 * time.Second)
			return
		}
		confirmed = true
		// The next launch starts the service and the tray again.
		if err := os.WriteFile(resumeMarkerPath(), []byte(time.Now().Format(time.RFC3339)+"\n"), 0600); err != nil {
			fmt.Printf("%sWarning: could not remember to restart CloudVault on the next launch: %v%s\n", colYellow, err, ansiReset)
		}
		stopTray()
		stopped := stopService(cfg)
		if stopped {
			fmt.Printf("%sCloudVault is stopped. Exiting the dashboard.%s\n", ansiBrightGreen, ansiReset)
		} else {
			fmt.Printf("%sThe service may still be running (see above). Exiting the dashboard anyway.%s\n", colYellow, ansiReset)
			fmt.Println("Check it with:  systemctl status cloudvault")
		}
	})
	a.quit = confirmed
}

// dispatch maps a key / command to the same action as the original dashboard.
func (a *dashApp) dispatch(key string) {
	cfg := a.cfg
	switch key {
	case "13", "o", "open":
		a.runAction("open", func(*bufio.Reader) { handleOpenWebApp(cfg) })
	case "1", "start", "s", "start cloudvault":
		a.runAction("start", func(*bufio.Reader) { handleStartCloudVault(cfg) })
	case "2", "stop", "x", "stop cloudvault", "halt":
		a.runAction("stop", func(*bufio.Reader) { handleStopCloudVault(cfg) })
	case "3":
		a.runAction("password", func(r *bufio.Reader) { actionSetPassword(cfg, r) })
	case "4", "t", "tailscale":
		a.runAction("tailscale", func(r *bufio.Reader) { handleTailscaleConfiguration(cfg, r) })
	case "5":
		a.runAction("storage", func(r *bufio.Reader) { actionSetStorageDir(cfg, r) })
	case "6", "d", "debug", "doctor":
		a.setView(viewDebug)
	case "7":
		a.runAction("port", func(r *bufio.Reader) { actionPortConfiguration(cfg, r) })
	case "8":
		a.runAction("startup", func(*bufio.Reader) { toggleStartupService(cfg) })
	case "9":
		a.runAction("tailscale-embedded", func(*bufio.Reader) { actionToggleEmbeddedTailscale(cfg) })
	case "10":
		a.runAction("max-upload", func(r *bufio.Reader) { actionSetMaxUpload(cfg, r) })
	case "11":
		a.runAction("trash-ttl", func(r *bufio.Reader) { actionSetTrashTTL(cfg, r) })
	case "12":
		a.runAction("tailscale-https", func(*bufio.Reader) { actionToggleTailscaleHTTPS(cfg) })
	case "14", "drive", "webdav":
		a.runAction("drive-access", func(r *bufio.Reader) { actionDriveAccess(cfg, r) })
	case "m", "monitor":
		a.needClear = true
		a.data.Refresh()
	case "r", "restart":
		a.runAction("restart", func(*bufio.Reader) { actionRestartService() })
	case "l", "logs":
		a.runAction("journal", func(*bufio.Reader) {
			a.inChild.Store(true)
			defer a.inChild.Store(false)
			actionFollowJournal()
		})
	case "99", "uninstall", "remove":
		a.runAction("uninstall", func(r *bufio.Reader) { handleFullUninstall(cfg, r) })
	case "q", "exit":
		a.quit = true
	default:
		a.setFlash(fmt.Sprintf("Invalid option: %s. %s", key, invalidOptHint))
	}
}

// suspendAndRun hands the terminal to a line-oriented flow and resumes the
// TUI afterwards. The stdin reader is stopped first so the flow owns stdin.
func (a *dashApp) suspendAndRun(_ string, fn func(*bufio.Reader)) {
	a.in.Stop()
	tuiSuspend()

	fn(bufio.NewReader(os.Stdin))

	_ = setTerminalRaw(true)
	writeAll(os.Stdout, seqHideCursor+seqWrapOff)
	a.parser = keyParser{}
	a.in = startInputReader(os.Stdin)
	a.needClear = true
	a.data.setConfig(a.cfg)
	a.data.Refresh()
}

func (a *dashApp) setView(v viewKind) {
	a.view = v
	a.modal = modalNone
	a.cmd, a.cmdDeadline = "", time.Time{}
	a.data.wantDiag.Store(v != viewDash)
	a.data.wantLogs.Store(v == viewLogs)
	if v != viewDash {
		kick(a.data.kickDiag)
	}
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
		a.openModal(modalDoctor)
	case '2':
		a.setView(viewLogs)
	case '3':
		a.openModal(modalErrors)
	case '4':
		a.setView(viewStreams)
	case '5':
		newVal := !IsVerboseDebug()
		SetVerboseDebug(newVal)
		a.cfg.Debug = newVal
		cfgCopy := *a.cfg
		a.data.setConfig(a.cfg)
		go func() {
			defer tuiPanicGuard()
			if err := saveConfig(&cfgCopy); err != nil {
				LogWarn("CONFIG", "Could not save the debug setting: %v", err)
			}
			syncDebugWithRunningServer(newVal)
			kick(a.data.kickDiag)
		}()
	case '6':
		a.export = exportResult{}
		a.openModal(modalExport)
		cfgCopy := *a.cfg
		go func() {
			defer tuiPanicGuard()
			a.exportCh <- exportDiagnosticReport(&cfgCopy)
		}()
	}
}

func (a *dashApp) openModal(m modalKind) {
	a.modal = m
	a.modalScroll = 0
	kick(a.data.kickDiag)
}

func (a *dashApp) handleModalKey(ev keyEvent) {
	switch ev.kind {
	case keyUp:
		a.modalScroll = max(a.modalScroll-1, 0)
	case keyDown:
		a.modalScroll++
	case keyPgUp:
		a.modalScroll = max(a.modalScroll-10, 0)
	case keyPgDn:
		a.modalScroll += 10
	default:
		if isBackKey(ev, true) {
			a.modal = modalNone
		}
	}
}

// exportDiagnosticReport writes the full diagnostic report to the home dir.
func exportDiagnosticReport(cfg *Config) exportResult {
	reportText := GenerateDiagnosticReport(cfg)
	filename := fmt.Sprintf("cloudvault-diagnostics-%s.txt", time.Now().Format("20060102-150405"))
	outPath := filepath.Join(getUserHome(), filename)
	err := os.WriteFile(outPath, []byte(reportText), 0644)
	return exportResult{done: true, path: outPath, size: len(reportText), err: err}
}

// ---------------------------------------------------------------------------
// Line-oriented actions (run with the TUI suspended; text unchanged)
// ---------------------------------------------------------------------------

func actionSetPassword(cfg *Config, reader *bufio.Reader) {
	fmt.Printf("\n%s[3] Set Master Access Password%s\n", ansiBrightCyan, ansiReset)
	fmt.Print("Enter new master password (leave blank to keep current): ")
	pass, _ := reader.ReadString('\n')
	pass = strings.TrimSpace(pass)
	if pass != "" {
		cfg.MasterPassword = pass
		if saveConfigReported(cfg) {
			fmt.Printf("%s✓ Password updated successfully!%s\n", ansiBrightGreen, ansiReset)
		}
	}
	time.Sleep(1 * time.Second)
}

func actionSetStorageDir(cfg *Config, reader *bufio.Reader) {
	fmt.Printf("\n%s[5] Configure Root Storage Directory%s\n", ansiBrightCyan, ansiReset)
	fmt.Printf("Current: %s\n", cfg.StorageDir)
	fmt.Print("Enter new storage path (leave blank to keep current): ")
	dir, _ := reader.ReadString('\n')
	dir = strings.TrimSpace(dir)
	if dir != "" {
		absDir := resolveStorageDir(dir)
		_ = os.MkdirAll(absDir, 0755)
		cfg.StorageDir = absDir
		cfg.TrashDir = filepath.Join(absDir, ".trash")
		_ = os.MkdirAll(cfg.TrashDir, 0755)
		if saveConfigReported(cfg) {
			fmt.Printf("%s✓ Storage directory updated to %s%s\n", ansiBrightGreen, absDir, ansiReset)
		}
	}
	time.Sleep(1 * time.Second)
}

// actionPortConfiguration is dashboard option [7]: the listen address and
// whether the ufw firewall lets other devices reach the port.
func actionPortConfiguration(cfg *Config, reader *bufio.Reader) {
	for {
		port := listenPort(cfg.ListenAddr)
		st := readFirewall(port)
		fmt.Print("\033[H\033[2J")
		fmt.Printf("\n%s[7] Port Configuration%s\n\n", ansiBrightCyan, ansiReset)
		reach := fmt.Sprintf("%sreachable from the local network%s", colNeonGreen, ansiReset)
		if !listensOnNetwork(cfg.ListenAddr) {
			reach = fmt.Sprintf("%sthis computer only%s", colYellow, ansiReset)
		}
		fmt.Printf("  Listen address:  %s%s%s  (%s)\n", colWhite, cfg.ListenAddr, ansiReset, reach)
		fmt.Printf("  Firewall (ufw):  %s\n", firewallSummary(st, port))
		if st.ReadErr != nil {
			fmt.Printf("                   %scould not read all ufw rules: %v%s\n", colYellow, st.ReadErr, ansiReset)
		}
		for _, u := range lanWebURLs(cfg.ListenAddr) {
			fmt.Printf("  Open from home:  %s%s%s (plain HTTP)\n", colCyan, u, ansiReset)
		}

		toggle := "Allow"
		if st.Installed && st.Enabled && len(st.Allowed) > 0 {
			toggle = "Block"
		}
		fmt.Printf("\n  %s[1]%s Change listen address\n", colCyan, ansiReset)
		if st.Installed {
			fmt.Printf("  %s[2]%s Toggle allow port %s in the firewall: %s it (needs sudo)\n", colCyan, ansiReset, port, strings.ToLower(toggle))
		}
		fmt.Printf("  %s[b]%s Back\n", colCyan, ansiReset)
		fmt.Print("\nSelect an option: ")
		choice, err := reader.ReadString('\n')
		if err != nil && choice == "" {
			return
		}
		switch strings.ToLower(strings.TrimSpace(choice)) {
		case "1":
			actionSetListenAddr(cfg, reader)
		case "2":
			if st.Installed {
				actionToggleFirewallPort(cfg, reader, st, port)
			}
		case "b", "q", "":
			return
		}
	}
}

func actionSetListenAddr(cfg *Config, reader *bufio.Reader) {
	fmt.Printf("\n%sChange listen address%s\n", ansiBrightCyan, ansiReset)
	fmt.Printf("Current Local Listen Address: %s\n", cfg.ListenAddr)
	fmt.Println("  0.0.0.0:8080   = reachable from your local network (the default)")
	fmt.Println("  127.0.0.1:8080 = only from this computer")
	fmt.Print("Enter new listen address/port [default: " + defaultListenAddr + "]: ")
	port, _ := reader.ReadString('\n')
	port = strings.TrimSpace(port)
	if port != "" {
		old := cfg.ListenAddr
		cfg.ListenAddr = port
		if saveConfigReported(cfg) {
			fmt.Printf("%s✓ Listen address updated to %s%s\n", ansiBrightGreen, port, ansiReset)
			fmt.Println("Restart the service with [r] to use it.")
			if op, np := listenPort(old), listenPort(port); op != np && op != "" && np != "" {
				fmt.Printf("The port changed (%s → %s): firewall rules for %s do not cover %s; use [2] here to allow the new port.\n", op, np, op, np)
			}
		}
	}
	time.Sleep(2 * time.Second)
}

// actionToggleFirewallPort allows the port from the home network, or blocks
// it by removing every ufw rule that allows it (after a confirmation that
// lists them).
func actionToggleFirewallPort(cfg *Config, reader *bufio.Reader, st fwState, port string) {
	if st.Enabled && len(st.Allowed) > 0 {
		fmt.Printf("\n%sBlock port %s?%s Other devices on your network will no longer reach CloudVault\n", ansiBold+colYellow, port, ansiReset)
		fmt.Println("(Tailscale keeps working). These firewall rules will be removed:")
		for _, r := range st.Allowed {
			src := r.Source
			if r.anywhere() {
				src = "anywhere"
			}
			note := ""
			if r.Comment != "" {
				note = "  # " + r.Comment
			}
			fmt.Printf("  • allow %s/%s from %s%s\n", port, r.Proto, src, note)
		}
		fmt.Print("Type 'y' to block, anything else cancels: ")
		ans, _ := reader.ReadString('\n')
		if a := strings.ToLower(strings.TrimSpace(ans)); a != "y" && a != "yes" {
			fmt.Printf("%sCancelled. Nothing was changed.%s\n", colYellow, ansiReset)
			time.Sleep(1500 * time.Millisecond)
			return
		}
		removed, err := firewallBlockPort(port)
		for _, r := range removed {
			fmt.Printf("  removed: %s\n", r)
		}
		if err != nil {
			fmt.Printf("%s✗ %v%s\n", ansiBrightRed, err, ansiReset)
		} else {
			fmt.Printf("%s✓ Port %s is blocked in the firewall.%s\n", ansiBrightGreen, port, ansiReset)
		}
		pauseForEnter(reader)
		return
	}

	subnets, err := firewallAllowPort(port)
	if err != nil {
		fmt.Printf("%s✗ %v%s\n", ansiBrightRed, err, ansiReset)
		pauseForEnter(reader)
		return
	}
	fmt.Printf("%s✓ Port %s allowed from your home network: %s%s\n", ansiBrightGreen, port, strings.Join(subnets, ", "), ansiReset)
	if !st.Enabled {
		fmt.Println("Note: ufw is turned off, so the rule applies once it is turned on (sudo ufw enable).")
	}
	if !listensOnNetwork(cfg.ListenAddr) {
		fmt.Printf("%sNote: CloudVault listens on %s (this computer only). Use [1] to set 0.0.0.0:%s and restart it.%s\n", colYellow, cfg.ListenAddr, port, ansiReset)
	}
	pauseForEnter(reader)
}

func actionToggleEmbeddedTailscale(cfg *Config) {
	fmt.Printf("\n%s[9] Toggle Embedded Tailscale Mode%s\n", ansiBrightCyan, ansiReset)
	cfg.TailscaleEnabled = !cfg.TailscaleEnabled
	if saveConfigReported(cfg) {
		_, err := syncTailscaleWithRunningServer(cfg, false)
		state := colRed + "Disabled" + ansiReset
		if cfg.TailscaleEnabled {
			state = colNeonGreen + "Enabled" + ansiReset
		}
		fmt.Printf("Embedded Tailscale status updated to: %s\n", state)
		reportApplied(err)
	}
	time.Sleep(1500 * time.Millisecond)
}

func actionSetMaxUpload(cfg *Config, reader *bufio.Reader) {
	fmt.Printf("\n%s[10] Set Max Upload File Limit & Chunk Size%s\n", ansiBrightCyan, ansiReset)
	fmt.Printf("Current: %d MB\n", cfg.MaxUploadMB)
	fmt.Print("Enter max upload limit in MB: ")
	val, _ := reader.ReadString('\n')
	val = strings.TrimSpace(val)
	if mb, err := strconv.ParseInt(val, 10, 64); err == nil && mb > 0 {
		cfg.MaxUploadMB = mb
		if saveConfigReported(cfg) {
			fmt.Printf("%s✓ Max upload limit updated to %d MB%s\n", ansiBrightGreen, mb, ansiReset)
		}
	}
	time.Sleep(1 * time.Second)
}

func actionSetTrashTTL(cfg *Config, reader *bufio.Reader) {
	fmt.Printf("\n%s[11] Trash Bin Auto-Pruning Retention TTL%s\n", ansiBrightCyan, ansiReset)
	fmt.Printf("Current: %d Days\n", cfg.TrashTTLDays)
	fmt.Print("Enter retention days: ")
	val, _ := reader.ReadString('\n')
	val = strings.TrimSpace(val)
	if days, err := strconv.Atoi(val); err == nil && days > 0 {
		cfg.TrashTTLDays = days
		if saveConfigReported(cfg) {
			fmt.Printf("%s✓ Trash retention TTL updated to %d Days%s\n", ansiBrightGreen, days, ansiReset)
		}
	}
	time.Sleep(1 * time.Second)
}

func actionToggleTailscaleHTTPS(cfg *Config) {
	fmt.Printf("\n%s[12] Toggle Tailscale HTTPS Mode%s\n", ansiBrightCyan, ansiReset)
	cfg.TailscaleHTTPS = !cfg.TailscaleHTTPS
	if saveConfigReported(cfg) {
		_, err := syncTailscaleWithRunningServer(cfg, false)
		state := colNeonGreen + "Auto Let's Encrypt (port 443)" + ansiReset
		if !cfg.TailscaleHTTPS {
			state = colYellow + "HTTP Only (port 80)" + ansiReset
		}
		fmt.Printf("Tailscale HTTPS mode updated to: %s\n", state)
		reportApplied(err)
	}
	time.Sleep(1500 * time.Millisecond)
}

func actionRestartService() {
	fmt.Println("\nRestarting cloudvault service...")
	cmd := exec.Command("sudo", "systemctl", "restart", "cloudvault")
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Stdin = os.Stdin
	_ = cmd.Run()
	time.Sleep(2 * time.Second)
}

func actionFollowJournal() {
	cmd := exec.Command("journalctl", "-u", "cloudvault", "-f")
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Stdin = os.Stdin
	_ = cmd.Run()
}
