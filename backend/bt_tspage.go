package main

// Remote Access (Tailscale): the page that gets CloudVault reachable from
// outside the house. Everything here is about one question - is this machine
// logged in to the tailnet - so the status panel answers it first and the
// options below it are in the order someone setting it up needs them.

import (
	"strings"

	tea "charm.land/bubbletea/v2"
)

// tsChrome is the status panel for Remote Access.
func (m *btModel) tsChrome() btPageChrome {
	s, cfg := m.snap, m.cfg
	status := []string{btRow("Login", m.loginStateLine())}
	if s.TSS.loggedIn() {
		status = append(status,
			btRow("Method", stMuted.Render(loginMethodText(s.TSS.LoginMethod, s.TSS.HasAuthKey))))
		if s.TS.ServeURL != "" {
			status = append(status, btRow("URL", stCyan.Render(s.TS.ServeURL)))
		}
	}
	key := stMuted.Render("not set (optional)")
	if cfg.TailscaleAuthKey != "" {
		key = stCyan.Render(btMaskKey(cfg.TailscaleAuthKey)) + " " + stMuted.Render("(saved)")
	}
	https := stMuted.Render("HTTP only (port 80)")
	if cfg.TailscaleHTTPS {
		https = "Let's Encrypt auto-certificates"
	}
	status = append(status,
		btRow("Mesh", btOnOff(cfg.TailscaleEnabled)),
		btRow("Auth key", key),
		btRow("Device", stWhite.Render(cfg.TailscaleHostname)),
		btRow("HTTPS", https),
	)
	return btPageChrome{
		title:    "Remote Access (Tailscale)",
		badge:    m.tsBadge(),
		subtitle: "reach CloudVault from anywhere",
		status:   status,
		mode:     "LIVE 1s",
	}
}

// loginStateLine says where the Tailscale login has got to.
func (m *btModel) loginStateLine() string {
	s := m.snap
	switch {
	case s.TSSErr != "":
		return stAmber.Render(btOneLine(s.TSSErr))
	case s.TSS.loggedIn():
		who := s.TSS.LoginName
		if who == "" {
			who = "this tailnet"
		}
		line := stGreen.Render("Logged in as " + who)
		if s.TSS.Tailnet != "" {
			line += " " + stMuted.Render("("+s.TSS.Tailnet+")")
		}
		if s.TSS.IP != "" {
			line += " " + stMuted.Render("IP "+s.TSS.IP)
		}
		return line
	case s.TSS.BackendState == "NeedsMachineAuth":
		return stOrange.Render("Logged in; waiting for an admin to approve this device")
	case s.TSS.LoginActive || s.TSS.AuthURL != "":
		return stOrange.Render("Waiting for login approval")
	case s.TSS.LoginError != "":
		return stRed.Render(btOneLine(s.TSS.LoginError))
	default:
		return stRed.Render("Not logged in")
	}
}

// btMaskKey shows enough of an auth key to recognise it and no more.
func btMaskKey(key string) string {
	if len(key) <= 12 {
		return strings.Repeat("•", len(key))
	}
	return key[:8] + strings.Repeat("•", 6) + key[len(key)-4:]
}

// tsSections is the page's menu.
func (m *btModel) tsSections() []btSection {
	return []btSection{{
		title:    "Remote Access Options",
		badge:    btCount(6, "settings"),
		subtitle: "↑↓ move • ↵ open • [Esc/b] back",
		items: []btItem{
			{num: 1, label: "Turn Tailscale On / Off",
				badge: func(m *btModel) string { return btOnOff(m.cfg.TailscaleEnabled) },
				run:   func(m *btModel) tea.Cmd { return m.do(actTSEnabled, "", "") }},
			{num: 2, label: "Log In (QR code or web link)",
				badge: (*btModel).loginBadge,
				run:   (*btModel).beginLogin},
			{num: 3, label: "Log In with an Auth Key (optional)",
				badge: (*btModel).authKeyBadge,
				run:   (*btModel).openAuthKeyEdit},
			{num: 4, label: "Device Name",
				badge: func(m *btModel) string { return btState(m.cfg.TailscaleHostname) },
				run:   (*btModel).openHostnameEdit},
			{num: 5, label: "HTTPS Certificate On / Off",
				badge: func(m *btModel) string { return btOnOff(m.cfg.TailscaleHTTPS) },
				run:   func(m *btModel) tea.Cmd { return m.do(actTSHTTPS, "", "") }},
			{num: 6, label: "Forget This Device (log in fresh)",
				badge: func(*btModel) string { return stAmber.Render("[re-register]") },
				run:   (*btModel).confirmResetNode},
		},
	}}
}

// loginBadge is how far the login has got.
func (m *btModel) loginBadge() string {
	s := m.snap
	switch {
	case s.TSS.loggedIn():
		return stGreen.Render("[logged in ✓]")
	case s.TSS.LoginActive || s.TSS.AuthURL != "":
		return stOrange.Render("[waiting for approval]")
	default:
		return stAmber.Render("[log in ›]")
	}
}

// authKeyBadge says whether an auth key is saved.
func (m *btModel) authKeyBadge() string {
	if m.cfg.TailscaleAuthKey != "" {
		return stCyan.Render("[saved]")
	}
	return stMuted.Render("[not set]")
}

// openAuthKeyEdit saves a Tailscale auth key, which logs the node in without
// a browser. Replacing one while logged in means re-registering, so that
// needs the overwrite warning first.
func (m *btModel) openAuthKeyEdit() tea.Cmd {
	return m.openEdit(&btEdit{
		key:    setTSKey,
		title:  "Tailscale Auth Key (optional)",
		secret: true,
		help:   "A key that looks like tskey-auth-… from login.tailscale.com/admin/settings/keys. It logs this machine in without a browser. Type clear to remove a saved key.",
		submit: (*btModel).saveAuthKey,
	})
}

// saveAuthKey saves the key, warning first when it would replace a login.
func (m *btModel) saveAuthKey(value string) tea.Cmd {
	if value == "" {
		m.closeModal()
		m.setFlash("Nothing was changed.", false, btFlashHint)
		return nil
	}
	if m.snap.TSS.loggedIn() && value != "clear" {
		m.closeModal()
		return m.askOverwrite(func(m *btModel) tea.Cmd { return m.set(setTSKeyReplace, value) })
	}
	m.edit.token = m.token + 1
	return m.set(setTSKey, value)
}

// openHostnameEdit sets the name this machine has on the tailnet.
func (m *btModel) openHostnameEdit() tea.Cmd {
	return m.openEdit(&btEdit{
		key:     setTSHostname,
		title:   "Device Name",
		current: m.cfg.TailscaleHostname,
		help:    "The name this server has on your tailnet. It always starts with " + tailscaleHostnamePrefix + ", so typing a word makes " + tailscaleHostnamePrefix + "-<word>. Blank keeps the current name; - resets it to " + tailscaleHostnamePrefix + ".",
	})
}

// confirmResetNode asks before throwing away this machine's tailnet identity.
func (m *btModel) confirmResetNode() tea.Cmd {
	return m.openConfirm(&btConfirm{
		title: "Forget This Device?",
		lines: []string{
			"This deletes the Tailscale identity this server logged in with, so it",
			"has to log in again and may appear under a new name in your tailnet.",
			"",
			stMuted.Render("VaultDrive clients lose remote access until the new login is done."),
		},
		accept: "Forget it",
		action: func(m *btModel) tea.Cmd { return m.do(actTSResetNode, "", "Resetting the node…") },
	})
}
