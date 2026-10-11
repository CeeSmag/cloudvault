package main

// Logging the server in to Tailscale.
//
// The login is not a request that returns an answer: the server asks Tailscale
// for a link, the user approves it on a phone or another machine, and the
// dashboard finds out by watching the login state change. So this is a small
// state machine - a link was asked for, the node was seen logged out, the node
// is now logged in - driven by the same one-second tick as the clock, and the
// pop-up stays up for two seconds after success so the user sees it worked.

import (
	"strconv"
	"time"

	tea "charm.land/bubbletea/v2"
)

// btLoginHold is how long the pop-up stays up after the login succeeds.
const btLoginHold = 2 * time.Second

// btLoginSpinner turns while the server waits for a link.
var btLoginSpinner = []string{"◐", "◓", "◑", "◒"}

// btLogin is the login pop-up's own state.
type btLogin struct {
	forced    bool      // this login replaces an existing one
	requested bool      // a link has been asked for
	sawOut    bool      // the node has been seen logged out since
	doneAt    time.Time // when the node was first seen logged in
	startedAt time.Time
	note      string
}

// beginLogin starts a login, warning first when one is already in place.
func (m *btModel) beginLogin() tea.Cmd {
	if m.snap.TSSErr != "" {
		m.setFlash("✗ "+btOneLine(m.snap.TSSErr), true, btFlashResult)
		return nil
	}
	if !m.snap.TSS.loggedIn() {
		return m.startLogin(false)
	}
	return m.askOverwrite(func(m *btModel) tea.Cmd { return m.startLogin(true) })
}

// startLogin asks the server for a login link and shows the pop-up.
func (m *btModel) startLogin(force bool) tea.Cmd {
	m.closeModal()
	m.modal = btModalLogin
	m.login = &btLogin{forced: force, requested: true, startedAt: m.now()}
	arg := ""
	if force {
		arg = "force"
	}
	m.token++
	return btDoCmd(m.b, m.token, actTSLogin, arg)
}

// askOverwrite explains what replacing a login costs and makes the user type
// yes for it.
func (m *btModel) askOverwrite(then func(*btModel) tea.Cmd) tea.Cmd {
	s := m.snap.TSS
	who := s.LoginName
	if who == "" {
		who = "an account"
	}
	tailnet := s.Tailnet
	if tailnet == "" {
		tailnet = "your tailnet"
	}
	return m.openTyped(&btTyped{
		title: "Already logged in",
		lines: []string{
			"This server is logged in as " + stWhite.Render(who) + " on " + stWhite.Render(tailnet) + ".",
			"",
			"Logging in again deletes the identity it uses now, so:",
			"• VaultDrive clients lose remote access until the new login is approved.",
			"• The device may come back under a new name, such as " + m.cfg.TailscaleHostname + "-1.",
			"",
			stMuted.Render("Nothing changes if you cancel."),
		},
		word:   "yes",
		prompt: "Type yes to continue, Esc cancels:",
		action: then,
	})
}

// trackLogin watches the login state and closes the pop-up once the node is
// logged in. It runs on every tick, whether the pop-up is open or not, so a
// login that finishes while the user is elsewhere is still noticed.
func (m *btModel) trackLogin(now time.Time) tea.Cmd {
	l := m.login
	if l == nil || !l.requested {
		return nil
	}
	loggedIn := m.snap.TSS.loggedIn()
	if !loggedIn {
		l.sawOut = true
		return nil
	}
	if !l.sawOut && !l.forced {
		return nil
	}
	if l.doneAt.IsZero() {
		l.doneAt = now
		return nil
	}
	if now.Sub(l.doneAt) < btLoginHold {
		return nil
	}
	who := m.snap.TSS.LoginName
	if who == "" {
		who = "this tailnet"
	}
	m.closeModal()
	m.setFlash("✓ Logged in to Tailscale as "+who+".", false, btFlashResult)
	return btRefreshCmd(m.b)
}

// loginKey handles the login pop-up: a new link, opening it in a browser, or
// giving up.
func (m *btModel) loginKey(msg tea.KeyPressMsg) tea.Cmd {
	l := m.login
	if l == nil {
		m.closeModal()
		return nil
	}
	switch btKeyName(msg) {
	case "esc", "q":
		finished := !l.doneAt.IsZero()
		m.closeModal()
		if finished {
			return nil
		}
		return m.do(actTSLoginStop, "", "Cancelling the login…")
	case "r":
		l.note = "Requested a new link."
		l.startedAt = m.now()
		arg := ""
		if l.forced {
			arg = "force"
		}
		m.token++
		return btDoCmd(m.b, m.token, actTSLogin, arg)
	case "o":
		url := m.snap.TSS.AuthURL
		if url == "" {
			return nil
		}
		l.note = "Opened the link in the browser."
		m.token++
		return tea.Batch(btOpenURLCmd(m.b, url), btDoCmd(m.b, m.token, actTSOpenedLink, ""))
	}
	return nil
}

// loginBox draws the login pop-up: the QR code when it fits, the link when it
// does not, and what the server is waiting for in the meantime.
func (m *btModel) loginBox(cols, rows int) []string {
	l := m.login
	if l == nil {
		return nil
	}
	s := m.snap
	title := "Tailscale Login"
	if l.forced {
		title += " · replaces the current login"
	}
	w := btModalWidth(cols, 70)
	inner := w - 4
	var body []string

	switch {
	case !l.doneAt.IsZero():
		who := s.TSS.LoginName
		if who == "" {
			who = "this tailnet"
		}
		body = append(body, stGreen.Render("✓ Logged in as "+who))
		if s.TSS.IP != "" {
			body = append(body, stMuted.Render("IP "+s.TSS.IP+" · "+s.TS.ServeURL))
		}
	case s.TSSErr != "":
		body = append(body, btWrap(stAmber.Render("Checking the service… ("+btOneLine(s.TSSErr)+")"), inner)...)
	case s.TSS.LoginError != "" && !s.TSS.LoginActive:
		body = append(body, btWrap(stRed.Render("✗ "+btOneLine(s.TSS.LoginError)), inner)...)
		body = append(body, "", stMuted.Render("Press r to try again."))
	case s.TSS.BackendState == "NeedsMachineAuth":
		body = append(body, btWrap(stOrange.Render("◐ Logged in; waiting for an admin to approve this device…"), inner)...)
	case s.TSS.AuthURL != "":
		qr, err := renderQR(s.TSS.AuthURL)
		if err == nil && btQRFits(qr, inner, rows, 12) {
			for _, line := range qr {
				body = append(body, btCenter(line, inner))
			}
			body = append(body, "")
		} else {
			body = append(body, btWrap(stMuted.Render("Enlarge the window to see the QR code, or open this link on any device:"), inner)...)
		}
		body = append(body, btWrap(stCyan.Render(s.TSS.AuthURL), inner)...)
		body = append(body, "", stMuted.Render("Scan with your phone (Tailscale app or camera) or open the link,"))
		body = append(body, stMuted.Render("then approve this server."))
	default:
		spin := btLoginSpinner[m.ticks%len(btLoginSpinner)]
		waited := int(m.now().Sub(l.startedAt).Seconds())
		body = append(body, stCyan.Render(spin)+" Getting a login link from Tailscale… "+stMuted.Render(strconv.Itoa(waited)+"s"))
		body = append(body, "", stMuted.Render("This usually takes 5–10 seconds."))
	}

	if l.note != "" {
		body = append(body, "", stMuted.Render(l.note))
	}
	keys := stMuted.Render("Esc") + " Cancel  " + stMuted.Render("r") + " New link"
	if !l.doneAt.IsZero() {
		keys = stMuted.Render("Esc") + " Close"
	} else if m.b.CanOpenBrowser() && s.TSS.AuthURL != "" {
		keys += "  " + stMuted.Render("o") + " Open in browser"
	}
	body = append(body, "", keys)
	return btClipHeight(btPopup(title, "", w, body), rows)
}

// btQRFits reports whether a QR code has room, leaving reserve rows for the
// text under it.
func btQRFits(qr []string, cols, rows, reserve int) bool {
	if len(qr) == 0 {
		return false
	}
	return btWidth(qr[0]) <= cols && len(qr)+reserve <= rows
}
