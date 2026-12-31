package addons

import (
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/CeeSmag/dashygotui"
	"github.com/CeeSmag/dashygotui/modal"
	"github.com/CeeSmag/dashygotui/panel"
	"github.com/CeeSmag/dashygotui/text"

	"cloudvault/internal/dashboard"
)

// Log In (QR code or web link): starts an interactive login and shows its
// progress live: the QR code and link to approve, then who is logged in. A
// login that replaces the current one asks first.
var tailscaleLoginSubmodal = dashboard.Option{
	Label: "Log In (QR code or web link)",
	Badge: func(c *dashboard.Ctx) string {
		th, ts := c.Theme(), c.State().Snap.Tailscale
		switch {
		case ts.LoggedIn:
			return th.Green.Render("[logged in " + th.G.Check + "]")
		case ts.Service.LoginActive || ts.Service.AuthURL != "":
			return th.Orange.Render("[waiting for approval]")
		}
		return th.Amber.Render("[log in]")
	},
	Run: func(c *dashboard.Ctx) tea.Cmd {
		ts := c.State().Snap.Tailscale
		if ts.Err != "" {
			c.FlashError(text.OneLine(ts.Err))
			return nil
		}
		if !ts.LoggedIn {
			return tailscaleLoginStart(c, false)
		}
		who, tailnet := ts.Service.LoginName, ts.Service.Tailnet
		if who == "" {
			who = "an account"
		}
		if tailnet == "" {
			tailnet = "your tailnet"
		}
		c.OpenModal(&modal.Typed[dashboard.State]{
			Title: "Already logged in",
			Lines: []string{
				"This server is logged in as " + who + " on " + tailnet + ".",
				"",
				"Logging in again deletes the identity it uses now, so:",
				"- VaultDrive clients lose remote access until the new login is approved.",
				"- The device may come back under a new name, such as " + ts.Hostname + "-1.",
				"",
				"Nothing changes if you cancel.",
			},
			Word:      "yes",
			Prompt:    "Type yes to continue, Esc cancels:",
			OnConfirm: func(c *dashboard.Ctx) tea.Cmd { return tailscaleLoginStart(c, true) },
		})
		return nil
	},
}

// tailscaleLoginStart opens the login pop-up and asks the server for a link.
func tailscaleLoginStart(c *dashboard.Ctx, force bool) tea.Cmd {
	c.OpenModal(&tailscaleLoginModal{force: force, started: c.Now()})
	return tailscaleLoginRequest(c, force)
}

// tailscaleLoginRequest asks the server for a (new) login link.
func tailscaleLoginRequest(c *dashboard.Ctx, force bool) tea.Cmd {
	ts := c.State().Tailscale
	if force {
		return c.RunTask("ts_login", "Asking Tailscale for a login link...", ts.LoginAgain)
	}
	return c.RunTask("ts_login", "Asking Tailscale for a login link...", ts.Login)
}

// tailscaleLoginModal shows the login's progress from the snapshot.
type tailscaleLoginModal struct {
	force   bool // it replaces a login
	begun   bool // the server was seen without the login that is replaced
	started time.Time
	note    string
	failed  string // why the server could not be asked for a link
}

// isDone reports whether the login that was asked for is there. The server has
// the one that is replaced until it begins, so that one does not count.
func (m *tailscaleLoginModal) isDone(c *dashboard.Ctx) bool {
	ts := c.State().Snap.Tailscale
	waiting := ts.Service.AuthURL != "" || ts.Service.LoginActive
	m.begun = m.begun || waiting || !ts.LoggedIn && ts.Err == ""
	return ts.LoggedIn && (!m.force || m.begun && !waiting)
}

// OnResult implements dashygotui.ResultModal: it notes whether the server could
// be asked for a link. The footer shows the result as well.
func (m *tailscaleLoginModal) OnResult(_ *dashboard.Ctx, r dashygotui.TaskResult) (bool, tea.Cmd) {
	if r.Tag == "ts_login" && r.Err != nil {
		m.failed = text.OneLine(r.Err.Error())
	}
	return false, nil
}

// HandleKey implements dashygotui.Modal: Esc closes (cancelling a login that
// is not done), r asks for a new link until there is a login, o opens the link
// in the browser.
func (m *tailscaleLoginModal) HandleKey(c *dashboard.Ctx, msg tea.KeyPressMsg) tea.Cmd {
	s := c.State()
	switch strings.ToLower(msg.String()) {
	case "esc", "q":
		c.CloseModal()
		if m.isDone(c) {
			return nil
		}
		return c.RunTask("ts_login_cancel", "Cancelling the login...", s.Tailscale.CancelLogin)
	case "r":
		if m.isDone(c) {
			return nil // another link would throw the new login away
		}
		m.note, m.failed, m.started = "Requested a new link.", "", c.Now()
		return tailscaleLoginRequest(c, m.force)
	case "o":
		if s.Snap.Tailscale.Service.AuthURL == "" || !s.Snap.Service.Desktop {
			return nil
		}
		m.note = "Opened the link in the browser."
		return c.RunTask("ts_open_link", "Opening the login link...", s.Tailscale.OpenLoginLink)
	}
	return nil
}

// Render implements dashygotui.Modal.
func (m *tailscaleLoginModal) Render(c *dashboard.Ctx, size dashygotui.Size) []string {
	th, s := c.Theme(), c.State().Snap
	ts := s.Tailscale
	w := min(70, size.Cols-4)
	if w < 30 {
		w = size.Cols
	}
	inner := max(w-4, 1)
	title := "Tailscale Login"
	if m.force {
		title += " - replaces the current login"
	}

	done := m.isDone(c)
	body := m.renderLoginBody(c, done, inner, size.Rows)
	if m.note != "" {
		body = append(body, "", th.Muted.Render(m.note))
	}
	keys := th.Key.Render("Esc") + " Cancel  " + th.Key.Render("r") + " New link"
	switch {
	case done:
		keys = th.Key.Render("Esc") + " Close"
	case s.Service.Desktop && ts.Service.AuthURL != "":
		keys += "  " + th.Key.Render("o") + " Open in browser"
	}
	body = append(body, "", keys)
	return panel.ClipHeight(panel.Panel(th, title, "", "", w, len(body)+2, body), size.Rows)
}

func (m *tailscaleLoginModal) renderLoginBody(c *dashboard.Ctx, done bool, inner, rows int) []string {
	th, ts := c.Theme(), c.State().Snap.Tailscale
	wrap := func(style func(...string) string, line string) []string { return text.Wrap(style(line), inner) }
	switch {
	case done:
		who := ts.Service.LoginName
		if who == "" {
			who = "this tailnet"
		}
		lines := []string{th.Green.Render(th.G.Check + " Logged in as " + who)}
		if ts.Service.IP != "" {
			lines = append(lines, th.Muted.Render("IP "+ts.Service.IP+" "+th.G.Dot+" "+ts.Mesh.ServeURL))
		}
		return lines
	case ts.Err != "":
		return wrap(th.Amber.Render, "Checking the service... ("+text.OneLine(ts.Err)+")")
	case ts.Service.LoginError != "" && !ts.Service.LoginActive:
		return append(wrap(th.Red.Render, th.G.Cross+" "+text.OneLine(ts.Service.LoginError)), "", th.Muted.Render("Press r to try again."))
	case m.failed != "" && ts.Service.AuthURL == "" && !ts.Service.LoginActive:
		return append(wrap(th.Red.Render, th.G.Cross+" "+m.failed), "", th.Muted.Render("Press r to try again."))
	case ts.Service.BackendState == "NeedsMachineAuth":
		return wrap(th.Orange.Render, "Logged in; waiting for an admin to approve this device...")
	case ts.Service.AuthURL != "":
		return renderLoginAuthURL(c, inner, rows)
	default:
		spin := th.G.Spinner[c.Ticks()%len(th.G.Spinner)]
		waited := int(c.Now().Sub(m.started).Seconds())
		return []string{
			th.Cyan.Render(spin) + " Getting a login link from Tailscale... " + th.Muted.Render(strconv.Itoa(waited)+"s"),
			"",
			th.Muted.Render("This usually takes 5 to 10 seconds."),
		}
	}
}

func renderLoginAuthURL(c *dashboard.Ctx, inner, rows int) []string {
	th, ts := c.Theme(), c.State().Snap.Tailscale
	var body []string
	if len(ts.QR) > 0 && text.Width(ts.QR[0]) <= inner && len(ts.QR)+12 <= rows {
		for _, line := range ts.QR {
			body = append(body, text.Center(line, inner))
		}
		body = append(body, "")
	} else {
		body = append(body, text.Wrap(th.Muted.Render("Enlarge the window to see the QR code, or open this link on any device:"), inner)...)
	}
	body = append(body, text.Wrap(th.Cyan.Render(ts.Service.AuthURL), inner)...)
	return append(body, "",
		th.Muted.Render("Scan with your phone (Tailscale app or camera) or open the link,"),
		th.Muted.Render("then approve this server."))
}
