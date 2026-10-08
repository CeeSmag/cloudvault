package main

// Pop-ups drawn over the live view (VaultDrive's modal framework): a one-line
// editor (secrets masked), a confirm box, a typed-word confirmation, a notice,
// a picker, the Tailscale QR/web-link login and the Ctrl+Q stop question.
// Keys go to the open pop-up first; Esc always cancels without changes.

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

// editField is a one-line editor. Without submit, Enter saves the value with
// SetConfig(key); a blank value keeps the current setting.
type editField struct {
	key, title, help string
	current          string // shown under the help (never for secrets)
	secret           bool
	input, err       string
	submit           func(a *dashApp, value string)
	onCancel         func(*dashApp) // runs when Esc closes the editor
}

// confirmBox runs action on Enter (or y).
type confirmBox struct {
	title  string
	lines  []string
	accept string
	action func(*dashApp)
}

// typedBox runs action when word is typed exactly. With onEmpty set, Enter on
// an empty field runs onEmpty instead (a safe default such as "keep").
type typedBox struct {
	title   string
	lines   []string
	word    string
	prompt  string
	input   string
	err     string
	action  func(*dashApp)
	onEmpty func(*dashApp)
}

// noticeBox shows a message until Enter or Esc.
type noticeBox struct {
	title string
	lines []string
}

type pickOption struct {
	label, detail string
	run           func(*dashApp)
}

type pickerBox struct {
	title, intro string
	options      []pickOption
	cursor       int
}

// loginState follows one Tailscale login on the server.
type loginState struct {
	force     bool
	started   time.Time
	requested bool      // the service accepted the login request
	sawOut    bool      // seen not logged in since then (a re-login replaces a running node)
	doneAt    time.Time // logged in; the pop-up closes shortly after
	note      string
}

func (a *dashApp) closeModal() {
	a.modal = modalNone
	a.edit, a.confirm, a.typed, a.notice, a.picker, a.login = nil, nil, nil, nil, nil, nil
}

func (a *dashApp) openEdit(f *editField) {
	a.closeModal()
	a.edit = f
	a.modal = modalEdit
}

func (a *dashApp) askConfirm(c *confirmBox) {
	a.closeModal()
	a.confirm = c
	a.modal = modalConfirm
}

func (a *dashApp) askTyped(t *typedBox) {
	a.closeModal()
	a.typed = t
	a.modal = modalTyped
}

func (a *dashApp) showNotice(title string, lines ...string) {
	a.closeModal()
	a.notice = &noticeBox{title: title, lines: lines}
	a.modal = modalNotice
}

func (a *dashApp) openPicker(p *pickerBox) {
	a.closeModal()
	a.picker = p
	a.modal = modalPicker
}

// ---------------------------------------------------------------------------
// Keys
// ---------------------------------------------------------------------------

func (a *dashApp) handleModalKey(ev keyEvent) {
	switch a.modal {
	case modalDoctor, modalErrors, modalExport:
		a.infoKey(ev)
	case modalEdit:
		a.editKey(ev)
	case modalConfirm:
		cb := a.confirm
		if ev.kind == keyEnter || ev.is('y', 'Y') {
			a.closeModal()
			if cb != nil && cb.action != nil {
				cb.action(a)
			}
		} else if ev.kind == keyEsc || ev.is('n', 'N', 'q', 'Q') {
			a.closeModal()
		}
	case modalTyped:
		a.typedKey(ev)
	case modalNotice:
		if ev.kind == keyEnter || ev.kind == keyEsc || ev.is('q', 'Q') {
			a.closeModal()
		}
	case modalPicker:
		a.pickerKey(ev)
	case modalLogin:
		a.loginKey(ev)
	case modalStop:
		a.stopKey(ev)
	default:
		a.closeModal()
	}
}

func (a *dashApp) infoKey(ev keyEvent) {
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

// typeInto edits a text field: printable runes are added, Backspace deletes.
func typeInto(s *string, ev keyEvent, limit int) bool {
	switch {
	case ev.kind == keyBackspace:
		if *s != "" {
			_, size := utf8.DecodeLastRuneInString(*s)
			*s = (*s)[:len(*s)-size]
		}
		return true
	case ev.printable():
		if utf8.RuneCountInString(*s) < limit {
			*s += string(ev.r)
		}
		return true
	}
	return false
}

func (a *dashApp) editKey(ev keyEvent) {
	f := a.edit
	if f == nil {
		a.closeModal()
		return
	}
	switch ev.kind {
	case keyEsc:
		a.closeModal()
		if f.onCancel != nil {
			f.onCancel(a)
		}
		return
	case keyEnter:
		value := f.input
		if f.submit != nil {
			f.submit(a, value)
			return
		}
		if strings.TrimSpace(value) == "" {
			a.closeModal() // blank keeps the current setting
			return
		}
		a.async(func() (string, error) { return a.b.SetConfig(f.key, value) }, func(a *dashApp, msg string, err error) {
			if err != nil && a.edit == f {
				f.err = err.Error()
				return
			}
			if a.edit == f {
				a.closeModal()
			}
			a.flashResult(msg, err)
		})
		return
	}
	if typeInto(&f.input, ev, 200) {
		f.err = ""
	}
}

func (a *dashApp) typedKey(ev keyEvent) {
	t := a.typed
	if t == nil {
		a.closeModal()
		return
	}
	switch ev.kind {
	case keyEsc:
		a.closeModal()
		return
	case keyEnter:
		in := strings.TrimSpace(t.input)
		switch {
		case in == "" && t.onEmpty != nil:
			a.closeModal()
			t.onEmpty(a)
		case in == t.word:
			a.closeModal()
			t.action(a)
		default:
			t.err = fmt.Sprintf("Type the word %s exactly, or press Esc to cancel.", t.word)
			t.input = ""
		}
		return
	}
	if typeInto(&t.input, ev, 40) {
		t.err = ""
	}
}

func (a *dashApp) pickerKey(ev keyEvent) {
	p := a.picker
	if p == nil || len(p.options) == 0 {
		a.closeModal()
		return
	}
	switch {
	case ev.kind == keyEsc || ev.is('q', 'Q'):
		a.closeModal()
	case ev.kind == keyUp:
		p.cursor = max(p.cursor-1, 0)
	case ev.kind == keyDown:
		p.cursor = min(p.cursor+1, len(p.options)-1)
	case ev.kind == keyEnter:
		run := p.options[p.cursor].run
		a.closeModal()
		run(a)
	case ev.kind == keyRune && ev.r >= '1' && ev.r <= '9' && int(ev.r-'1') < len(p.options):
		run := p.options[ev.r-'1'].run
		a.closeModal()
		run(a)
	}
}

// ---------------------------------------------------------------------------
// Ctrl+Q
// ---------------------------------------------------------------------------

func stopLines() []string {
	return []string{
		colYellow + "Warning:" + ansiReset + " this STOPS the CloudVault service, not just the dashboard.",
		"• The web app stops answering on every device.",
		"• VaultDrive drives and WebDAV clients disconnect; uploads in progress fail.",
		"• Remote access over Tailscale stops.",
		"• The tray icon closes too.",
		"",
		"Your files are not affected, and startup at boot is NOT changed. The next time you open the dashboard, the service and the tray start again.",
		"",
		colMuted + "To leave the dashboard and keep CloudVault running, press q instead." + ansiReset,
	}
}

func (a *dashApp) stopKey(ev keyEvent) {
	switch {
	case ev.kind == keyEnter || ev.is('y', 'Y'):
		a.closeModal()
		a.privileged(actStopForExit, "", "Stopping CloudVault…", func(a *dashApp, msg string, err error) {
			if err != nil {
				a.exitMsg = "The service may still be running: " + err.Error() + "\nExiting the dashboard anyway. Check it with: systemctl status cloudvault"
			} else {
				a.exitMsg = "CloudVault is stopped. Exiting the dashboard."
			}
			a.quit = true
		})
	case ev.kind == keyEsc || ev.is('n', 'N', 'q', 'Q'):
		a.closeModal()
		a.showFlash("Cancelled. CloudVault keeps running.", false, flashDuration)
	}
}

// ---------------------------------------------------------------------------
// [99] Full Uninstall
// ---------------------------------------------------------------------------

func (a *dashApp) openUninstall() {
	storage := a.displayPath(a.cfg.StorageDir)
	a.askTyped(&typedBox{
		title: "Full Uninstall",
		lines: []string{
			colRed + "This completely removes CloudVault and Tailscale and reverts the system changes:" + ansiReset,
			"• stops and removes the CloudVault service (cloudvault.service)",
			"• resets Tailscale HTTPS serve and disconnects the mesh",
			"• stops and disables the Tailscale system daemon and uninstalls its package (pacman)",
			"• removes the cloudvault command links (/usr/local/bin, ~/.local/bin) and the installed copy",
			"• deletes the settings (~/.config/couldvault-config.json) and the Tailscale identity",
			"",
			"Storage directory: " + storage + " (you choose next whether to keep it)",
		},
		word:   "uninstall",
		prompt: "Type " + colRed + "uninstall" + ansiReset + " and press Enter to confirm:",
		action: func(a *dashApp) {
			finish := func(deleteFiles bool) func(*dashApp) {
				return func(a *dashApp) {
					a.deleteStorage = deleteFiles
					a.exit = exitUninstall
					a.quit = true
				}
			}
			a.askTyped(&typedBox{
				title: "Keep your files?",
				lines: []string{
					"Storage directory: " + colCyan + a.cfg.StorageDir + ansiReset,
					"",
					"Press " + colNeonGreen + "Enter" + ansiReset + " to KEEP all your files (recommended).",
					colRed + "To permanently delete the storage directory and ALL files in it, type delete-storage. This cannot be undone." + ansiReset,
				},
				word:    "delete-storage",
				prompt:  "Enter keeps the files; delete-storage deletes them:",
				action:  finish(true),
				onEmpty: finish(false),
			})
		},
	})
}

// ---------------------------------------------------------------------------
// Reset All Settings and the new master password
// ---------------------------------------------------------------------------

func (a *dashApp) openResetAll() {
	a.askTyped(&typedBox{
		title: "Reset All Settings",
		lines: []string{
			"This deletes:",
			"• the config file " + a.displayPath(a.b.Snapshot().ConfigFile) + ": master password, app passwords, port, storage path setting, upload and trash limits, Tailscale settings",
			"• this server's Tailscale identity",
			"",
			colNeonGreen + "NOT touched:" + ansiReset + " your stored files (" + a.displayPath(a.cfg.StorageDir) + "), the trash, and the installed program and service.",
			"",
			"Afterwards you set a new master password; the service serves nothing until then.",
		},
		word:   "reset",
		prompt: "Type " + colRed + "reset" + ansiReset + " and press Enter to confirm:",
		action: func(a *dashApp) {
			a.showFlash("Resetting all settings…", false, resultDuration)
			a.async(func() (string, error) { return a.b.Do(actResetAll, "") }, func(a *dashApp, msg string, err error) {
				if err != nil {
					a.flashResult("", err)
					return
				}
				a.flashResult(msg, nil)
				a.askNewPassword(true)
			})
		},
	})
}

// askNewPassword asks for a master password twice and saves it. After a
// reset, it then offers to restart the locked service.
func (a *dashApp) askNewPassword(afterReset bool) {
	cancelled := func(a *dashApp) {
		if afterReset {
			a.showFlash("✗ No master password is set: the service will not start until you set one with [3].", true, resultDuration)
		}
	}
	first := &editField{title: "New Master Password", secret: true,
		help: fmt.Sprintf("Choose the password for the web app (at least %d characters).", minMasterPasswordLen)}
	first.submit = func(a *dashApp, v string) {
		if len([]rune(strings.TrimSpace(v))) < minMasterPasswordLen {
			first.err = fmt.Sprintf("Use at least %d characters.", minMasterPasswordLen)
			first.input = ""
			return
		}
		second := &editField{title: "Repeat the Password", secret: true, help: "Type the same password again."}
		second.submit = func(a *dashApp, v2 string) {
			if v2 != v {
				second.err = "The passwords do not match. Try again, or press Esc to cancel."
				second.input = ""
				return
			}
			a.async(func() (string, error) { return a.b.SetConfig(setPassword, v) }, func(a *dashApp, msg string, err error) {
				if err != nil {
					if a.edit == second {
						second.err = err.Error()
					} else {
						a.flashResult("", err)
					}
					return
				}
				a.closeModal()
				if !afterReset {
					a.flashResult(msg, nil)
					return
				}
				a.askConfirm(&confirmBox{
					title:  "Restart CloudVault?",
					accept: "Restart now",
					lines: []string{
						colNeonGreen + "✓ Master password saved." + ansiReset,
						"",
						"The running service stays locked until it restarts with the new settings.",
						colMuted + "Esc: restart later with r." + ansiReset,
					},
					action: func(a *dashApp) { a.privileged(actRestart, "", "Restarting CloudVault…", nil) },
				})
			})
		}
		second.onCancel = cancelled
		a.openEdit(second)
	}
	first.onCancel = cancelled
	a.openEdit(first)
}

// ---------------------------------------------------------------------------
// Tailscale login (QR code / web link)
// ---------------------------------------------------------------------------

// beginLogin starts a login, first warning when the server is already
// logged in (a re-login replaces the current identity).
func (a *dashApp) beginLogin() {
	s := a.b.Snapshot()
	if s.TSSErr != "" {
		a.showFlash("✗ "+s.TSSErr, true, resultDuration)
		return
	}
	if !s.TSS.loggedIn() {
		a.startLogin(false)
		return
	}
	a.askOverwrite(s.TSS, func(a *dashApp) { a.startLogin(true) })
}

// askOverwrite shows the overwrite warning and runs then on a typed "yes".
func (a *dashApp) askOverwrite(st tsServiceStatus, then func(*dashApp)) {
	account := st.LoginName
	if account == "" {
		account = "an unknown account"
	}
	if st.Tailnet != "" {
		account += " (" + st.Tailnet + ")"
	}
	a.askTyped(&typedBox{
		title: "Already logged in",
		lines: []string{
			"CloudVault is already logged in to Tailscale as " + colWhite + account + ansiReset + ".",
			"Logging in again " + colRed + "OVERWRITES" + ansiReset + " the existing login: this server's Tailscale identity is deleted and a new device is registered. VaultDrive clients lose the connection until the new login completes.",
			"If the old device is not removed in the Tailscale admin console, the new one may be named " + tailscaleHostnamePrefix + "-1 (VaultDrive finds servers named " + tailscaleHostnamePrefix + "*, and two online ones make it ask the user).",
		},
		word:   "yes",
		prompt: "Type " + colRed + "yes" + ansiReset + " to continue, Esc cancels:",
		action: then,
	})
}

func (a *dashApp) startLogin(force bool) {
	a.closeModal()
	l := &loginState{force: force, started: a.now()}
	a.login = l
	a.modal = modalLogin
	arg := ""
	if force {
		arg = "force"
	}
	a.async(func() (string, error) { return a.b.Do(actTSLogin, arg) }, func(a *dashApp, _ string, err error) {
		if a.login != l {
			return
		}
		if err != nil {
			a.closeModal()
			a.flashResult("", fmt.Errorf("could not start the login: %w", err))
			return
		}
		l.requested = true
	})
}

// trackLogin advances the login pop-up from the latest snapshot.
func (a *dashApp) trackLogin(now time.Time) bool {
	l := a.login
	if a.modal != modalLogin || l == nil {
		return false
	}
	st := a.b.Snapshot().TSS
	changed := false
	if l.requested && !st.loggedIn() && !l.sawOut {
		l.sawOut, changed = true, true
	}
	if l.sawOut && st.loggedIn() && l.doneAt.IsZero() {
		l.doneAt, changed = now, true
	}
	if !l.doneAt.IsZero() && now.Sub(l.doneAt) >= 2*time.Second {
		a.closeModal()
		a.showFlash("✓ Logged in to Tailscale as "+loginWho(st)+".", false, resultDuration)
		changed = true
	}
	return changed
}

func loginWho(st tsServiceStatus) string {
	who := st.LoginName
	if who == "" {
		who = "your account"
	}
	if st.Tailnet != "" {
		who += " (" + st.Tailnet + ")"
	}
	return who
}

func (a *dashApp) loginKey(ev keyEvent) {
	l := a.login
	if l == nil {
		a.closeModal()
		return
	}
	st := a.b.Snapshot().TSS
	switch {
	case ev.kind == keyEsc || ev.is('q', 'Q'):
		done := !l.doneAt.IsZero()
		a.closeModal()
		if !done {
			a.background(actTSLoginStop, "", "Cancelling the login…")
		}
	case ev.is('r', 'R'):
		if l.doneAt.IsZero() {
			l.note = "Requested a new link."
			a.async(func() (string, error) { return a.b.Do(actTSLogin, "") }, func(a *dashApp, _ string, err error) {
				if err != nil && a.login == l {
					l.note = "Could not get a new link: " + err.Error()
				}
			})
		}
	case ev.is('o', 'O'):
		url := st.AuthURL
		if url == "" || !a.b.CanOpenBrowser() {
			return
		}
		a.async(func() (string, error) {
			if err := a.b.OpenURL(url); err != nil {
				return "", err
			}
			_, _ = a.b.Do(actTSOpenedLink, "")
			return "", nil
		}, func(a *dashApp, _ string, err error) {
			if a.login != l {
				return
			}
			if err != nil {
				l.note = "Could not open a browser: " + err.Error()
			} else {
				l.note = "Opened the link in the browser."
			}
		})
	}
}

// ---------------------------------------------------------------------------
// Drawing
// ---------------------------------------------------------------------------

// modalWidth is the pop-up width for a terminal of cols columns.
func modalWidth(cols, want int) int {
	w := min(want, cols-4)
	if w < 30 {
		w = cols
	}
	return w
}

func keyCap(k string) string { return ansiReverse + colBrightCyan + " " + k + " " + ansiReset }

// wrapLines word-wraps every line to width (blank lines stay blank).
func wrapLines(lines []string, width int) []string {
	var out []string
	for _, l := range lines {
		if l == "" {
			out = append(out, "")
			continue
		}
		out = append(out, wrapANSI(l, width)...)
	}
	return out
}

// inputField draws the editor line (bullets for secrets) with a cursor; the
// end of long input stays visible.
func inputField(text string, secret bool, iw int) string {
	if secret {
		text = strings.Repeat("•", utf8.RuneCountInString(text))
	}
	fieldW := max(iw-2, 8)
	for TextWidth(text) > fieldW-1 {
		_, size := utf8.DecodeRuneInString(text)
		text = text[size:]
	}
	return colBrightCyan + "› " + ansiReset + colWhite + FitWidth(text+ansiReverse+" "+ansiReset, fieldW) + ansiReset
}

func popup(title string, w int, body []string) []string {
	return Panel(title, "", "", w, len(body)+2, body)
}

// modalBox renders the open pop-up for a terminal of cols × rows.
func (a *dashApp) modalBox(cols, rows int) []string {
	switch a.modal {
	case modalDoctor, modalErrors, modalExport:
		return a.infoModalBox(cols, rows)
	case modalEdit:
		if f := a.edit; f != nil {
			w := modalWidth(cols, 66)
			iw := w - 4
			body := wrapLines([]string{f.help}, iw)
			if f.current != "" && !f.secret {
				body = append(body, wrapLines([]string{colMuted + "Current: " + ansiReset + f.current}, iw)...)
			}
			body = append(body, "", inputField(f.input, f.secret, iw))
			if f.err != "" {
				body = append(body, wrapLines([]string{colRed + f.err + ansiReset}, iw)...)
			} else {
				body = append(body, "")
			}
			return popup(f.title, w, append(body, keyCap("Enter")+" Save    "+keyCap("Esc")+" Cancel"))
		}
	case modalConfirm:
		if c := a.confirm; c != nil {
			w := modalWidth(cols, 66)
			body := wrapLines(c.lines, w-4)
			return popup(c.title, w, append(body, "", keyCap("Enter")+" "+c.accept+"    "+keyCap("Esc")+" Cancel"))
		}
	case modalTyped:
		if t := a.typed; t != nil {
			w := modalWidth(cols, 72)
			iw := w - 4
			body := wrapLines(t.lines, iw)
			body = append(body, "")
			body = append(body, wrapLines([]string{t.prompt}, iw)...)
			body = append(body, inputField(t.input, false, iw))
			if t.err != "" {
				body = append(body, wrapLines([]string{colRed + t.err + ansiReset}, iw)...)
			} else {
				body = append(body, "")
			}
			return popup(t.title, w, append(body, keyCap("Esc")+" Cancel"))
		}
	case modalNotice:
		if n := a.notice; n != nil {
			w := modalWidth(cols, 70)
			body := wrapLines(n.lines, w-4)
			return popup(n.title, w, append(body, "", keyCap("Enter")+" Close"))
		}
	case modalPicker:
		if p := a.picker; p != nil {
			return a.pickerModal(p, cols)
		}
	case modalLogin:
		if a.login != nil {
			return a.loginModal(cols, rows)
		}
	case modalStop:
		w := modalWidth(cols, 66)
		body := wrapLines(stopLines(), w-4)
		return popup("Stop CloudVault and Exit?", w, append(body, "", keyCap("Enter")+" Stop & exit    "+keyCap("Esc")+" Cancel"))
	}
	return nil
}

func (a *dashApp) pickerModal(p *pickerBox, cols int) []string {
	w := modalWidth(cols, 72)
	iw := w - 4
	var body []string
	if p.intro != "" {
		body = append(body, wrapLines([]string{p.intro}, iw)...)
		body = append(body, "")
	}
	for i, o := range p.options {
		marker := "  "
		if i == p.cursor {
			marker = colBrightCyan + "› " + ansiReset
		}
		num := " "
		if i < 9 {
			num = colBrightCyan + fmt.Sprint(i+1) + ansiReset
		}
		line := fmt.Sprintf("%s%s  %s", marker, num, o.label)
		if i == p.cursor {
			line = ansiBold + line
		}
		body = append(body, line)
		if o.detail != "" {
			body = append(body, "     "+colMuted+o.detail+ansiReset)
		}
	}
	body = append(body, "", keyCap("↑↓")+" Move  "+keyCap("Enter")+" Choose  "+keyCap("Esc")+" Cancel")
	return popup(p.title, w, body)
}

func (a *dashApp) loginModal(cols, rows int) []string {
	l := a.login
	s := a.b.Snapshot()
	st := s.TSS
	title := "Tailscale Login"
	if l.force {
		title += " · replaces the current login"
	}
	var qr []string
	if st.AuthURL != "" && l.doneAt.IsZero() {
		qr, _ = renderQR(st.AuthURL)
	}
	want := 70
	if len(qr) > 0 {
		want = max(want, TextWidth(qr[0])+4)
	}
	w := modalWidth(cols, want)
	iw := w - 4

	var body []string
	switch {
	case !l.doneAt.IsZero():
		body = append(body, colNeonGreen+"✓ Logged in as "+loginWho(st)+ansiReset)
		if st.IP != "" {
			body = append(body, colMuted+"IP "+st.IP+" · "+st.ServeURL+ansiReset)
		}
	case s.TSSErr != "":
		body = append(body, wrapLines([]string{colYellow + "Checking the service… (" + s.TSSErr + ")" + ansiReset}, iw)...)
	case st.LoginError != "" && !st.LoginActive:
		body = append(body, wrapLines([]string{colRed + "✗ " + st.LoginError + ansiReset, "", "Press r to try again."}, iw)...)
	case st.BackendState == tsStateNeedsMachineAuth:
		body = append(body, wrapLines([]string{colOrange + "◐ Logged in; waiting for an admin to approve this device in the Tailscale admin console." + ansiReset}, iw)...)
	case st.AuthURL != "":
		if !qrFits(qr, iw+2, rows, 12) {
			body = append(body, colYellow+"Enlarge the window to see the QR code, or open this link on any device:"+ansiReset)
		} else {
			pad := (iw - TextWidth(qr[0])) / 2
			for _, q := range qr {
				body = append(body, strings.Repeat(" ", pad)+q)
			}
			body = append(body, "")
		}
		body = append(body, wrapLines([]string{colCyan + st.AuthURL + ansiReset, "",
			"Scan with your phone (Tailscale app or camera) or open the link, then approve this server."}, iw)...)
	default:
		frame := loginSpinner[a.spin%len(loginSpinner)]
		secs := int(a.now().Sub(l.started).Seconds())
		body = append(body, fmt.Sprintf("%s%s Getting a login link from Tailscale… %ds%s", colYellow, frame, max(secs, 0), ansiReset),
			colMuted+"This usually takes 5–10 seconds."+ansiReset)
	}
	if l.note != "" {
		body = append(body, "", colMuted+l.note+ansiReset)
	}
	body = append(body, "")
	keys := keyCap("Esc") + " Close"
	if l.doneAt.IsZero() {
		keys = keyCap("Esc") + " Cancel  " + keyCap("r") + " New link"
		if a.b.CanOpenBrowser() {
			keys += "  " + keyCap("o") + " Open in browser"
		}
	}
	return popup(title, w, append(body, keys))
}

var loginSpinner = []string{"◐", "◓", "◑", "◒"}

// displayPath shortens the home folder to ~.
func (a *dashApp) displayPath(p string) string {
	if home := a.b.Snapshot().Home; home != "" && home != "/" && strings.HasPrefix(p, home) {
		return "~" + strings.TrimPrefix(p, home)
	}
	return p
}
