package main

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

var frameSizes = [][2]int{{1, 1}, {39, 9}, {40, 10}, {60, 16}, {75, 24}, {80, 24}, {99, 30}, {100, 24}, {120, 30}, {160, 50}, {250, 80}}

// Every view and every pop-up, at every size, fills exactly cols×rows and
// every pop-up stays inside the frame (port of VaultDrive's
// TestFrameFitsEveryTerminalSize).
func TestFrameFitsEveryTerminalSize(t *testing.T) {
	for _, populated := range []bool{false, true} {
		a, fb := newTestApp(t, populated)
		long := strings.Repeat("very long text 漢字 📦 ", 20)
		setups := []struct {
			name  string
			setup func()
		}{
			{"dashboard", func() { a.setView(viewDash) }},
			{"cmdline", func() { a.cmd = "1" }},
			{"flash", func() { a.cmd = ""; a.showFlash(long, true, time.Hour) }},
			{"debug", func() { a.setView(viewDebug) }},
			{"doctor", func() { a.openInfo(modalDoctor) }},
			{"errors", func() { a.openInfo(modalErrors) }},
			{"export-pending", func() { a.export = exportResult{}; a.openInfo(modalExport) }},
			{"export-done", func() { a.export = exportResult{done: true, path: "/tmp/x.txt", size: 12} }},
			{"export-failed", func() { a.export = exportResult{done: true, err: fmt.Errorf("permission denied")} }},
			{"logs", func() { a.setView(viewLogs) }},
			{"streams", func() { a.setView(viewStreams) }},
			{"tailscale", func() { a.setView(viewTailscale) }},
			{"tailscale-down", func() { fb.setSnap(func(s *dashSnapshot) { s.TSSErr = errServiceDown.Error() }) }},
			{"port", func() { fb.setSnap(func(s *dashSnapshot) { s.TSSErr = "" }); a.setView(viewPort) }},
			{"drive", func() { a.setView(viewDrive) }},
			{"edit", func() {
				a.openEdit(&editField{key: setStorage, title: "Storage Directory", help: long, current: long, input: strings.Repeat("x", 300)})
			}},
			{"edit-secret-error", func() {
				a.openEdit(&editField{key: setPassword, title: "Master Password", secret: true, input: "secret", err: long})
			}},
			{"confirm", func() {
				a.askConfirm(&confirmBox{title: "Reset?", accept: "Reset", lines: []string{long, "", "x"}, action: func(*dashApp) {}})
			}},
			{"uninstall", func() { a.openUninstall(); a.typed.input = "uninst" }},
			{"uninstall-error", func() { a.typed.err = long }},
			{"reset-all", func() { a.openResetAll() }},
			{"overwrite", func() { a.askOverwrite(fb.Snapshot().TSS, func(*dashApp) {}) }},
			{"notice", func() { a.showNotice("App password for \"x\"", long, "", "abcd-efgh") }},
			{"picker", func() { a.setView(viewDrive); a.dispatchSubView("2") }},
			{"login-waiting", func() {
				fb.setSnap(func(s *dashSnapshot) { s.TSS = tsServiceStatus{BackendState: tsStateNeedsLogin, LoginActive: true} })
				a.startLogin(false)
			}},
			{"login-qr", func() {
				fb.setSnap(func(s *dashSnapshot) {
					s.TSS.AuthURL = "https://login.tailscale.com/a/0123456789abcdef"
				})
			}},
			{"login-machine-auth", func() { fb.setSnap(func(s *dashSnapshot) { s.TSS.BackendState = tsStateNeedsMachineAuth }) }},
			{"login-error", func() {
				fb.setSnap(func(s *dashSnapshot) { s.TSS = tsServiceStatus{LoginError: long} })
			}},
			{"login-service-down", func() { fb.setSnap(func(s *dashSnapshot) { s.TSSErr = long }) }},
			{"login-done", func() {
				fb.setSnap(func(s *dashSnapshot) {
					s.TSSErr = ""
					s.TSS = tsServiceStatus{BackendState: tsStateRunning, LoginName: "user@example.com", Tailnet: "example.ts.net", IP: "192.0.2.10"}
				})
				a.login.doneAt = a.now()
			}},
			{"stop", func() { a.closeModal(); a.modal = modalStop }},
		}
		for _, st := range setups {
			st.setup()
			for _, sz := range frameSizes {
				cols, rows := sz[0], sz[1]
				assertCanvas(t, fmt.Sprintf("%s(populated=%v)", st.name, populated), a.render(cols, rows), cols, rows)
			}
		}
		settle(a)
	}
}

func TestQRShownWhenItFits(t *testing.T) {
	a, fb := newTestApp(t, true)
	fb.setSnap(func(s *dashSnapshot) {
		s.TSS = tsServiceStatus{BackendState: tsStateNeedsLogin, AuthURL: "https://login.tailscale.com/a/0123456789abcdef"}
	})
	a.startLogin(false)
	big := strings.Join(frame(a, 160, 60), "\n")
	if !strings.Contains(big, "▀") || !strings.Contains(stripANSI(big), "https://login.tailscale.com/a/0123456789abcdef") {
		t.Fatal("a large terminal shows the QR code and the link")
	}
	if !strings.Contains(stripANSI(big), "Scan with your phone") {
		t.Fatal("instructions missing")
	}
	small := stripANSI(strings.Join(frame(a, 60, 20), "\n"))
	if !strings.Contains(small, "Enlarge the window to see the QR code") {
		t.Fatalf("a small terminal asks to enlarge:\n%s", small)
	}
	settle(a)
}

// ---------------------------------------------------------------------------
// Value editors
// ---------------------------------------------------------------------------

func TestEditorSavesAndEscCancels(t *testing.T) {
	a, fb := newTestApp(t, true)
	typeKeys(a, "1\n")
	typeKeys(a, "hunter22")
	if a.modal != modalEdit || a.edit.input != "hunter22" {
		t.Fatalf("editor: %v %+v", a.modal, a.edit)
	}
	screen := stripANSI(strings.Join(frame(a, 100, 30), "\n"))
	if strings.Contains(screen, "hunter22") || !strings.Contains(screen, "••••••••") {
		t.Fatal("the master password must be masked")
	}
	typeKeys(a, "\x1b")
	settle(a)
	if a.modal != modalNone || len(fb.mutating()) != 0 {
		t.Fatalf("Esc must cancel without changes: %v", fb.mutating())
	}

	// A new upload limit is saved and the server is restarted with it: it
	// reads the limit at startup.
	typeKeys(a, "11")
	typeKeys(a, "750\n")
	settle(a)
	if !fb.has("set:max_upload_mb=750") || !fb.has("do:restart") || a.modal != modalNone || !strings.HasPrefix(a.flash, "✓") {
		t.Fatalf("save: %v modal=%d flash=%q", fb.calls, a.modal, a.flash)
	}

	// The same limit again saves nothing and restarts nothing.
	fb.reset()
	typeKeys(a, "11")
	typeKeys(a, fmt.Sprint(fb.Config().MaxUploadMB)+"\n")
	settle(a)
	if a.modal != modalNone || len(fb.mutating()) != 0 {
		t.Fatalf("an unchanged limit must do nothing: %v", fb.mutating())
	}

	// With the server stopped there is nothing to restart.
	fb.reset()
	fb.setSnap(func(s *dashSnapshot) { s.CVOnline, s.Sys.Active = false, false })
	typeKeys(a, "11")
	typeKeys(a, "900\n")
	settle(a)
	if !fb.has("set:max_upload_mb=900") || fb.has("do:restart") || !strings.Contains(a.flash, "when the server starts") {
		t.Fatalf("stopped server: %v flash=%q", fb.mutating(), a.flash)
	}
	fb.setSnap(func(s *dashSnapshot) { s.CVOnline, s.Sys.Active = true, true })

	// A refused value keeps the editor open with the reason.
	fb.setErr[setTrashTTL] = fmt.Errorf("enter a whole number of days, e.g. 30")
	typeKeys(a, "12")
	typeKeys(a, "abc\n")
	settle(a)
	if a.modal != modalEdit || !strings.Contains(a.edit.err, "whole number") {
		t.Fatalf("error should stay in the editor: %d %+v", a.modal, a.edit)
	}
	typeKeys(a, "\x7f\x7f\x7f")
	if a.edit.input != "" || a.edit.err != "" {
		t.Fatal("backspace edits and clears the error")
	}
	typeKeys(a, "\n") // blank keeps the current value
	if a.modal != modalNone {
		t.Fatal("Enter on a blank field closes without saving")
	}
}

// ---------------------------------------------------------------------------
// Toggles and privileged actions
// ---------------------------------------------------------------------------

func TestToggleFlashesResult(t *testing.T) {
	a, fb := newTestApp(t, true)
	fb.doMsg[actTSEnabled] = "Tailscale disabled. Applied."
	a.setView(viewTailscale)
	typeKeys(a, "1")
	settle(a)
	if !fb.has("do:ts_enabled") || a.flash != "✓ Tailscale disabled. Applied." || a.flashBad {
		t.Fatalf("toggle: %v %q", fb.calls, a.flash)
	}
	fb.doErr[actTSHTTPS] = fmt.Errorf("could not save the settings: read-only")
	typeKeys(a, "5")
	settle(a)
	if !a.flashBad || !strings.Contains(a.flash, "read-only") {
		t.Fatalf("errors are reported: %q", a.flash)
	}
}

func TestSudoPromptOnlySuspendsWhenNeeded(t *testing.T) {
	a, fb := newTestApp(t, true)
	typeKeys(a, "r")
	settle(a)
	if fb.has("suspend:sudo") || !fb.has("do:restart") {
		t.Fatalf("cached sudo: no prompt, %v", fb.calls)
	}

	a, fb = newTestApp(t, true)
	fb.sudoOK = false
	typeKeys(a, "r")
	settle(a)
	if !fb.has("suspend:sudo") || !fb.has("sudo-auth") || !fb.has("do:restart") {
		t.Fatalf("sudo password prompt then action: %v", fb.calls)
	}

	a, fb = newTestApp(t, true)
	fb.sudoOK, fb.sudoErr = false, fmt.Errorf("3 incorrect password attempts")
	typeKeys(a, "10")
	settle(a)
	if fb.has("do:stop") || !a.flashBad {
		t.Fatalf("no sudo: nothing runs, %v %q", fb.calls, a.flash)
	}

	// Non-privileged actions never prompt.
	a, fb = newTestApp(t, true)
	fb.sudoOK = false
	typeKeys(a, "o")
	settle(a)
	if fb.has("suspend:sudo") || !fb.has("do:open_web") {
		t.Fatalf("open web app: %v", fb.calls)
	}
}

func TestJournalIsTheOnlyOtherSuspend(t *testing.T) {
	a, fb := newTestApp(t, true)
	typeKeys(a, "l")
	if !fb.has("suspend:journal") || !fb.has("journal") {
		t.Fatalf("l follows the journal: %v", fb.calls)
	}
}

// ---------------------------------------------------------------------------
// Ctrl+Q
// ---------------------------------------------------------------------------

func TestCtrlQAsksThenStopsAndExits(t *testing.T) {
	var p keyParser
	if evs := p.feed([]byte{0x11}); len(evs) != 1 || evs[0].kind != keyCtrlQ {
		t.Fatalf("Ctrl+Q parsed as %+v", evs)
	}
	setups := map[string]func(a *dashApp){
		"dashboard":    func(a *dashApp) {},
		"typing a cmd": func(a *dashApp) { a.cmd = "1" },
		"debug view":   func(a *dashApp) { a.setView(viewDebug) },
		"logs view":    func(a *dashApp) { a.setView(viewLogs) },
		"tailscale":    func(a *dashApp) { a.setView(viewTailscale) },
		"pop-up open":  func(a *dashApp) { a.setView(viewDebug); a.openInfo(modalDoctor) },
		"editor open":  func(a *dashApp) { typeKeys(a, "2") },
	}
	for name, setup := range setups {
		for _, answer := range []string{"y", "\n", "n", "\x1b", "q"} {
			a, fb := newTestApp(t, true)
			setup(a)
			typeKeys(a, "\x11")
			if a.modal != modalStop {
				t.Fatalf("%s: Ctrl+Q must ask first, modal %d", name, a.modal)
			}
			text := boxText(a)
			for _, want := range []string{"STOPS the CloudVault service", "VaultDrive", "startup at boot is NOT changed", "press q instead"} {
				if !strings.Contains(text, want) {
					t.Fatalf("%s: warning is missing %q", name, want)
				}
			}
			typeKeys(a, answer)
			settle(a)
			want := answer == "y" || answer == "\n"
			if a.quit != want || fb.has("do:stop_for_exit") != want {
				t.Errorf("%s, answer %q: quit %v, calls %v", name, answer, a.quit, fb.calls)
			}
			if !want && a.modal != modalNone {
				t.Errorf("%s, answer %q: the question stays open", name, answer)
			}
		}
	}
	// A failed stop still exits, saying so.
	a, fb := newTestApp(t, true)
	fb.doErr[actStopForExit] = fmt.Errorf("systemctl stop failed: x")
	typeKeys(a, "\x11y")
	settle(a)
	if !a.quit || !strings.Contains(a.exitMsg, "may still be running") {
		t.Fatalf("failed stop: quit %v msg %q", a.quit, a.exitMsg)
	}
	// Plain q only closes the dashboard.
	a, fb = newTestApp(t, true)
	typeKeys(a, "q")
	settle(a)
	if !a.quit || len(fb.mutating()) != 0 {
		t.Fatalf("q: quit %v calls %v", a.quit, fb.calls)
	}
}

// ---------------------------------------------------------------------------
// [99] Full Uninstall
// ---------------------------------------------------------------------------

func TestUninstallNeedsTypedWord(t *testing.T) {
	a, _ := newTestApp(t, true)
	typeKeys(a, "99")
	typeKeys(a, "yes\n")
	if a.modal != modalTyped || a.typed.err == "" || a.quit {
		t.Fatal("a wrong word must be refused")
	}
	typeKeys(a, "\x1b")
	if a.modal != modalNone || a.quit || a.exit != exitNormal {
		t.Fatal("Esc cancels the uninstall")
	}
	for _, c := range []struct {
		second string
		del    bool
	}{{"\n", false}, {"delete-storage\n", true}} {
		a, _ := newTestApp(t, true)
		typeKeys(a, "99")
		typeKeys(a, "uninstall\n")
		if a.modal != modalTyped || a.typed.word != "delete-storage" {
			t.Fatal("after uninstall comes the keep-your-files question")
		}
		typeKeys(a, c.second)
		if !a.quit || a.exit != exitUninstall || a.deleteStorage != c.del {
			t.Fatalf("%q: quit %v exit %d delete %v", c.second, a.quit, a.exit, a.deleteStorage)
		}
	}
	// Esc at the second question cancels everything.
	a, _ = newTestApp(t, true)
	typeKeys(a, "99")
	typeKeys(a, "uninstall\n\x1b")
	if a.quit || a.exit != exitNormal {
		t.Fatal("Esc at the storage question cancels the uninstall")
	}
}

// ---------------------------------------------------------------------------
// [6] Remote Access (Tailscale)
// ---------------------------------------------------------------------------

func TestTailscaleViewKeys(t *testing.T) {
	a, fb := newTestApp(t, true)
	typeKeys(a, "6")
	if a.view != viewTailscale {
		t.Fatal("4 opens the Tailscale view")
	}
	text := stripANSI(strings.Join(frame(a, 120, 40), "\n"))
	for _, want := range []string{"Logged in as user@example.com (example.ts.net)", "Login method", "QR code / web link",
		"[1] Turn Tailscale On / Off", "[2] Log In (QR code or web link)", "[3] Log In with an Auth Key (optional)",
		"[4] Device Name", "[5] HTTPS Certificate On / Off", "[6] Forget This Device (log in fresh)"} {
		if !strings.Contains(text, want) {
			t.Errorf("Tailscale view is missing %q", want)
		}
	}
	typeKeys(a, "1")
	typeKeys(a, "5")
	settle(a)
	if !fb.has("do:ts_enabled") || !fb.has("do:ts_https") {
		t.Fatalf("toggles: %v", fb.calls)
	}
	typeKeys(a, "7")
	if !strings.HasPrefix(a.flash, "Invalid option: 7") {
		t.Fatalf("7: %q", a.flash)
	}
	typeKeys(a, "\x1b")
	if a.view != viewDash {
		t.Fatal("Esc goes back to the dashboard")
	}
}

func TestReloginWarnsAndNeedsYes(t *testing.T) {
	a, fb := newTestApp(t, true) // logged in
	typeKeys(a, "6")
	typeKeys(a, "2")
	if a.modal != modalTyped || a.typed.word != "yes" {
		t.Fatal("a logged-in server warns before overwriting")
	}
	text := boxText(a)
	for _, want := range []string{"OVERWRITES", "user@example.com (example.ts.net)", "cloudvault-1"} {
		if !strings.Contains(text, want) {
			t.Fatalf("warning is missing %q", want)
		}
	}
	typeKeys(a, "y\n")
	if a.modal != modalTyped || a.typed.err == "" {
		t.Fatal("only yes continues")
	}
	typeKeys(a, "\x1b")
	settle(a)
	if a.modal != modalNone || len(fb.mutating()) != 0 {
		t.Fatalf("Esc cancels without changes: %v", fb.mutating())
	}
	typeKeys(a, "2")
	typeKeys(a, "yes\n")
	settle(a)
	if a.modal != modalLogin || !fb.has("do:ts_login:force") || !a.login.force {
		t.Fatalf("yes starts a forced login: %d %v", a.modal, fb.calls)
	}

	// Not logged in: straight to the login pop-up.
	a, fb = newTestApp(t, true)
	fb.setSnap(func(s *dashSnapshot) { s.TSS = tsServiceStatus{BackendState: tsStateNeedsLogin} })
	typeKeys(a, "6")
	typeKeys(a, "2")
	settle(a)
	if a.modal != modalLogin || !fb.has("do:ts_login") {
		t.Fatalf("login: %d %v", a.modal, fb.calls)
	}

	// Service not running: reported, no pop-up.
	a, fb = newTestApp(t, true)
	fb.setSnap(func(s *dashSnapshot) { s.TSSErr = errServiceDown.Error() })
	typeKeys(a, "6")
	typeKeys(a, "2")
	if a.modal != modalNone || !strings.Contains(a.flash, "start it on the dashboard with [3] Start the Server first") {
		t.Fatalf("service down: %d %q", a.modal, a.flash)
	}
}

func TestLoginPopupFlow(t *testing.T) {
	a, fb := newTestApp(t, true)
	fb.setSnap(func(s *dashSnapshot) { s.TSS = tsServiceStatus{BackendState: tsStateNeedsLogin} })
	a.setView(viewTailscale)
	typeKeys(a, "2")
	settle(a)
	if !a.login.requested {
		t.Fatal("the service accepted the request")
	}
	text := stripANSI(strings.Join(frame(a, 120, 40), "\n"))
	if !strings.Contains(text, "Getting a login link from Tailscale") {
		t.Fatalf("waiting text:\n%s", text)
	}

	url := "https://login.tailscale.com/a/0123456789abcdef"
	fb.setSnap(func(s *dashSnapshot) { s.TSS.AuthURL = url })
	typeKeys(a, "o")
	settle(a)
	if !fb.has("open:"+url) || !fb.has("do:ts_opened_link") || a.login.note != "Opened the link in the browser." {
		t.Fatalf("o: %v %q", fb.calls, a.login.note)
	}
	typeKeys(a, "r")
	settle(a)
	if a.login.note == "" {
		t.Fatal("r asks for a new link")
	}

	// Logged in: the pop-up shows success, then closes by itself.
	now := a.now()
	a.trackLogin(now) // sees "not logged in" after the request
	fb.setSnap(func(s *dashSnapshot) {
		s.TSS = tsServiceStatus{BackendState: tsStateRunning, LoginName: "user@example.com", Tailnet: "example.ts.net", IP: "192.0.2.10"}
	})
	a.trackLogin(now)
	if a.login == nil || a.login.doneAt.IsZero() {
		t.Fatal("success is noticed")
	}
	if !strings.Contains(stripANSI(strings.Join(frame(a, 120, 40), "\n")), "✓ Logged in as user@example.com") {
		t.Fatal("success is shown")
	}
	a.trackLogin(now.Add(3 * time.Second))
	if a.modal != modalNone || !strings.Contains(a.flash, "Logged in to Tailscale as user@example.com") {
		t.Fatalf("closes itself: %d %q", a.modal, a.flash)
	}

	// Esc cancels a running login on the server.
	a, fb = newTestApp(t, true)
	fb.setSnap(func(s *dashSnapshot) { s.TSS = tsServiceStatus{BackendState: tsStateNeedsLogin} })
	a.startLogin(false)
	settle(a)
	typeKeys(a, "\x1b")
	settle(a)
	if a.modal != modalNone || !fb.has("do:ts_login_cancel") {
		t.Fatalf("Esc: %d %v", a.modal, fb.calls)
	}

	// A refused login request closes the pop-up with the reason.
	a, fb = newTestApp(t, true)
	fb.doErr[actTSLogin] = errServiceDown
	a.startLogin(false)
	settle(a)
	if a.modal != modalNone || !strings.Contains(a.flash, "could not start the login") {
		t.Fatalf("refused: %d %q", a.modal, a.flash)
	}
}

func TestAuthKeyEditor(t *testing.T) {
	// Not logged in: the key is saved directly (masked while typed).
	a, fb := newTestApp(t, true)
	fb.setSnap(func(s *dashSnapshot) { s.TSS = tsServiceStatus{BackendState: tsStateNeedsLogin} })
	a.setView(viewTailscale)
	typeKeys(a, "3")
	if a.modal != modalEdit || !a.edit.secret {
		t.Fatal("auth key editor is masked")
	}
	typeKeys(a, "tskey-auth-example\n")
	settle(a)
	if !fb.has("set:ts_auth_key=tskey-auth-example") {
		t.Fatalf("set: %v", fb.calls)
	}

	// Logged in: overwrite warning; Esc changes nothing, yes replaces.
	a, fb = newTestApp(t, true)
	a.setView(viewTailscale)
	typeKeys(a, "3")
	typeKeys(a, "tskey-auth-example\n")
	if a.modal != modalTyped || a.typed.word != "yes" {
		t.Fatal("using a key while logged in replaces the login: warn first")
	}
	typeKeys(a, "\x1b")
	settle(a)
	if len(fb.mutating()) != 0 {
		t.Fatalf("Esc: %v", fb.mutating())
	}
	typeKeys(a, "3")
	typeKeys(a, "tskey-auth-example\n")
	typeKeys(a, "yes\n")
	settle(a)
	if !fb.has("set:ts_auth_key_replace=tskey-auth-example") {
		t.Fatalf("replace: %v", fb.calls)
	}

	// clear needs no warning.
	a, fb = newTestApp(t, true)
	a.setView(viewTailscale)
	typeKeys(a, "3")
	typeKeys(a, "clear\n")
	settle(a)
	if !fb.has("set:ts_auth_key=clear") {
		t.Fatalf("clear: %v", fb.calls)
	}
}

func TestHostnameEditor(t *testing.T) {
	a, fb := newTestApp(t, true)
	a.setView(viewTailscale)
	typeKeys(a, "4")
	if a.modal != modalEdit || !strings.Contains(a.edit.help, "cloudvault-[ your name ]") {
		t.Fatalf("hostname editor: %+v", a.edit)
	}
	typeKeys(a, "\n")
	settle(a)
	if a.modal != modalNone || len(fb.mutating()) != 0 {
		t.Fatal("blank keeps the current name")
	}
	fb.setErr[setTSHostname] = errHostnameEmpty
	typeKeys(a, "4")
	typeKeys(a, "!!!\n")
	settle(a)
	if a.modal != modalEdit || a.edit.err == "" {
		t.Fatal("an invalid name stays in the editor")
	}
	delete(fb.setErr, setTSHostname)
	typeKeys(a, "\x7f\x7f\x7fOffice PC\n")
	settle(a)
	if !fb.has("set:ts_hostname=Office PC") || a.modal != modalNone {
		t.Fatalf("save: %v", fb.calls)
	}
}

func TestResetNodeConfirm(t *testing.T) {
	a, fb := newTestApp(t, true)
	a.setView(viewTailscale)
	typeKeys(a, "6")
	if a.modal != modalConfirm {
		t.Fatal("reset node asks first")
	}
	typeKeys(a, "\x1b")
	settle(a)
	if len(fb.mutating()) != 0 {
		t.Fatal("Esc changes nothing")
	}
	typeKeys(a, "6\n")
	settle(a)
	if !fb.has("do:ts_reset_node") {
		t.Fatalf("Enter resets: %v", fb.calls)
	}
}

func TestResetAllThenNewPassword(t *testing.T) {
	a, fb := newTestApp(t, true)
	typeKeys(a, "14")
	if a.modal != modalTyped || a.typed.word != "reset" {
		t.Fatal("reset all needs the typed word")
	}
	text := boxText(a)
	for _, want := range []string{"master password, app passwords", "Tailscale identity", "NOT touched"} {
		if !strings.Contains(text, want) {
			t.Fatalf("warning is missing %q", want)
		}
	}
	typeKeys(a, "rest\n")
	if a.typed == nil || a.typed.err == "" {
		t.Fatal("a wrong word is refused")
	}
	typeKeys(a, "\x1b")
	settle(a)
	if len(fb.mutating()) != 0 {
		t.Fatal("Esc changes nothing")
	}

	typeKeys(a, "14")
	typeKeys(a, "reset\n")
	settle(a)
	if !fb.has("do:reset_all") || a.modal != modalEdit || a.edit.title != "New Master Password" {
		t.Fatalf("after the reset comes the new password: %v %d", fb.calls, a.modal)
	}
	typeKeys(a, "\n")
	if !strings.Contains(a.edit.err, "cannot be empty") {
		t.Fatal("empty")
	}
	typeKeys(a, "long-enough-1\n")
	typeKeys(a, "different-xx\n")
	if a.edit == nil || !strings.Contains(a.edit.err, "do not match") {
		t.Fatal("mismatch")
	}
	typeKeys(a, "long-enough-1\n")
	settle(a)
	if !fb.has("set:master_password=long-enough-1") || a.modal != modalConfirm {
		t.Fatalf("saved, then restart?: %v %d", fb.calls, a.modal)
	}
	typeKeys(a, "\n")
	settle(a)
	if !fb.has("do:restart") {
		t.Fatalf("restart: %v", fb.calls)
	}

	// Esc at the password says the service will not start.
	a, fb = newTestApp(t, true)
	typeKeys(a, "14")
	typeKeys(a, "reset\n")
	settle(a)
	typeKeys(a, "\x1b")
	if !a.flashBad || !strings.Contains(a.flash, "[1] Set Master Password") || fb.has("set:master_password=") {
		t.Fatalf("cancelled password: %q", a.flash)
	}
}

// ---------------------------------------------------------------------------
// [5] Local Network Access and [7] Drive App Passwords
// ---------------------------------------------------------------------------

func TestPortViewFirewall(t *testing.T) {
	a, fb := newTestApp(t, true) // port allowed from anywhere + home
	typeKeys(a, "5")
	text := stripANSI(strings.Join(frame(a, 120, 40), "\n"))
	for _, want := range []string{"Local Network Access", "127.0.0.1:8080", "ALLOWED from anywhere", "[2] Firewall: Allow / Block Port 8080"} {
		if !strings.Contains(text, want) {
			t.Errorf("port view is missing %q", want)
		}
	}
	typeKeys(a, "2")
	if a.modal != modalConfirm || !strings.Contains(strings.Join(a.confirm.lines, " "), "allow 8080/tcp from anywhere") {
		t.Fatal("blocking lists the rules first")
	}
	typeKeys(a, "\x1b")
	settle(a)
	if len(fb.mutating()) != 0 {
		t.Fatal("Esc changes nothing")
	}
	typeKeys(a, "2\n")
	settle(a)
	if !fb.has("do:firewall_block") {
		t.Fatalf("block: %v", fb.calls)
	}

	fb.setSnap(func(s *dashSnapshot) { s.FW.Allowed = nil })
	fb.reset()
	typeKeys(a, "2")
	settle(a)
	if !fb.has("do:firewall_allow") {
		t.Fatalf("a blocked port is allowed directly: %v", fb.calls)
	}
	fb.setSnap(func(s *dashSnapshot) { s.FW = fwState{} })
	typeKeys(a, "2")
	if !strings.Contains(a.flash, "No ufw firewall") {
		t.Fatalf("no ufw: %q", a.flash)
	}

	typeKeys(a, "1")
	typeKeys(a, "0.0.0.0:8080\n")
	settle(a)
	if !fb.has("set:listen_addr=0.0.0.0:8080") {
		t.Fatalf("listen: %v", fb.calls)
	}
}

func TestDriveAccessView(t *testing.T) {
	a, fb := newTestApp(t, true)
	typeKeys(a, "7")
	text := stripANSI(strings.Join(frame(a, 120, 40), "\n"))
	for _, want := range []string{"Drive App Passwords", "https://cloudvault.example.ts.net", "http://192.0.2.10:8080", "/dav/", "ab12cd34", "phone"} {
		if !strings.Contains(text, want) {
			t.Errorf("drive view is missing %q", want)
		}
	}
	typeKeys(a, "1")
	typeKeys(a, "Laptop\n")
	settle(a)
	if !fb.has("newapp:Laptop") || a.modal != modalNotice {
		t.Fatalf("new: %v %d", fb.calls, a.modal)
	}
	if !strings.Contains(stripANSI(strings.Join(frame(a, 120, 40), "\n")), "abcd-efgh-ijkl-mnop") {
		t.Fatal("the new password is shown once")
	}
	typeKeys(a, "\n")
	if a.modal != modalNone {
		t.Fatal("Enter closes the notice")
	}

	typeKeys(a, "2")
	if a.modal != modalPicker || len(a.picker.options) != 2 {
		t.Fatal("revoke lists the app passwords")
	}
	typeKeys(a, "\x1b[B\n") // second entry
	if a.modal != modalConfirm {
		t.Fatal("revoking asks first")
	}
	typeKeys(a, "\x1b")
	settle(a)
	if fb.has("do:apppass_revoke:ef56ab78") {
		t.Fatal("Esc changes nothing")
	}
	typeKeys(a, "2")
	typeKeys(a, "2\n")
	settle(a)
	if !fb.has("do:apppass_revoke:ef56ab78") {
		t.Fatalf("revoke: %v", fb.calls)
	}
}
