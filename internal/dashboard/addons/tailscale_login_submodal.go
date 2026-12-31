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

// Log In With a Phone or Browser: starts an interactive login and shows its
// progress. Closing the pop-up lets the login go on: the row says that it waits,
// and opening it shows the link again. A login that replaces another asks first.
var tailscaleLoginSubmodal = dashboard.Option{
	ID: "tailscale.login", Label: "Log In With a Phone or Browser",
	Help: "Shows a QR code and a link. Open one of them, log in to Tailscale (an account is free) and approve this server.",
	Status: func(s dashboard.State) dashygotui.Status {
		switch {
		case tailscaleLoginWaits(s):
			return dashygotui.Status{Tone: dashygotui.ToneWarn, Text: "Waits for you"}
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
				"This server is logged in as " + cmp.Or(ts.Service.LoginName, "an account") + ".",
				"",
				"Another login throws that one away: remote access is lost until you have approved the new one, and your cloud may then have another name and address, such as " + ts.Hostname + "-1.",
				"",
				"Nothing changes if you press Esc.",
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
			return c.RunTask("ts_login", "Asking Tailscale for a login link...", login)
		}
		c.OpenModal(&modal.Notice[dashboard.State]{
			Content: func(c *dashboard.Ctx, inner int) (title, badge string, lines []string) {
				return "Log In to Tailscale", "", text.Wrap(tailscaleLoginSays(c, done(c)), inner)
			},
			Link: func(c *dashboard.Ctx) string { return c.State().Snap.Tailscale.Service.AuthURL },
			Keys: func(c *dashboard.Ctx) (keys []dashboard.Shortcut) {
				if s := c.State(); s.Snap.Service.Desktop && s.Snap.Tailscale.Service.AuthURL != "" {
					keys = append(keys, dashboard.Shortcut{Key: "o", Label: "Open in browser", Run: func(c *dashboard.Ctx) tea.Cmd {
						return c.RunTask("ts_open_link", "Opening the login link...", c.State().Tailscale.OpenLoginLink)
					}})
				}
				if !done(c) { // another link would throw the new login away
					keys = append(keys, dashboard.Shortcut{Key: "r", Label: "New link", Run: start})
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
		return th.Green.Render(th.G.Check + " Logged in as " + cmp.Or(svc.LoginName, "an account"))
	case ts.Err != "":
		return th.Amber.Render("Waiting for your cloud... (" + text.OneLine(c.State().Named(c, ts.Err)) + ")")
	case svc.BackendState == "NeedsMachineAuth":
		return th.Orange.Render("Logged in. Now the administrator of the account has to approve this server...")
	case svc.AuthURL != "":
		return "Open this on your phone or here, then approve this server:"
	case failed != "" && !svc.LoginActive:
		return th.Red.Render(th.G.Cross + " " + strings.TrimSuffix(text.OneLine(failed), ".") + ". Press r to try again.")
	}
	return "Getting a login link from Tailscale. This usually takes 5 to 10 seconds."
}
