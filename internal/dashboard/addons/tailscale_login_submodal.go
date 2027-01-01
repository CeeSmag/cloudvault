package addons

import (
	"cmp"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/CeeSmag/dashygotui"
	"github.com/CeeSmag/dashygotui/modal"
	"github.com/CeeSmag/dashygotui/text"

	"cloudvault/internal/dashboard"
)

// Log In With QR Code or URL: starts an interactive login and shows its
// progress. Closing the pop-up lets the login go on: the row says that it waits,
// and opening it shows the URL again. A login that replaces another asks first.
var tailscaleLoginSubmodal = dashboard.Option{
	ID: "tailscale.login", Label: "Log In With QR Code or URL",
	Help: "Shows the Tailscale login URL, also as a QR code. Open it, log in and authorize this node. A Tailscale account is free.",
	Status: func(s dashboard.State) dashygotui.Status {
		switch {
		case tailscaleLoginWaits(s):
			return dashygotui.Status{Tone: dashygotui.ToneWarn, Text: "Login pending"}
		case s.Snap.Tailscale.LoggedIn:
			return dashygotui.Status{Tone: dashygotui.ToneGood, Text: "Logged in"}
		}
		return dashygotui.Status{Tone: dashygotui.ToneInfo, Text: "Not logged in"}
	},
	Ask: func(c *dashboard.Ctx) dashboard.Modal {
		ts := c.State().Snap.Tailscale
		if ts.Err != "" || !ts.LoggedIn || tailscaleLoginWaits(c.State()) {
			return nil
		}
		return &modal.Typed[dashboard.State]{
			Title: "Already Logged In",
			Lines: []string{
				"This node is logged in as " + cmp.Or(ts.Service.LoginName, "an unknown user") + ".",
				"",
				"A new login replaces the current node identity. Remote access is down until the new node is authorized, and the hostname and URL may change, for example to " + ts.Hostname + "-1.",
				"",
				"Press Esc to keep the current login.",
			},
			Word: "yes", Prompt: "Type yes and press Enter:",
		}
	},
	Run: func(c *dashboard.Ctx) tea.Cmd {
		s := c.State()
		if s.Snap.Tailscale.Err != "" {
			c.FlashError(text.OneLine(s.Snap.Tailscale.Err))
			return nil
		}
		login, begun := s.Tailscale.Login, !s.Snap.Tailscale.LoggedIn
		if !begun {
			login = s.Tailscale.LoginAgain
		}
		// The server has the login that is replaced until it begins, so that one does not count.
		done := func(c *dashboard.Ctx) bool {
			ts, waits := c.State().Snap.Tailscale, tailscaleLoginWaits(c.State())
			begun = begun || waits || !ts.LoggedIn && ts.Err == ""
			return ts.LoggedIn && begun && !waits
		}
		start := func(c *dashboard.Ctx) tea.Cmd {
			return c.RunTask("ts_login", "Requesting a login URL from Tailscale...", login)
		}
		c.OpenModal(&modal.Notice[dashboard.State]{
			Content: func(c *dashboard.Ctx, inner int) (title, badge string, lines []string) {
				return "Log In to Tailscale", "", text.Wrap(tailscaleLoginSays(c, done(c)), inner)
			},
			Link: func(c *dashboard.Ctx) string { return c.State().Snap.Tailscale.Service.AuthURL },
			Keys: func(c *dashboard.Ctx) (keys []dashboard.Shortcut) {
				if s := c.State(); s.Snap.Service.Desktop && s.Snap.Tailscale.Service.AuthURL != "" {
					keys = append(keys, dashboard.Shortcut{Key: "o", Label: "Open in browser", Run: func(c *dashboard.Ctx) tea.Cmd {
						return c.RunTask("ts_open_link", "Opening the login URL...", c.State().Tailscale.OpenLoginLink)
					}})
				}
				if !done(c) { // another URL would throw the new login away
					keys = append(keys, dashboard.Shortcut{Key: "r", Label: "New URL", Run: start})
				}
				return keys
			},
		})
		if tailscaleLoginWaits(s) {
			return nil
		}
		return start(c)
	},
}

// tailscaleLoginWaits reports whether a login waits for somebody to approve it.
func tailscaleLoginWaits(s dashboard.State) bool {
	return s.Snap.Tailscale.Service.LoginActive || s.Snap.Tailscale.Service.AuthURL != ""
}

// tailscaleLoginSays is how far the login is.
func tailscaleLoginSays(c *dashboard.Ctx, done bool) string {
	th, ts := c.Theme(), c.State().Snap.Tailscale
	svc, failed := ts.Service, ts.Service.LoginError
	if err := c.Task("ts_login").Err; failed == "" && err != nil {
		failed = err.Error() // the server could not be asked
	}
	switch {
	case done:
		return th.Green.Render(th.G.Check + " Logged in as " + cmp.Or(svc.LoginName, "an unknown user"))
	case ts.Err != "":
		return th.Amber.Render("Waiting for the server... (" + text.OneLine(c.State().Named(c, ts.Err)) + ")")
	case svc.BackendState == "NeedsMachineAuth":
		return th.Orange.Render("Logged in. Waiting for device approval by the tailnet administrator...")
	case svc.AuthURL != "":
		return "Open this URL on any device, log in and authorize this node:"
	case failed != "" && !svc.LoginActive:
		return th.Red.Render(th.G.Cross + " " + strings.TrimSuffix(text.OneLine(failed), ".") + ". Press r to retry.")
	}
	return "Requesting a login URL from Tailscale. This usually takes 5 to 10 seconds."
}
