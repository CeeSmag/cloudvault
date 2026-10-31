package tui

// Interaction tests.
//
// Every one of these drives the model the way a person would - keys and
// clicks in, frames and recorded backend calls out - so what is asserted is
// the behaviour, not the implementation. The things worth being strict about
// are: nothing destructive happens without the typed word, nothing privileged
// happens without the sudo step, and the only two moments the terminal is
// handed over are the sudo prompt and the journal viewer.

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

// btGoto moves the cursor onto a numbered item by typing its number.
func btGoto(t *testing.T, m *btModel, num string) {
	t.Helper()
	btType(t, m, num)
}

// btCurrent is the item the cursor is on.
func btCurrent(m *btModel) btItem {
	items := m.items()
	if len(items) == 0 {
		return btItem{}
	}
	return items[m.cursorAt()]
}

func TestBTCursorMovesAndWraps(t *testing.T) {
	m, _ := newBTTest(t, true)
	btSize(t, m, 120, 32)
	btPress(t, m, "tab") // Switch from Page 1 (Monitor) to Page 2 (First-Time Setup)
	if got := btCurrent(m).num; got != 1 {
		t.Fatalf("cursor starts on [%d], want [1]", got)
	}
	btPress(t, m, "down", "down")
	if got := btCurrent(m).num; got != 3 {
		t.Fatalf("after two downs the cursor is on [%d], want [3]", got)
	}
	btPress(t, m, "j")
	if got := btCurrent(m).num; got != 4 {
		t.Fatalf("j moved to [%d], want [4]", got)
	}
	btPress(t, m, "up", "k")
	if got := btCurrent(m).num; got != 2 {
		t.Fatalf("up/k moved to [%d], want [2]", got)
	}
	// Wrapping keeps every item two keys away on a short list.
	btPress(t, m, "up", "up")
	if got := btCurrent(m).num; got != 6 {
		t.Fatalf("wrapping up reached [%d], want [6]", got)
	}
	btPress(t, m, "down")
	if got := btCurrent(m).num; got != 1 {
		t.Fatalf("wrapping down reached [%d], want [1]", got)
	}
	btPress(t, m, "end")
	if got := btCurrent(m).num; got != 6 {
		t.Fatalf("end reached [%d], want [6]", got)
	}
	btPress(t, m, "home")
	if got := btCurrent(m).num; got != 1 {
		t.Fatalf("home reached [%d], want [1]", got)
	}
}

func TestBTTabSwitchesPanelAndRemembersTheRow(t *testing.T) {
	m, _ := newBTTest(t, true)
	btSize(t, m, 120, 32)

	// Starts on Page 1: Monitor
	if m.dashPage != btDashMonitor {
		t.Fatalf("dashboard started on page %d, want Monitor (0)", m.dashPage)
	}

	// Tab switches to Page 2: First-Time Setup, Quick Actions & Settings (3 sections)
	btPress(t, m, "tab")
	if m.dashPage != btDashSetup {
		t.Fatalf("tab moved to page %d, want Setup (1)", m.dashPage)
	}
	if got := btCurrent(m).num; got != 1 {
		t.Fatalf("setup section starts on [%d], want [1]", got)
	}
	btPress(t, m, "down", "down") // setup [3]
	if got := btCurrent(m).num; got != 3 {
		t.Fatalf("cursor on setup is [%d], want [3]", got)
	}

	// On Page 2: Left/Right switches between the 3 sections (Setup -> Quick Actions -> Settings)
	btPress(t, m, "right")
	if m.sect != 1 {
		t.Fatalf("right arrow did not switch to Quick Actions panel (sect %d)", m.sect)
	}
	if got := btCurrent(m).num; got != 7 {
		t.Fatalf("actions section starts on [%d], want [7]", got)
	}
	btPress(t, m, "down") // actions [8]
	if got := btCurrent(m).num; got != 8 {
		t.Fatalf("cursor on actions is [%d], want [8]", got)
	}

	btPress(t, m, "right")
	if m.sect != 2 {
		t.Fatalf("right arrow did not switch to Settings panel (sect %d)", m.sect)
	}
	if got := btCurrent(m).num; got != 10 {
		t.Fatalf("settings panel starts on [%d], want [10]", got)
	}
	btPress(t, m, "left")
	if m.sect != 1 || btCurrent(m).num != 8 {
		t.Fatalf("left arrow did not return to Actions panel item [8] (sect %d, got [%d])", m.sect, btCurrent(m).num)
	}

	// Tab advances to Page 3: Theme
	btPress(t, m, "tab")
	if m.dashPage != btDashTheme {
		t.Fatalf("tab from page 2 did not move to Theme (page 3), got page %d", m.dashPage)
	}
	if got := btCurrent(m).num; got != 19 {
		t.Fatalf("theme page starts on [%d], want [19]", got)
	}

	// Shift+Tab returns to Page 2, remembering section 1 (Quick Actions) item [8] and section 0 item [3]
	btPress(t, m, "shift+tab")
	if m.dashPage != btDashSetup || m.sect != 1 || btCurrent(m).num != 8 {
		t.Fatalf("shift+tab returned to page %d sect %d item [%d], want Setup sect 1 item [8]", m.dashPage, m.sect, btCurrent(m).num)
	}
	btPress(t, m, "left")
	if m.sect != 0 || btCurrent(m).num != 3 {
		t.Fatalf("setup section forgot its row: sect %d [%d], want sect 0 [3]", m.sect, btCurrent(m).num)
	}

	// Tab advances to Page 3: Theme, then Tab cycles back to Page 1: Monitor
	btPress(t, m, "tab")
	if m.dashPage != btDashTheme {
		t.Fatalf("tab from page 2 did not move to Theme, got page %d", m.dashPage)
	}
	btPress(t, m, "tab")
	if m.dashPage != btDashMonitor {
		t.Fatalf("tab from page 3 did not cycle to Monitor, got page %d", m.dashPage)
	}

	// Jumping from Page 1 directly to [8] on Page 2 (section 1) via setDashPage
	// must preserve section 0's remembered cursor row [3].
	btGoto(t, m, "8")
	if m.dashPage != btDashSetup || m.sect != 1 || btCurrent(m).num != 8 {
		t.Fatalf("digit jump to 8 landed on page %d sect %d [%d], want Setup sect 1 [8]", m.dashPage, m.sect, btCurrent(m).num)
	}
	btPress(t, m, "left")
	if m.sect != 0 || btCurrent(m).num != 3 {
		t.Fatalf("digit jump via setDashPage wiped section 0's remembered row: sect %d [%d], want sect 0 [3]", m.sect, btCurrent(m).num)
	}
}

func TestBTDigitsMoveTheCursorAndEnterOpens(t *testing.T) {
	m, f := newBTTest(t, true)
	btSize(t, m, 120, 32)

	// A single digit moves, it does not act.
	btGoto(t, m, "9")
	if got := btCurrent(m).num; got != 9 {
		t.Fatalf("typing 9 landed on [%d]", got)
	}
	if calls := f.mutating(); len(calls) != 0 {
		t.Fatalf("typing a digit changed something: %v", calls)
	}
	// A second digit refines it: 9 then 9 is [99], not [9].
	btGoto(t, m, "9")
	if got := btCurrent(m).num; got != 99 {
		t.Fatalf("typing 99 landed on [%d]", got)
	}
	// 1 then 1 is [11].
	btPress(t, m, "esc")
	btGoto(t, m, "11")
	if got := btCurrent(m).num; got != 11 {
		t.Fatalf("typing 11 landed on [%d]", got)
	}
	// A digit that cannot continue starts over rather than doing nothing.
	btGoto(t, m, "7")
	if got := btCurrent(m).num; got != 7 {
		t.Fatalf("typing 7 after 11 landed on [%d]", got)
	}
	// Enter is what acts.
	f.reset()
	btPress(t, m, "enter")
	if !f.has("do:open_web") {
		t.Fatalf("Enter on [7] did not open the web app: %v", f.calls)
	}
	// Moving the cursor clears the pending digits.
	btGoto(t, m, "1")
	btPress(t, m, "down")
	if m.digits != "" {
		t.Errorf("moving the cursor kept the pending digits %q", m.digits)
	}
}

func TestBTEnterOnEverySetupStep(t *testing.T) {
	type want struct {
		call  string
		modal btModalKind
		view  btView
	}
	cases := map[string]want{
		"1": {modal: btModalEdit},
		"2": {modal: btModalEdit},
		"3": {call: "do:start"},
		"4": {call: "do:startup"},
		"5": {view: btViewNet},
		"6": {view: btViewTS},
	}
	for num, exp := range cases {
		m, f := newBTTest(t, true)
		btSize(t, m, 120, 32)
		if num == "3" {
			// [3] only starts a server that is not already running.
			f.snap.CVOnline = false
			m.sync()
		}
		btGoto(t, m, num)
		btPress(t, m, "enter")
		if exp.call != "" && !f.has(exp.call) {
			t.Errorf("[%s] did not record %q: %v", num, exp.call, f.calls)
		}
		if exp.modal != btModalNone && m.modal != exp.modal {
			t.Errorf("[%s] opened modal %d, want %d", num, m.modal, exp.modal)
		}
		if exp.view != btViewDash && m.view != exp.view {
			t.Errorf("[%s] opened view %d, want %d", num, m.view, exp.view)
		}
	}
}

func TestBTStartSaysSoWhenAlreadyRunning(t *testing.T) {
	m, f := newBTTest(t, true)
	btSize(t, m, 120, 32)
	btGoto(t, m, "3")
	btPress(t, m, "enter")
	if len(f.mutating()) != 0 {
		t.Fatalf("[3] restarted a running server: %v", f.mutating())
	}
	if !strings.Contains(m.flash, "already running") {
		t.Errorf("flash = %q", m.flash)
	}
}

func TestBTEnterOnEveryAction(t *testing.T) {
	origPad, origGap := btSectionPadding, btSectionGap
	t.Cleanup(func() {
		btSectionPadding = origPad
		btSectionGap = origGap
	})
	cases := map[string]struct {
		call  string
		modal btModalKind
		view  btView
	}{
		"7":  {call: "do:open_web"},
		"8":  {call: "do:restart"},
		"9":  {call: "do:stop"},
		"10": {modal: btModalStorage},
		"11": {modal: btModalEdit},
		"12": {modal: btModalTrash},
		"13": {modal: btModalHwAccel},
		"14": {modal: btModalJunk},
		"16": {view: btViewDiag},
		"17": {modal: btModalTyped},
		"18": {modal: btModalUploadWorkers},
		"19": {modal: btModalSectionGap},
		"20": {modal: btModalColorTheme},
		"99": {modal: btModalTyped},
	}
	for num, exp := range cases {
		m, f := newBTTest(t, true)
		btSize(t, m, 120, 32)
		btGoto(t, m, num)
		if got := btCurrent(m).num; strings.Contains(num, "9") && num == "99" && got != 99 {
			t.Fatalf("[99] not reachable: landed on [%d]", got)
		}
		btPress(t, m, "enter")
		if exp.call != "" && !f.has(exp.call) {
			t.Errorf("[%s] did not record %q: %v", num, exp.call, f.calls)
		}
		if exp.modal != btModalNone && m.modal != exp.modal {
			t.Errorf("[%s] opened modal %d, want %d", num, m.modal, exp.modal)
		}
		if exp.view != btViewDash && m.view != exp.view {
			t.Errorf("[%s] opened view %d, want %d", num, m.view, exp.view)
		}
	}
}

func TestBTLetterShortcutsStillWork(t *testing.T) {
	cases := map[string]struct {
		call  string
		view  btView
		modal btModalKind
	}{
		"o": {call: "do:open_web"},
		"r": {call: "do:restart"},
		"x": {call: "do:stop"},
		"t": {view: btViewTS},
		"d": {view: btViewDiag},
		"m": {call: "refresh"},
		"l": {call: "journal"},
	}
	for key, exp := range cases {
		m, f := newBTTest(t, true)
		btSize(t, m, 120, 32)
		btPress(t, m, key)
		if exp.call != "" && !f.has(exp.call) {
			t.Errorf("%q did not record %q: %v", key, exp.call, f.calls)
		}
		if exp.view != btViewDash && m.view != exp.view {
			t.Errorf("%q opened view %d, want %d", key, m.view, exp.view)
		}
		if exp.modal != btModalNone && m.modal != exp.modal {
			t.Errorf("%q opened modal %d", key, m.modal)
		}
	}
	// s starts a stopped server.
	m, f := newBTTest(t, true)
	f.snap.CVOnline = false
	m.sync()
	btSize(t, m, 120, 32)
	btPress(t, m, "s")
	if !f.has("do:start") {
		t.Errorf("s did not start the server: %v", f.calls)
	}
	// q leaves without touching the service.
	m, f = newBTTest(t, true)
	btSize(t, m, 120, 32)
	btPress(t, m, "q")
	if !m.quitting || m.exit != btExitNormal || m.exitMsg != "" {
		t.Errorf("q left exit=%v quitting=%v msg=%q", m.exit, m.quitting, m.exitMsg)
	}
	if len(f.mutating()) != 0 {
		t.Errorf("q changed something: %v", f.mutating())
	}
}

func TestBTUnknownKeySaysWhatWorks(t *testing.T) {
	m, _ := newBTTest(t, true)
	btSize(t, m, 120, 32)
	btPress(t, m, "z")
	if !strings.Contains(m.flash, "[1-6]") || !m.flashBad {
		t.Errorf("flash = %q bad=%v", m.flash, m.flashBad)
	}
}

func TestBTEditorSavesAndEscCancels(t *testing.T) {
	m, f := newBTTest(t, true)
	btSize(t, m, 120, 32)
	btGoto(t, m, "11")
	btPress(t, m, "enter")
	if m.modal != btModalEdit {
		t.Fatal("[11] did not open the editor")
	}
	btType(t, m, "45")
	btPress(t, m, "enter")
	if !f.has("set:trash_ttl_days=45") {
		t.Fatalf("the editor did not save: %v", f.calls)
	}
	if m.modal != btModalNone {
		t.Error("the editor stayed open after saving")
	}
	if !strings.HasPrefix(m.flash, "✓") {
		t.Errorf("flash after saving = %q", m.flash)
	}

	// Esc changes nothing.
	f.reset()
	btGoto(t, m, "11")
	btPress(t, m, "enter")
	btType(t, m, "99")
	btPress(t, m, "esc")
	if calls := f.mutating(); len(calls) != 0 {
		t.Fatalf("Esc saved anyway: %v", calls)
	}
	if m.modal != btModalNone {
		t.Error("Esc left the editor open")
	}

	// An empty editor keeps the current setting rather than clearing it.
	f.reset()
	btGoto(t, m, "11")
	btPress(t, m, "enter", "enter")
	if calls := f.mutating(); len(calls) != 0 {
		t.Fatalf("an empty save changed something: %v", calls)
	}
}

func TestBTEditorKeepsTheErrorInsideItself(t *testing.T) {
	m, f := newBTTest(t, true)
	f.setErr[setTrashTTL] = errBTTest
	btSize(t, m, 120, 32)
	btGoto(t, m, "11")
	btPress(t, m, "enter")
	btType(t, m, "nonsense")
	btPress(t, m, "enter")
	if m.modal != btModalEdit {
		t.Fatal("a rejected value closed the editor")
	}
	if !strings.Contains(btModalText(m, 120, 32), errBTTest.Error()) {
		t.Errorf("the error is not on screen: %q", btModalText(m, 120, 32))
	}
	// Typing again clears it, so the message belongs to the value that caused it.
	btType(t, m, "4")
	if strings.Contains(btModalText(m, 120, 32), errBTTest.Error()) {
		t.Error("the error outlived the value")
	}
}

func TestBTSecretEditorHidesWhatIsTyped(t *testing.T) {
	m, _ := newBTTest(t, true)
	btSize(t, m, 120, 32)
	btGoto(t, m, "1")
	btPress(t, m, "enter")
	btType(t, m, "hunter2")
	text := btModalText(m, 120, 32)
	if strings.Contains(text, "hunter2") {
		t.Fatalf("the password is on screen: %q", text)
	}
	if !strings.Contains(text, "•••") {
		t.Errorf("the password field shows nothing: %q", text)
	}
}

func TestBTSudoIsAskedForOnlyWhenNeeded(t *testing.T) {
	// Stopping the service needs sudo; restarting it does not (see
	// TestBTRestartNeedsNoSudo).
	// Credentials cached: no hand-over at all.
	m, f := newBTTest(t, true)
	btSize(t, m, 120, 32)
	btPress(t, m, "x")
	if f.has("suspend:sudo") {
		t.Errorf("asked for sudo although it was ready: %v", f.calls)
	}
	if !f.has("do:stop") {
		t.Errorf("the stop did not run: %v", f.calls)
	}

	// Not cached: exactly one hand-over, then the action.
	m, f = newBTTest(t, true)
	f.sudoOK = false
	btSize(t, m, 120, 32)
	btPress(t, m, "x")
	if !f.has("suspend:sudo") || !f.has("sudo-auth") {
		t.Fatalf("no sudo prompt: %v", f.calls)
	}
	if !f.has("do:stop") {
		t.Fatalf("the stop did not follow the sudo prompt: %v", f.calls)
	}

	// Refused: nothing is changed and the reason is on screen.
	m, f = newBTTest(t, true)
	f.sudoOK = false
	f.sudoErr = errBTTest
	btSize(t, m, 120, 32)
	btPress(t, m, "x")
	if calls := f.mutating(); len(calls) != 0 {
		t.Fatalf("a refused sudo prompt still changed something: %v", calls)
	}
	if !strings.Contains(m.flash, "Administrator rights (sudo) were not granted") {
		t.Errorf("flash = %q", m.flash)
	}

	// An action that needs no rights never asks.
	for _, key := range []string{"o", "r"} {
		m, f = newBTTest(t, true)
		f.sudoOK = false
		btSize(t, m, 120, 32)
		btPress(t, m, key)
		if f.has("suspend:sudo") {
			t.Errorf("[%s] asked for sudo: %v", key, f.calls)
		}
	}
}

func TestBTOnlySudoAndTheJournalTakeTheTerminal(t *testing.T) {
	m, f := newBTTest(t, true)
	f.sudoOK = false
	btSize(t, m, 120, 32)
	// Walk every page and open every pop-up.
	for _, view := range btAllViews {
		m.gotoView(view)
		for _, key := range []string{"1", "2", "3", "4", "5", "6", "enter", "esc", "7", "8", "9", "o", "r", "x", "d", "t", "m", "l", "z"} {
			btPress(t, m, key)
			if m.modal != btModalNone {
				btPress(t, m, "esc")
			}
		}
	}
	for _, call := range f.calls {
		if !strings.HasPrefix(call, "suspend:") {
			continue
		}
		if call != "suspend:sudo" && call != "suspend:journal" {
			t.Errorf("something else took the terminal: %q", call)
		}
	}
}

func TestBTJournalNeedsARunningService(t *testing.T) {
	m, f := newBTTest(t, true)
	f.snap.Sys.Active = false
	m.sync()
	btSize(t, m, 120, 32)
	btPress(t, m, "l")
	if f.has("journal") {
		t.Errorf("followed a journal with no service: %v", f.calls)
	}
	if !strings.Contains(m.flash, "not running") {
		t.Errorf("flash = %q", m.flash)
	}
}

func TestBTCtrlQAsksThenStopsAndExits(t *testing.T) {
	m, f := newBTTest(t, true)
	btSize(t, m, 120, 32)
	btPress(t, m, "ctrl+q")
	if m.modal != btModalStop {
		t.Fatal("Ctrl+Q did not ask first")
	}
	// Cancelling leaves the service alone.
	btPress(t, m, "esc")
	if calls := f.mutating(); len(calls) != 0 {
		t.Fatalf("cancelling stopped the service: %v", calls)
	}
	if !strings.Contains(m.flash, "keeps running") {
		t.Errorf("flash = %q", m.flash)
	}
	if m.quitting {
		t.Error("cancelling still quit")
	}
	// Confirming stops it and leaves.
	f.doMsg[actStopForExit] = "CloudVault is stopped."
	btPress(t, m, "ctrl+q", "enter")
	if !f.has("do:stop_for_exit") {
		t.Fatalf("the service was not stopped: %v", f.calls)
	}
	if !m.quitting || m.exitMsg != "CloudVault is stopped." {
		t.Errorf("exit = %v msg = %q", m.quitting, m.exitMsg)
	}
}

func TestBTCtrlQReachesThroughAPopUp(t *testing.T) {
	m, _ := newBTTest(t, true)
	btSize(t, m, 120, 32)
	btGoto(t, m, "1")
	btPress(t, m, "enter")
	btType(t, m, "secret")
	btPress(t, m, "ctrl+q")
	if m.modal != btModalStop {
		t.Fatalf("Ctrl+Q did not get through the editor (modal %d)", m.modal)
	}
	if m.activeModal == nil || m.activeModal.Kind() != btModalStop {
		t.Error("the editor is still holding the typed value")
	}
}

func TestBTUninstallNeedsBothWords(t *testing.T) {
	m, f := newBTTest(t, true)
	btSize(t, m, 120, 32)
	btGoto(t, m, "99")
	btPress(t, m, "enter")
	if m.modal != btModalTyped {
		t.Fatal("[99] did not ask for the word")
	}
	// The wrong word is refused and the field is cleared.
	btType(t, m, "yes")
	btPress(t, m, "enter")
	if m.modal != btModalTyped || !strings.Contains(btModalText(m, 120, 32), "Type the word uninstall") {
		t.Fatalf("the wrong word was accepted (modal %d)", m.modal)
	}
	if m.quitting {
		t.Fatal("the wrong word started the uninstall")
	}
	// The right word moves on to the question about the files.
	btType(t, m, "uninstall")
	btPress(t, m, "enter")
	if m.modal != btModalTyped || !strings.Contains(btModalText(m, 120, 32), "Keep your files") {
		t.Fatalf("the files question did not come up: %q", btModalText(m, 120, 32))
	}
	// Enter keeps them.
	btPress(t, m, "enter")
	if m.exit != btExitUninstall || !m.quitting {
		t.Fatalf("exit = %v quitting = %v", m.exit, m.quitting)
	}
	if m.deleteStorage {
		t.Error("Enter deleted the files")
	}
	if len(f.mutating()) != 0 {
		t.Errorf("the uninstall ran inside the dashboard: %v", f.mutating())
	}

	// Typing the second word deletes them.
	m, _ = newBTTest(t, true)
	btSize(t, m, 120, 32)
	btGoto(t, m, "99")
	btPress(t, m, "enter")
	btType(t, m, "uninstall")
	btPress(t, m, "enter")
	btType(t, m, "delete-storage")
	btPress(t, m, "enter")
	if !m.deleteStorage || m.exit != btExitUninstall {
		t.Errorf("deleteStorage = %v exit = %v", m.deleteStorage, m.exit)
	}
}

func TestBTResetAllThenAsksForANewPassword(t *testing.T) {
	m, f := newBTTest(t, true)
	btSize(t, m, 120, 32)
	btGoto(t, m, "17")
	btPress(t, m, "enter")
	if m.modal != btModalTyped {
		t.Fatal("[17] did not ask for the word")
	}
	btType(t, m, "reset")
	btPress(t, m, "enter")
	if !f.has("do:reset_all") {
		t.Fatalf("the reset did not run: %v", f.calls)
	}
	if m.modal != btModalEdit {
		t.Fatalf("the reset did not ask for a new password (modal %d)", m.modal)
	}
	btType(t, m, "new-password")
	btPress(t, m, "enter")
	if !f.has("set:master_password=new-password") {
		t.Fatalf("the new password was not saved: %v", f.calls)
	}
	if m.modal != btModalConfirm {
		t.Fatalf("no restart was offered (modal %d)", m.modal)
	}
	btPress(t, m, "enter")
	if !f.has("do:restart") {
		t.Errorf("the restart did not run: %v", f.calls)
	}
}

func TestBTHwAccelModalFlow(t *testing.T) {
	m, f := newBTTest(t, true)
	btSize(t, m, 120, 32)
	btGoto(t, m, "13")
	btPress(t, m, "enter")
	if m.modal != btModalHwAccel {
		t.Fatalf("[13] did not open the Video Transcoding pop-up (modal %d)", m.modal)
	}
	text := btModalText(m, 120, 32)
	for _, want := range []string{"Video Transcoding Mode", "Automatic (Recommended)", "[✓ Auto - AMD iGPU]", "Manual Encoder", "Available on this system: AMD iGPU, CPU"} {
		if !strings.Contains(text, want) {
			t.Errorf("step 0 missing %q: %q", want, text)
		}
	}

	// Step into Manual Encoder -> verify ONLY available devices (AMD iGPU, CPU) are shown, NOT Nvidia or Intel
	btPress(t, m, "2", "enter")
	step1Text := btModalText(m, 120, 32)
	if !strings.Contains(step1Text, "Manual Video Encoder") {
		t.Fatal("selecting Manual Encoder did not advance to step 1")
	}
	for _, want := range []string{"Manual Video Encoder", "AMD iGPU", "CPU"} {
		if !strings.Contains(step1Text, want) {
			t.Errorf("step 1 missing %q: %q", want, step1Text)
		}
	}
	for _, forbidden := range []string{"Nvidia", "Intel"} {
		if strings.Contains(step1Text, forbidden) {
			t.Errorf("step 1 showed unavailable GPU %q: %q", forbidden, step1Text)
		}
	}

	// Out-of-range number keys (e.g. "4" when only 2 options exist) must not move cursor out of bounds
	btPress(t, m, "4")
	if !strings.Contains(btModalText(m, 120, 32), "❯") {
		t.Fatalf("cursor out of bounds after pressing 4")
	}

	btPress(t, m, "b")
	if !strings.Contains(btModalText(m, 120, 32), "Video Transcoding Mode") {
		t.Fatal("b did not return to step 0")
	}
	btPress(t, m, "enter", "1", "enter")
	if !f.has("set:hardware_accel=amd-igpu") {
		t.Fatalf("did not save amd-igpu: %v", f.calls)
	}
	if !f.has("do:restart") {
		t.Fatalf("saving hardware_accel while server is online did not restart it: %v", f.calls)
	}
	if m.modal != btModalNone {
		t.Error("pop-up stayed open after saving")
	}

	// Dual-GPU scenario: dGPU is prioritized over iGPU in Automatic mode, and Manual shows both
	prevDetect := detectAvailableDevices
	defer func() { detectAvailableDevices = prevDetect }()
	detectAvailableDevices = func() []TranscodeDevice {
		return []TranscodeDevice{
			{ID: "nvidia-dgpu", Name: "Nvidia dGPU", Vendor: "Nvidia", Kind: "dGPU", Encoder: "nvenc", Detail: "NVIDIA discrete GPU hardware encoding (NVENC)", IsDiscrete: true},
			{ID: "amd-igpu", Name: "AMD iGPU", Vendor: "AMD", Kind: "iGPU", Encoder: "vaapi", Detail: "AMD integrated GPU hardware encoding (VAAPI)", IsDiscrete: false},
			{ID: "cpu", Name: "CPU", Vendor: "CPU", Kind: "CPU", Encoder: "cpu", Detail: "Universal software encoding (libx264)", IsDiscrete: false},
		}
	}

	m, _ = newBTTest(t, true)
	btSize(t, m, 120, 32)
	btGoto(t, m, "13")
	btPress(t, m, "enter")
	dualStep0 := btModalText(m, 120, 32)
	if !strings.Contains(dualStep0, "[✓ Auto - Nvidia dGPU]") {
		t.Errorf("dual-GPU auto mode did not prioritize dGPU: %q", dualStep0)
	}
	btPress(t, m, "2", "enter")
	dualStep1 := btModalText(m, 120, 32)
	for _, want := range []string{"Nvidia dGPU", "AMD iGPU", "CPU"} {
		if !strings.Contains(dualStep1, want) {
			t.Errorf("dual-GPU step 1 missing %q: %q", want, dualStep1)
		}
	}
	if strings.Contains(dualStep1, "Intel") {
		t.Errorf("dual-GPU step 1 showed unavailable Intel GPU: %q", dualStep1)
	}

	// When server is stopped, selecting Automatic saves without restarting
	m, f = newBTTest(t, true)
	f.snap.CVOnline = false
	f.cfg.HardwareAccel = "amd-igpu"
	m.sync()
	btSize(t, m, 120, 32)
	btGoto(t, m, "13")
	btPress(t, m, "enter", "1", "enter")
	if !f.has("set:hardware_accel=auto") {
		t.Fatalf("did not save auto: %v", f.calls)
	}
	if f.has("do:restart") {
		t.Errorf("restarted a stopped server: %v", f.calls)
	}
	if !strings.Contains(m.flash, "when the server starts") {
		t.Errorf("flash = %q", m.flash)
	}
}

func TestBTFirewallBlockAsksFirstAndListsTheRules(t *testing.T) {
	m, f := newBTTest(t, true)
	btSize(t, m, 120, 32)
	m.gotoView(btViewNet)
	btGoto(t, m, "2")
	btPress(t, m, "enter")
	if m.modal != btModalConfirm {
		t.Fatalf("blocking the port did not ask first (modal %d)", m.modal)
	}
	text := btModalText(m, 120, 32)
	for _, want := range []string{"Block port 8080?", "192.0.2.0/24", "cloudvault"} {
		if !strings.Contains(text, want) {
			t.Errorf("the question does not mention %q: %q", want, text)
		}
	}
	btPress(t, m, "esc")
	if len(f.mutating()) != 0 {
		t.Fatalf("cancelling changed the firewall: %v", f.mutating())
	}
	btPress(t, m, "enter")
	if m.modal != btModalConfirm {
		t.Fatal("the question did not come back")
	}
	btPress(t, m, "enter")
	if !f.has("do:firewall_block") {
		t.Errorf("the port was not blocked: %v", f.calls)
	}

	// With the port already blocked the entry opens it, no question needed.
	m, f = newBTTest(t, true)
	f.snap.FW.Allowed = nil
	m.sync()
	btSize(t, m, 120, 32)
	m.gotoView(btViewNet)
	btGoto(t, m, "2")
	btPress(t, m, "enter")
	if !f.has("do:firewall_allow") {
		t.Errorf("the port was not opened: %v", f.calls)
	}
}

func TestBTFirewallSaysWhenThereIsNoUfw(t *testing.T) {
	m, f := newBTTest(t, true)
	f.snap.FW = fwState{}
	m.sync()
	btSize(t, m, 120, 32)
	m.gotoView(btViewNet)
	btGoto(t, m, "2")
	btPress(t, m, "enter")
	if len(f.mutating()) != 0 {
		t.Fatalf("changed a firewall that is not installed: %v", f.mutating())
	}
	if !strings.Contains(m.flash, "No ufw firewall") {
		t.Errorf("flash = %q", m.flash)
	}
}

func TestBTTailscaleEntriesDoWhatTheySay(t *testing.T) {
	cases := map[string]string{"1": "do:ts_enabled", "5": "do:ts_https"}
	for num, call := range cases {
		m, f := newBTTest(t, true)
		btSize(t, m, 120, 32)
		m.gotoView(btViewTS)
		btGoto(t, m, num)
		btPress(t, m, "enter")
		if !f.has(call) {
			t.Errorf("[%s] did not record %q: %v", num, call, f.calls)
		}
	}
	// Forgetting the device asks first.
	m, f := newBTTest(t, true)
	btSize(t, m, 120, 32)
	m.gotoView(btViewTS)
	btGoto(t, m, "6")
	btPress(t, m, "enter")
	if m.modal != btModalConfirm {
		t.Fatalf("[6] did not ask first (modal %d)", m.modal)
	}
	btPress(t, m, "enter")
	if !f.has("do:ts_reset_node") {
		t.Errorf("the node was not reset: %v", f.calls)
	}
}

func TestBTLoginWarnsBeforeReplacingOne(t *testing.T) {
	m, f := newBTTest(t, true)
	btSize(t, m, 120, 32)
	m.gotoView(btViewTS)
	btGoto(t, m, "2")
	btPress(t, m, "enter")
	if m.modal != btModalTyped {
		t.Fatalf("logging in again did not warn (modal %d)", m.modal)
	}
	if !strings.Contains(btModalText(m, 120, 32), "user@example.com") {
		t.Errorf("the warning does not name the account: %q", btModalText(m, 120, 32))
	}
	btPress(t, m, "esc")
	if len(f.mutating()) != 0 {
		t.Fatalf("cancelling started a login: %v", f.mutating())
	}
	btPress(t, m, "enter")
	btType(t, m, "yes")
	btPress(t, m, "enter")
	if !f.has("do:ts_login:force") {
		t.Fatalf("the forced login did not run: %v", f.calls)
	}
	if m.modal != btModalLogin {
		t.Errorf("no login pop-up (modal %d)", m.modal)
	}
}

func TestBTLoginFlowFromLinkToDone(t *testing.T) {
	m, f := newBTTest(t, true)
	f.snap.TSS = tsServiceStatus{Enabled: true, BackendState: "NeedsLogin"}
	m.sync()
	btSize(t, m, 120, 32)
	m.gotoView(btViewTS)
	btGoto(t, m, "2")
	btPress(t, m, "enter")
	if !f.has("do:ts_login") || m.modal != btModalLogin {
		t.Fatalf("the login did not start: %v (modal %d)", f.calls, m.modal)
	}
	// Waiting for a link.
	if !strings.Contains(btModalText(m, 120, 32), "Getting a login link") {
		t.Errorf("waiting state = %q", btModalText(m, 120, 32))
	}
	// The link arrives: the QR code and the URL are both offered.
	f.snap.TSS.AuthURL = "https://login.tailscale.com/a/0123456789abcdef"
	m.sync()
	btSend(t, m, btTickMsg(btClock))
	text := btModalText(m, 160, 50)
	if !strings.Contains(text, "login.tailscale.com") {
		t.Errorf("the link is not shown: %q", text)
	}
	// o opens it in a browser and records that it was opened.
	btPress(t, m, "o")
	if !f.has("open:"+f.snap.TSS.AuthURL) || !f.has("do:ts_opened_link") {
		t.Fatalf("o did not open the link: %v", f.calls)
	}
	// r asks for another link.
	f.reset()
	btPress(t, m, "r")
	if !f.has("do:ts_login") {
		t.Fatalf("r did not ask for a new link: %v", f.calls)
	}
	// The node logs in: the pop-up holds for a moment, then closes itself.
	f.snap.TSS.BackendState = "Running"
	f.snap.TSS.LoginName = "user@example.com"
	f.snap.TSS.AuthURL = ""
	m.sync()
	btSend(t, m, btTickMsg(btClock))
	if m.modal != btModalLogin {
		t.Fatal("the pop-up closed before showing that it worked")
	}
	if !strings.Contains(btModalText(m, 120, 32), "Logged in as user@example.com") {
		t.Errorf("success state = %q", btModalText(m, 120, 32))
	}
	later := btClock.Add(2*time.Second + time.Second)
	m.now = func() time.Time { return later }
	btSend(t, m, btTickMsg(later))
	if m.modal != btModalNone {
		t.Errorf("the pop-up did not close (modal %d)", m.modal)
	}
	if !strings.Contains(m.flash, "Logged in to Tailscale as user@example.com") {
		t.Errorf("flash = %q", m.flash)
	}
}

func TestBTLoginEscCancelsTheAttempt(t *testing.T) {
	m, f := newBTTest(t, true)
	f.snap.TSS = tsServiceStatus{Enabled: true, BackendState: "NeedsLogin"}
	m.sync()
	btSize(t, m, 120, 32)
	m.gotoView(btViewTS)
	btGoto(t, m, "2")
	btPress(t, m, "enter")
	f.reset()
	btPress(t, m, "esc")
	if !f.has("do:ts_login_cancel") {
		t.Errorf("Esc did not cancel the login: %v", f.calls)
	}
	if m.modal != btModalNone {
		t.Error("Esc left the pop-up open")
	}
}

func TestBTAuthKeyWarnsWhileLoggedIn(t *testing.T) {
	m, f := newBTTest(t, true)
	btSize(t, m, 120, 32)
	m.gotoView(btViewTS)
	btGoto(t, m, "3")
	btPress(t, m, "enter")
	btType(t, m, "tskey-auth-example")
	btPress(t, m, "enter")
	if m.modal != btModalTyped {
		t.Fatalf("replacing a login did not warn (modal %d)", m.modal)
	}
	btType(t, m, "yes")
	btPress(t, m, "enter")
	if !f.has("set:ts_auth_key_replace=tskey-auth-example") {
		t.Errorf("the key was not saved as a replacement: %v", f.calls)
	}

	// With no login in place it is saved straight away.
	m, f = newBTTest(t, true)
	f.snap.TSS = tsServiceStatus{Enabled: true, BackendState: "NeedsLogin"}
	m.sync()
	btSize(t, m, 120, 32)
	m.gotoView(btViewTS)
	btGoto(t, m, "3")
	btPress(t, m, "enter")
	btType(t, m, "tskey-auth-example")
	btPress(t, m, "enter")
	if !f.has("set:ts_auth_key=tskey-auth-example") {
		t.Errorf("the key was not saved: %v", f.calls)
	}
}

func TestBTDiagnosticToolsOpen(t *testing.T) {
	cases := map[string]struct {
		modal btModalKind
		view  btView
		call  string
	}{
		"1": {modal: btModalDoctor},
		"2": {view: btViewLogs},
		"3": {modal: btModalErrors},
		"4": {view: btViewStreams},
		"5": {call: "do:debug_toggle"},
		"6": {modal: btModalExport},
	}
	for num, exp := range cases {
		m, f := newBTTest(t, true)
		btSize(t, m, 120, 32)
		m.setView(btViewDiag)
		btGoto(t, m, num)
		btPress(t, m, "enter")
		if exp.modal != btModalNone && m.modal != exp.modal {
			t.Errorf("[%s] opened modal %d, want %d", num, m.modal, exp.modal)
		}
		if exp.view != btViewDash && m.view != exp.view {
			t.Errorf("[%s] opened view %d, want %d", num, m.view, exp.view)
		}
		if exp.call != "" && !f.has(exp.call) {
			t.Errorf("[%s] did not record %q: %v", num, exp.call, f.calls)
		}
	}
}

func TestBTExportReportsWhereItWrote(t *testing.T) {
	m, _ := newBTTest(t, true)
	btSize(t, m, 120, 32)
	m.setView(btViewDiag)
	btGoto(t, m, "6")
	btPress(t, m, "enter")
	text := btModalText(m, 120, 32)
	if !strings.Contains(text, "cloudvault-diagnostics.txt") || !strings.Contains(text, "2048 bytes") {
		t.Errorf("the export says = %q", text)
	}
}

func TestBTBackLeavesEveryPage(t *testing.T) {
	for _, view := range []btView{btViewNet, btViewTS, btViewDiag} {
		for _, key := range []string{"esc", "q", "b"} {
			m, _ := newBTTest(t, true)
			btSize(t, m, 120, 32)
			m.setView(view)
			btPress(t, m, key)
			if m.view != btViewDash {
				t.Errorf("%q did not leave %s", key, btViewNames[view])
			}
			if m.quitting {
				t.Errorf("%q quit instead of going back", key)
			}
		}
	}
	// The logs and streams pages go back to diagnostics, not to the dashboard.
	for _, view := range []btView{btViewLogs, btViewStreams} {
		m, _ := newBTTest(t, true)
		btSize(t, m, 120, 32)
		m.setView(btViewDiag)
		m.setView(view)
		btPress(t, m, "enter")
		if m.view != btViewDiag {
			t.Errorf("%s did not return to diagnostics", btViewNames[view])
		}
	}
}

func TestBTScrollingPagesScroll(t *testing.T) {
	m, _ := newBTTest(t, true)
	btSize(t, m, 120, 20)
	m.setView(btViewDiag)
	m.setView(btViewLogs)

	// The log opens live, at the newest line, so there is nothing below it.
	if m.scroll != 0 {
		t.Fatalf("the log opened at offset %d, want the live edge", m.scroll)
	}
	before := btPlain(t, m, 120, 20)
	btPress(t, m, "down", "pgdown")
	if m.scroll != 0 {
		t.Errorf("scrolling past the live edge reached %d", m.scroll)
	}

	// Up walks into older lines.
	btPress(t, m, "up", "up", "up")
	if m.scroll != 3 {
		t.Fatalf("three lines up reached %d, want 3", m.scroll)
	}
	if after := btPlain(t, m, 120, 20); after == before {
		t.Error("scrolling changed nothing on screen")
	}
	btPress(t, m, "down")
	if m.scroll != 2 {
		t.Errorf("one line back down reached %d, want 2", m.scroll)
	}

	// End returns to live, Home reaches the oldest line there is.
	btPress(t, m, "end")
	if m.scroll != 0 {
		t.Errorf("End left the offset at %d", m.scroll)
	}
	btPress(t, m, "home")
	if got, want := m.scroll, m.pageScrollMax(); got != want {
		t.Errorf("Home reached %d, want the oldest at %d", got, want)
	}
	for i := 0; i < 200; i++ {
		btPress(t, m, "up")
	}
	if got, want := m.scroll, m.pageScrollMax(); got != want {
		t.Errorf("scrolling past the oldest line reached %d, want %d", got, want)
	}

	// A page that fits does not scroll at all.
	m.setView(btViewStreams)
	btPress(t, m, "down", "pgdown")
	if m.view == btViewStreams && m.pageScrollMax() == 0 && m.scroll != 0 {
		t.Errorf("a page that fits scrolled to %d", m.scroll)
	}
}

// The log reads newest first: the page opens on the newest line and the
// oldest is only a scroll away, not the other way round.
func TestBTLogsOpenOnTheNewestLine(t *testing.T) {
	m, _ := newBTTest(t, true)
	btSize(t, m, 120, 20)
	m.setView(btViewDiag)
	m.setView(btViewLogs)

	newest, oldest := "(119ms)", "(0ms)"
	live := btPlain(t, m, 120, 20)
	if !strings.Contains(live, newest) {
		t.Error("the log did not open on its newest line")
	}
	if strings.Contains(live, oldest) {
		t.Error("the log opened on its oldest line")
	}
	btPress(t, m, "home")
	top := btPlain(t, m, 120, 20)
	if !strings.Contains(top, oldest) {
		t.Error("Home did not reach the oldest line")
	}
	if strings.Contains(top, newest) {
		t.Error("the newest line is still on screen at the oldest end")
	}
}

// Reading older lines is not interrupted by new ones arriving: the rows stay
// where they are, and only a live view follows the newest line.
func TestBTLogsHoldStillWhileNewLinesArrive(t *testing.T) {
	m, f := newBTTest(t, true)
	btSize(t, m, 120, 20)
	m.setView(btViewDiag)
	m.setView(btViewLogs)
	btRefreshForTest(m) // the baseline row count

	btPress(t, m, "up", "up", "up", "up", "up")
	parked := btPageBody(t, m, 120, 20)
	was := m.scroll

	btAppendLogLines(f, 4, "a")
	btRefreshForTest(m)
	if m.scroll != was+4 {
		t.Errorf("the offset moved to %d, want %d", m.scroll, was+4)
	}
	if now := btPageBody(t, m, 120, 20); now != parked {
		t.Error("new lines moved the view that was being read")
	}

	// Live again: the newest line is what is shown.
	btPress(t, m, "end")
	btAppendLogLines(f, 1, "b")
	btRefreshForTest(m)
	if m.scroll != 0 {
		t.Errorf("a live view scrolled to %d", m.scroll)
	}
	if got := btPlain(t, m, 120, 20); !strings.Contains(got, "new line b1") {
		t.Error("a live view did not follow the newest line")
	}
}

func TestBTInfoPopUpScrolls(t *testing.T) {
	m, _ := newBTTest(t, true)
	btSize(t, m, 120, 24)
	m.setView(btViewDiag)
	btGoto(t, m, "3")
	btPress(t, m, "enter")
	first := btModalText(m, 120, 24)
	btPress(t, m, "down", "down", "pgdown")
	if m.modalScroll == 0 {
		t.Fatal("the pop-up did not scroll")
	}
	if btModalText(m, 120, 24) == first {
		t.Error("scrolling changed nothing in the pop-up")
	}
	btPress(t, m, "enter")
	if m.modal != btModalNone {
		t.Error("Enter did not close the viewer")
	}
}

// The dashboard never captures the mouse: the terminal keeps it, so text can
// be selected by dragging on every page, and no mouse message can arrive.
func TestBTMouseIsLeftToTheTerminal(t *testing.T) {
	m, f := newBTTest(t, true)
	btSize(t, m, 120, 32)
	views := []btView{btViewDash, btViewNet, btViewTS, btViewDiag, btViewLogs, btViewStreams}
	for _, v := range views {
		m.setView(v)
		if mode := m.View().MouseMode; mode != tea.MouseModeNone {
			t.Errorf("view %v asks for mouse mode %v, want none", v, mode)
		}
	}
	m.setView(btViewDash)
	btPress(t, m, "ctrl+q")
	if m.modal != btModalStop {
		t.Fatal("Ctrl+Q did not open the stop pop-up")
	}
	if mode := m.View().MouseMode; mode != tea.MouseModeNone {
		t.Errorf("a pop-up asks for mouse mode %v, want none", mode)
	}
	btPress(t, m, "esc")

	// Mouse messages would only arrive if the mode above were ever set, and
	// nothing acts on one.
	before := btPlain(t, m, 120, 32)
	beforeNum := btCurrent(m).num
	for _, msg := range []tea.Msg{
		tea.MouseClickMsg{X: 5, Y: 8, Button: tea.MouseLeft},
		tea.MouseClickMsg{X: 60, Y: 25, Button: tea.MouseLeft},
		tea.MouseReleaseMsg{X: 60, Y: 25, Button: tea.MouseLeft},
		tea.MouseMotionMsg{X: 61, Y: 26, Button: tea.MouseLeft},
		tea.MouseWheelMsg{Button: tea.MouseWheelUp},
		tea.MouseWheelMsg{Button: tea.MouseWheelDown},
	} {
		btSend(t, m, msg)
	}
	if len(f.mutating()) != 0 {
		t.Errorf("a mouse message ran something: %v", f.mutating())
	}
	if btCurrent(m).num != beforeNum {
		t.Errorf("a mouse message moved the cursor to [%d]", btCurrent(m).num)
	}
	if btPlain(t, m, 120, 32) != before {
		t.Error("a mouse message changed the frame")
	}

	m.setView(btViewDiag)
	m.setView(btViewLogs)
	btSend(t, m, tea.MouseWheelMsg{Button: tea.MouseWheelUp})
	if m.scroll != 0 {
		t.Errorf("a wheel message scrolled the log page to %d", m.scroll)
	}
}

// A long log line is shown whole, over as many rows as it needs: a cut-off
// path or error message is the one thing a log must not do.
func TestBTLogsShowLongLinesWhole(t *testing.T) {
	m, f := newBTTest(t, true)
	long := "15:04:05 ERROR [FS] upload of /home/user/VaultStorage/movies/" +
		"an-extremely-long-file-name-nobody-would-ever-type-by-hand.mkv failed: " +
		"write: no space left on device (507)"
	btAppendLogLine(f, long)
	btRefreshForTest(m)
	m.setView(btViewDiag)
	m.setView(btViewLogs)

	for _, cols := range []int{80, 100, 140} {
		frame := btPlain(t, m, cols, 24)
		if strings.Contains(frame, "…") {
			t.Errorf("at %d cols the log page truncated a line", cols)
		}
		words := strings.Fields(strings.ReplaceAll(long, "-", " "))
		for _, word := range []string{words[0], "an", "mkv", "device", "(507)"} {
			if !strings.Contains(frame, word) {
				t.Errorf("at %d cols %q is missing from the log page", cols, word)
			}
		}
		// The whole path has to be there, even broken over rows.
		flat := strings.ReplaceAll(strings.Join(strings.Fields(frame), ""), "…", "")
		if !strings.Contains(flat, "nobody-would-ever-type-by-hand.mkv") {
			t.Errorf("at %d cols the long name did not survive wrapping", cols)
		}
	}
}

// Everything long scrolls the same way, with the arrow keys the terminal also
// sends for a wheel notch or a two-finger gesture. The live log is anchored
// to the other end and has its own tests above.
func TestBTArrowsScrollEveryLongSurface(t *testing.T) {
	cases := []struct {
		name string
		open func(m *btModel)
		at   func(m *btModel) int
		max  func(m *btModel) int
	}{
		{name: "active streams",
			open: func(m *btModel) { m.setView(btViewDiag); m.setView(btViewStreams) },
			at:   func(m *btModel) int { return m.scroll },
			max:  (*btModel).pageScrollMax},
		{name: "health check",
			open: func(m *btModel) { m.setView(btViewDiag); btGoto(t, m, "1"); btPress(t, m, "enter") },
			at:   func(m *btModel) int { return m.modalScroll },
			max:  (*btModel).modalScrollMax},
		{name: "recent errors",
			open: func(m *btModel) { m.setView(btViewDiag); btGoto(t, m, "3"); btPress(t, m, "enter") },
			at:   func(m *btModel) int { return m.modalScroll },
			max:  (*btModel).modalScrollMax},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m, _ := newBTTest(t, true)
			// Small enough that every one of them has more lines than it
			// can show at once.
			btSize(t, m, 80, 10)
			c.open(m)
			if c.max(m) == 0 {
				t.Fatalf("%s has nothing to scroll", c.name)
			}
			btPress(t, m, "down")
			if c.at(m) != 1 {
				t.Errorf("one line down reached %d, want 1", c.at(m))
			}
			btPress(t, m, "up", "up")
			if c.at(m) != 0 {
				t.Errorf("scrolling back past the top reached %d, want 0", c.at(m))
			}
			btPress(t, m, "pgdown")
			if want := min(10, c.max(m)); c.at(m) != want {
				t.Errorf("a page down reached %d, want %d", c.at(m), want)
			}
			btPress(t, m, "end")
			if c.at(m) != c.max(m) {
				t.Errorf("End reached %d, want %d", c.at(m), c.max(m))
			}
			btPress(t, m, "down", "pgdown")
			if c.at(m) != c.max(m) {
				t.Errorf("scrolling past the end reached %d, want %d", c.at(m), c.max(m))
			}
			btPress(t, m, "home")
			if c.at(m) != 0 {
				t.Errorf("Home reached %d, want 0", c.at(m))
			}
		})
	}

	// A surface with nothing to scroll stays put instead of drifting into
	// empty rows.
	t.Run("short pop-up", func(t *testing.T) {
		m, _ := newBTTest(t, true)
		btSize(t, m, 80, 10)
		m.modal = btModalExport
		if m.modalScrollMax() != 0 {
			t.Skip("the export report is long enough to scroll in this fixture")
		}
		btPress(t, m, "down", "pgdown", "end")
		if m.modalScroll != 0 {
			t.Errorf("a pop-up with nothing to scroll moved to %d", m.modalScroll)
		}
	})
}

func TestBTFlashFadesOnItsOwn(t *testing.T) {
	m, _ := newBTTest(t, true)
	btSize(t, m, 120, 32)
	m.setFlash("something happened", false, btFlashHint)
	if !strings.Contains(btPlain(t, m, 120, 32), "something happened") {
		t.Fatal("the flash is not in the footer")
	}
	later := btClock.Add(btFlashHint + time.Second)
	m.now = func() time.Time { return later }
	btSend(t, m, btTickMsg(later))
	if m.flash != "" {
		t.Errorf("the flash outlived its welcome: %q", m.flash)
	}
}

func TestBTFailureIsReportedNotSwallowed(t *testing.T) {
	m, f := newBTTest(t, true)
	f.doErr[actRestart] = errBTTest
	btSize(t, m, 120, 32)
	btPress(t, m, "r")
	if !strings.HasPrefix(m.flash, "✗") || !strings.Contains(m.flash, errBTTest.Error()) {
		t.Errorf("flash = %q", m.flash)
	}
	if !m.flashBad {
		t.Error("a failure was not marked as one")
	}
	if !strings.Contains(ansi.Strip(strings.Join(btFrameOf(t, m, 120, 32), "\n")), errBTTest.Error()) {
		t.Error("the failure is not on screen")
	}
}

func TestBTDataMessageRefreshesTheSnapshot(t *testing.T) {
	m, f := newBTTest(t, false)
	btSize(t, m, 120, 32)
	if strings.Contains(btPlain(t, m, 120, 32), "● ONLINE") {
		t.Fatal("an empty backend reads as online")
	}
	btPopulate(f)
	_, _ = m.Update(btDataMsg{})
	if !strings.Contains(btPlain(t, m, 120, 32), "● ONLINE") {
		t.Error("new data did not reach the screen")
	}
}

func TestBTUploadWorkersOptionFlow(t *testing.T) {
	m, f := newBTTest(t, true)
	btSize(t, m, 120, 32)

	// Jump to item 18
	btGoto(t, m, "18")
	if got := btCurrent(m).num; got != 18 {
		t.Fatalf("typing 18 landed on [%d], want 18", got)
	}

	// Enter opens the 3-choice Upload Workers modal
	btPress(t, m, "enter")
	if m.modal != btModalUploadWorkers || m.activeModal == nil {
		t.Fatalf("modal = %d, want btModalUploadWorkers", m.modal)
	}

	// Esc cancels and closes without modifying
	btPress(t, m, "esc")
	if m.modal != btModalNone {
		t.Fatalf("esc did not close modal: %d", m.modal)
	}

	// Reopen and test Choice [1]: Evaluate System
	btPress(t, m, "enter")
	btPress(t, m, "1") // Jump to evaluate step
	if m.modal != btModalUploadWorkers || !strings.Contains(btModalText(m, 120, 32), "System Hardware Evaluation") {
		t.Fatalf("expected step 1 for evaluate, got %q", btModalText(m, 120, 32))
	}
	// 'b' or 'esc' goes back to 3-choice menu
	btPress(t, m, "b")
	if !strings.Contains(btModalText(m, 120, 32), "Evaluate System") {
		t.Fatalf("expected step 0 after 'b', got %q", btModalText(m, 120, 32))
	}

	// Test Choice [2]: Auto
	btPress(t, m, "2")
	if !f.has("set:" + setUploadWorkers + "=auto") {
		t.Fatalf("expected set:%s=auto call, calls = %v", setUploadWorkers, f.calls)
	}
	if m.modal != btModalNone {
		t.Fatalf("modal should close after applying auto: %d", m.modal)
	}

	// Reopen and test Choice [3]: Manual Input
	btPress(t, m, "enter")
	btPress(t, m, "3")
	if m.modal != btModalEdit || !strings.Contains(btModalText(m, 120, 32), "Manual Upload Workers") {
		t.Fatalf("modal = %d, want btModalEdit for Manual Upload Workers", m.modal)
	}

	// Enter empty string submits nothing and closes with flash
	btPress(t, m, "enter")
	if m.modal != btModalNone {
		t.Fatalf("empty enter did not close modal: %d", m.modal)
	}
	if !strings.Contains(m.flash, "Nothing was changed") {
		t.Fatalf("expected flash about nothing changed, got %q", m.flash)
	}

	// Reopen manual input and enter invalid text
	btPress(t, m, "enter")
	btPress(t, m, "3")
	btType(t, m, "abc")
	btPress(t, m, "enter")
	if m.modal != btModalEdit || !strings.Contains(btModalText(m, 120, 32), "valid whole number") {
		t.Fatalf("expected error for 'abc', modal=%d, text=%q", m.modal, btModalText(m, 120, 32))
	}

	// Enter 0 (too small)
	btPress(t, m, "esc")
	btPress(t, m, "enter")
	btPress(t, m, "3")
	btType(t, m, "0")
	btPress(t, m, "enter")
	if m.modal != btModalEdit || !strings.Contains(btModalText(m, 120, 32), "at least 1") {
		t.Fatalf("expected 'at least 1' error for 0, got %q", btModalText(m, 120, 32))
	}

	// Enter 9999 (too large)
	btPress(t, m, "esc")
	btPress(t, m, "enter")
	btPress(t, m, "3")
	btType(t, m, "9999")
	btPress(t, m, "enter")
	if m.modal != btModalEdit || !strings.Contains(btModalText(m, 120, 32), "Cannot exceed") {
		t.Fatalf("expected 'Cannot exceed' error for 9999, got %q", btModalText(m, 120, 32))
	}

	// Enter valid value (1)
	btPress(t, m, "esc")
	btPress(t, m, "enter")
	btPress(t, m, "3")
	btType(t, m, "1")
	btPress(t, m, "enter")
	if !f.has("set:" + setUploadWorkers + "=1") {
		t.Fatalf("expected set:%s=1 call, calls = %v", setUploadWorkers, f.calls)
	}
}

func TestBTThemePageAndSectionGapSlider(t *testing.T) {
	origTerm, origPage, origPad, origGap, origOpt := btTerminalPageGap, btPageSectionGap, btSectionPadding, btSectionGap, btSectionOptionGap
	t.Cleanup(func() {
		btTerminalPageGap = origTerm
		btPageSectionGap = origPage
		btSectionPadding = origPad
		btSectionGap = origGap
		btSectionOptionGap = origOpt
	})
	btTerminalPageGap = btTerminalPageGapDefault
	btPageSectionGap = btPageSectionGapDefault
	btSectionPadding = btSectionGapDefault
	btSectionGap = btSectionGapDefault
	btSectionOptionGap = btSectionOptionGapDefault

	m, f := newBTTest(t, true)
	btSize(t, m, 120, 32)

	// Jump to [19] Section Gap on Page 3 (Theme)
	btGoto(t, m, "19")
	if m.dashPage != btDashTheme {
		t.Fatalf("typing 19 did not switch to Theme page, got %d", m.dashPage)
	}
	if got := btCurrent(m).num; got != 19 {
		t.Fatalf("typing 19 landed on [%d], want [19]", got)
	}
	plainTheme := btPlain(t, m, 120, 32)
	for _, want := range []string{"Theme", "Section Gap", "[19]", "[2 spaces]", "[2 options]", "Color Theme", "[20]"} {
		if !strings.Contains(plainTheme, want) {
			t.Errorf("theme page missing %q: %s", want, plainTheme)
		}
	}

	// Press Enter to open the 4-option spacing pop-up (Step 0)
	btPress(t, m, "enter")
	if m.modal != btModalSectionGap || m.activeModal == nil {
		t.Fatalf("enter on [19] did not open section gap modal, got %d", m.modal)
	}
	step0Txt := btModalText(m, 120, 32)
	for _, want := range []string{
		"Space Between Terminal and Page",
		"Space Between Page and Section",
		"Space Between Sections",
		"Space Between Section and Option",
	} {
		if !strings.Contains(step0Txt, want) {
			t.Errorf("step 0 menu missing %q: %s", want, step0Txt)
		}
	}

	// Select [3] Space Between Sections to open its slider (0..10, default 2)
	btPress(t, m, "3")
	modalTxt := btModalText(m, 120, 32)
	for _, want := range []string{"Space Between Sections", "0 (min)", "10 (max)", "Selected: 2 spaces (default)", "Slide", "Save", "Cancel"} {
		if !strings.Contains(modalTxt, want) {
			t.Errorf("slider modal missing %q: %s", want, modalTxt)
		}
	}

	// Test sliding right and clamping at max (10)
	btPress(t, m, "right", "right")
	if !strings.Contains(btModalText(m, 120, 32), "Selected: 4 spaces") {
		t.Fatalf("after 2 rights want 4 spaces, got %q", btModalText(m, 120, 32))
	}
	btPress(t, m, "end")
	if !strings.Contains(btModalText(m, 120, 32), "Selected: 10 spaces (maximum)") {
		t.Fatalf("after end want 10 spaces, got %q", btModalText(m, 120, 32))
	}
	btPress(t, m, "right") // cannot exceed max
	if !strings.Contains(btModalText(m, 120, 32), "Selected: 10 spaces (maximum)") {
		t.Fatalf("exceeded max: %q", btModalText(m, 120, 32))
	}

	// Test sliding left and clamping at min (0)
	btPress(t, m, "home")
	if !strings.Contains(btModalText(m, 120, 32), "Selected: 0 spaces (panels touch)") {
		t.Fatalf("after home want 0 spaces, got %q", btModalText(m, 120, 32))
	}
	btPress(t, m, "left") // cannot go below min
	if !strings.Contains(btModalText(m, 120, 32), "Selected: 0 spaces (panels touch)") {
		t.Fatalf("went below min: %q", btModalText(m, 120, 32))
	}

	// Test reset key 'r' returns to default (2)
	btPress(t, m, "r")
	if !strings.Contains(btModalText(m, 120, 32), "Selected: 2 spaces (default)") {
		t.Fatalf("after 'r' want 2 spaces, got %q", btModalText(m, 120, 32))
	}

	// Test 'b' returns to Step 0 (the 4-option menu)
	btPress(t, m, "b")
	if !strings.Contains(btModalText(m, 120, 32), "Space Between Terminal and Page") {
		t.Fatalf("pressing 'b' did not return to 4-option menu: %q", btModalText(m, 120, 32))
	}

	// Esc cancels without saving
	btPress(t, m, "3", "right", "right", "esc")
	if m.modal != btModalNone {
		t.Fatalf("esc did not close modal: %d", m.modal)
	}
	if len(f.mutating()) != 0 {
		t.Fatalf("esc mutated backend: %v", f.mutating())
	}

	// Reopen [19], choose [3] Space Between Sections, slide to 4, and press Enter to save
	btPress(t, m, "enter", "3", "right", "right", "enter")
	if m.modal != btModalNone {
		t.Fatalf("enter did not close modal: %d", m.modal)
	}
	if !f.has("set:" + setSectionGap + "=4") {
		t.Fatalf("expected set:%s=4, got %v", setSectionGap, f.calls)
	}
	if !strings.Contains(btPlain(t, m, 120, 32), "[4 spaces]") {
		t.Errorf("theme badge did not update to [4 spaces]")
	}

	// Switch to Monitor page and verify the dashboard layout immediately reflects the 4-space section gap
	m.dashPage = btDashMonitor
	frameMon := btFrameOf(t, m, 100, 20)
	btAssertFrame(t, frameMon, 100, 20, "monitor after saving gap 4")
	if plain := ansi.Strip(strings.Join(frameMon, "\n")); !strings.Contains(plain, "╮    ╭") {
		t.Errorf("monitor page did not update to 4-space gap:\n%s", plain)
	}

	// Test [1] Space Between Terminal and Page (0..6, 4 directions): set to 2 spaces
	btGoto(t, m, "19")
	btPress(t, m, "enter", "1", "right", "right", "enter")
	if !f.has("set:" + setTerminalPageGap + "=2") {
		t.Fatalf("expected set:%s=2, got %v", setTerminalPageGap, f.calls)
	}
	frameTermGap := btFrameOf(t, m, 100, 30)
	btAssertFrame(t, frameTermGap, 100, 30, "theme after saving terminal_page_gap 2")
	// Top 2 rows and bottom 2 rows are blank (2 spaces from top and bottom)
	if strings.TrimSpace(ansi.Strip(frameTermGap[0])) != "" || strings.TrimSpace(ansi.Strip(frameTermGap[1])) != "" {
		t.Errorf("expected top 2 rows to be blank for terminal_page_gap=2, got %q / %q", ansi.Strip(frameTermGap[0]), ansi.Strip(frameTermGap[1]))
	}
	if strings.TrimSpace(ansi.Strip(frameTermGap[28])) != "" || strings.TrimSpace(ansi.Strip(frameTermGap[29])) != "" {
		t.Errorf("expected bottom 2 rows to be blank for terminal_page_gap=2, got %q / %q", ansi.Strip(frameTermGap[28]), ansi.Strip(frameTermGap[29]))
	}
	// Row 2 is the header with 2 spaces on left and 2 spaces on right
	if !strings.HasPrefix(ansi.Strip(frameTermGap[2]), "  ╭") || !strings.HasSuffix(ansi.Strip(frameTermGap[2]), "╮  ") {
		t.Errorf("expected 2-space left and right terminal margin on header row 2, got %q", ansi.Strip(frameTermGap[2]))
	}

	// Test [2] Space Between Page and Section (0..6, 4 directions): set to 2 spaces
	btPress(t, m, "enter", "2", "2", "enter")
	if !f.has("set:" + setPageSectionGap + "=2") {
		t.Fatalf("expected set:%s=2, got %v", setPageSectionGap, f.calls)
	}
	framePageSecGap := btFrameOf(t, m, 100, 30)
	btAssertFrame(t, framePageSecGap, 100, 30, "theme after saving page_section_gap 2")
	// Rows 0..1: terminal top margin (2), Row 2: header, Row 3: tabBar, Rows 4..5: page-to-section top gap (2), Row 6: section top border
	if strings.TrimSpace(ansi.Strip(framePageSecGap[4])) != "" || strings.TrimSpace(ansi.Strip(framePageSecGap[5])) != "" {
		t.Errorf("expected rows 4..5 to be blank for page_section_gap=2 top padding, got %q / %q", ansi.Strip(framePageSecGap[4]), ansi.Strip(framePageSecGap[5]))
	}
	// Row 27 is footer; rows 25..26 are page-to-section bottom gap (2)
	if strings.TrimSpace(ansi.Strip(framePageSecGap[25])) != "" || strings.TrimSpace(ansi.Strip(framePageSecGap[26])) != "" {
		t.Errorf("expected rows 25..26 to be blank for page_section_gap=2 bottom padding, got %q / %q", ansi.Strip(framePageSecGap[25]), ansi.Strip(framePageSecGap[26]))
	}
	// Row 6 is section top border: 2 terminal left + 2 page-section left = 4 spaces on left and right
	if !strings.HasPrefix(ansi.Strip(framePageSecGap[6]), "    ╭") || !strings.HasSuffix(ansi.Strip(framePageSecGap[6]), "╮    ") {
		t.Errorf("expected 4-space total left and right inset on section row 6, got %q", ansi.Strip(framePageSecGap[6]))
	}

	// Test [4] Space Between Section and Option (0..6, 4 directions): set to 2 spaces
	btPress(t, m, "enter", "4", "2", "enter")
	if !f.has("set:" + setSectionOptionGap + "=2") {
		t.Fatalf("expected set:%s=2, got %v", setSectionOptionGap, f.calls)
	}
	frameOptGap := btFrameOf(t, m, 100, 30)
	btAssertFrame(t, frameOptGap, 100, 30, "theme after saving section_option_gap 2")
	// Row 6 is section top border; rows 7..8 have 2 blank lines inside the section; row 9 has option [19] indented by 2 extra spaces
	if strings.Contains(ansi.Strip(frameOptGap[7]), "[19]") || strings.Contains(ansi.Strip(frameOptGap[8]), "[19]") {
		t.Errorf("expected 2 blank rows inside section top before [19], got %q / %q", ansi.Strip(frameOptGap[7]), ansi.Strip(frameOptGap[8]))
	}
	if !strings.Contains(ansi.Strip(frameOptGap[9]), "│   ❯ [19]") { // 1 panel space + 2 option spaces = 3 spaces before ❯
		t.Errorf("expected 2 extra spaces from top and left inside section on row 9, got %q", ansi.Strip(frameOptGap[9]))
	}
}

func TestBTThemePageAndColorThemeModal(t *testing.T) {
	m, f := newBTTest(t, true)
	t.Cleanup(func() {
		m.SetColorPalette("default")
	})
	btSize(t, m, 120, 32)

	// Jump to [20] Color Theme on Page 3 (Theme)
	btGoto(t, m, "20")
	if m.dashPage != btDashTheme {
		t.Fatalf("typing 20 did not switch to Theme page, got %d", m.dashPage)
	}
	if got := btCurrent(m).num; got != 20 {
		t.Fatalf("typing 20 landed on [%d], want [20]", got)
	}

	// Press Enter to open the Color Theme modal
	btPress(t, m, "enter")
	if m.modal != btModalColorTheme || m.activeModal == nil {
		t.Fatalf("enter on [20] did not open color theme modal, got %d", m.modal)
	}

	modalTxt := btModalText(m, 120, 32)
	for _, want := range []string{
		"Color Theme & Palette",
		"Catppuccin Mocha",
		"Dracula",
		"Nord",
		"CloudVault Teal",
	} {
		if !strings.Contains(modalTxt, want) {
			t.Errorf("color theme modal missing %q: %s", want, modalTxt)
		}
	}

	// Test Esc cancellation: modal closes without changing setting
	btPress(t, m, "esc")
	if m.modal != btModalNone {
		t.Fatalf("esc did not close modal: %d", m.modal)
	}

	// Reopen [20] and press 2 to select Dracula
	btGoto(t, m, "20")
	btPress(t, m, "enter", "2")
	if m.modal != btModalNone {
		t.Fatalf("pressing 2 did not close modal: %d", m.modal)
	}
	if !f.has("set:" + setColorPalette + "=dracula") {
		t.Fatalf("expected set:%s=dracula call, calls = %v", setColorPalette, f.calls)
	}
	if got := m.ColorPalette(); got != "dracula" {
		t.Errorf("m.ColorPalette() = %q, want 'dracula'", got)
	}
	if !strings.Contains(btPlain(t, m, 120, 32), "[Dracula]") {
		t.Errorf("theme badge did not update to [Dracula]")
	}

	// Reopen [20] and press 3 to select Nord
	btPress(t, m, "enter", "3")
	if !f.has("set:" + setColorPalette + "=nord") {
		t.Fatalf("expected set:%s=nord call, calls = %v", setColorPalette, f.calls)
	}
	if got := m.ColorPalette(); got != "nord" {
		t.Errorf("m.ColorPalette() = %q, want 'nord'", got)
	}
	if !strings.Contains(btPlain(t, m, 120, 32), "[Nord]") {
		t.Errorf("theme badge did not update to [Nord]")
	}

	// Reopen [20] and press 1 to select Catppuccin Mocha
	btPress(t, m, "enter", "1")
	if !f.has("set:" + setColorPalette + "=catppuccin") {
		t.Fatalf("expected set:%s=catppuccin call, calls = %v", setColorPalette, f.calls)
	}
	if got := m.ColorPalette(); got != "catppuccin" {
		t.Errorf("m.ColorPalette() = %q, want 'catppuccin'", got)
	}
	if !strings.Contains(btPlain(t, m, 120, 32), "[Catppuccin Mocha]") {
		t.Errorf("theme badge did not update to [Catppuccin Mocha]")
	}
}

func TestBTRefreshRateAdjustKeys(t *testing.T) {
	m, _ := newBTTest(t, true)

	// Initial default should be 1000ms (1s)
	if got := m.RefreshInterval(); got != 1000*time.Millisecond {
		t.Fatalf("initial RefreshInterval = %v, want 1000ms", got)
	}

	// Press "+" to increase refresh rate (decrease interval to 500ms)
	btPress(t, m, "+")
	if got := m.RefreshInterval(); got != 500*time.Millisecond {
		t.Fatalf("after '+', RefreshInterval = %v, want 500ms", got)
	}
	if !strings.Contains(m.flash, "2/s (500ms)") {
		t.Errorf("flash message after '+': %q", m.flash)
	}

	// Press "+" all the way to fastest (100ms)
	btPress(t, m, "+", "+")
	if got := m.RefreshInterval(); got != 100*time.Millisecond {
		t.Fatalf("after faster '+', RefreshInterval = %v, want 100ms", got)
	}

	// Press "+" again at boundary (already fastest)
	btPress(t, m, "+")
	if got := m.RefreshInterval(); got != 100*time.Millisecond {
		t.Fatalf("after boundary '+', RefreshInterval = %v, want 100ms", got)
	}
	if !strings.Contains(m.flash, "fastest") {
		t.Errorf("boundary flash message after '+': %q", m.flash)
	}

	// Also verify unshifted "=" works for increase
	m.SetRefreshInterval(500 * time.Millisecond)
	btPress(t, m, "=")
	if got := m.RefreshInterval(); got != 250*time.Millisecond {
		t.Fatalf("after '=', RefreshInterval = %v, want 250ms", got)
	}

	// Press "-" to decrease refresh rate
	m.SetRefreshInterval(1000 * time.Millisecond)
	btPress(t, m, "-")
	if got := m.RefreshInterval(); got != 2000*time.Millisecond {
		t.Fatalf("after '-', RefreshInterval = %v, want 2000ms", got)
	}
	if !strings.Contains(m.flash, "0.5/s (2.0s)") {
		t.Errorf("flash message after '-': %q", m.flash)
	}

	// Press "-" all the way down to slowest (5000ms)
	btPress(t, m, "-")
	if got := m.RefreshInterval(); got != 5000*time.Millisecond {
		t.Fatalf("after multiple '-', RefreshInterval = %v, want 5000ms", got)
	}

	// Press "-" again at boundary (already slowest)
	btPress(t, m, "-")
	if got := m.RefreshInterval(); got != 5000*time.Millisecond {
		t.Fatalf("after boundary '-', RefreshInterval = %v, want 5000ms", got)
	}
	if !strings.Contains(m.flash, "slowest") {
		t.Errorf("boundary flash message after '-': %q", m.flash)
	}
}
