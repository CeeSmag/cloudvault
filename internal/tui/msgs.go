package tui

// Messages and commands.
//
// Nothing in this file touches the model: a command captures the backend and
// plain values, does its work on its own goroutine and returns a message.
// That is what keeps a pointer model race-free - every state change happens
// in Update, on the Bubble Tea loop.

import (
	"time"

	tea "charm.land/bubbletea/v2"
)

// btFrameInterval is how often the dashboard wakes up on its own. It only has
// to be fast enough for a one-second clock and a moving spinner; everything
// else arrives as a message when it happens.
const btFrameInterval = 250 * time.Millisecond

// btTickMsg is the periodic wake-up: clock, spinner, flash expiry and the
// Tailscale login state machine all hang off it.
type btTickMsg time.Time

// btDataMsg says the collectors published a new snapshot.
type btDataMsg struct{}

// btResultMsg is the answer to one backend request. The token identifies the
// request so a late answer cannot write into a pop-up the user already closed.
type btResultMsg struct {
	token int
	kind  string // "do" or "set"
	tag   string // the action or setting key
	text  string // what to show in the footer
	err   error
}

// btExportMsg carries the finished diagnostic report.
type btExportMsg struct{ res exportResult }

// btSudoMsg is the result of asking for administrator rights, carrying the
// action that was waiting for them.
type btSudoMsg struct {
	action string
	arg    string
	err    error
}

// btJournalMsg says the live journal viewer has exited.
type btJournalMsg struct{}

// btTickCmd schedules the next wake-up.
func btTickCmd(d time.Duration) tea.Cmd {
	return tea.Tick(d, func(t time.Time) tea.Msg { return btTickMsg(t) })
}

// btWaitUpdated turns the backend's "something changed" channel into a
// message. It is re-armed on every btDataMsg; done lets it stop when the
// dashboard exits instead of blocking a goroutine for the rest of the process.
func btWaitUpdated(b dashBackend, done <-chan struct{}) tea.Cmd {
	return func() tea.Msg {
		select {
		case <-b.Updated():
			return btDataMsg{}
		case <-done:
			return nil
		}
	}
}

// btDoCmd runs one backend action.
func btDoCmd(b dashBackend, token int, action, arg string) tea.Cmd {
	return func() tea.Msg {
		text, err := b.Do(action, arg)
		return btResultMsg{token: token, kind: "do", tag: action, text: text, err: err}
	}
}

// btTaskCmd runs an ad-hoc background task function with a snapshot of the current Config.
func btTaskCmd(b dashBackend, token int, tag string, fn func(Config) (string, error)) tea.Cmd {
	return func() tea.Msg {
		text, err := fn(b.Config())
		return btResultMsg{token: token, kind: "do", tag: tag, text: text, err: err}
	}
}

// btSetCmd saves one setting.
func btSetCmd(b dashBackend, token int, key, value string) tea.Cmd {
	return func() tea.Msg {
		text, err := b.SetConfig(key, value)
		return btResultMsg{token: token, kind: "set", tag: key, text: text, err: err}
	}
}

// btExportCmd writes the diagnostic report to the user's home folder.
func btExportCmd(b dashBackend) tea.Cmd {
	return func() tea.Msg { return btExportMsg{res: b.ExportReport()} }
}

// btRefreshCmd re-reads the config and kicks the probes.
func btRefreshCmd(b dashBackend) tea.Cmd {
	return func() tea.Msg {
		b.Refresh()
		return btDataMsg{}
	}
}

// btOpenURLCmd opens a URL in the desktop browser.
func btOpenURLCmd(b dashBackend, url string) tea.Cmd {
	return func() tea.Msg {
		if err := b.OpenURL(url); err != nil {
			return btResultMsg{kind: "do", tag: "open_url", err: err}
		}
		return btResultMsg{kind: "do", tag: "open_url", text: "Opened the link in the browser."}
	}
}
