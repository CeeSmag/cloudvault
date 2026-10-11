package main

// Local Network Access: who may reach CloudVault from this house, and whether
// the firewall lets them. Both of the things on this page need care - one
// changes who can connect, the other needs administrator rights - so each
// says what it will do before it does it.

import (
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
)

// netChrome is the status panel for Local Network Access.
func (m *btModel) netChrome() btPageChrome {
	s, cfg := m.snap, m.cfg
	port := listenPort(cfg.ListenAddr)

	reach := stMuted.Render("(this computer only)")
	if listensOnNetwork(cfg.ListenAddr) {
		reach = stMuted.Render("(reachable from the local network)")
	}
	status := []string{btRow("Listen", stWhite.Render(cfg.ListenAddr)+" "+reach)}
	for i, line := range m.firewallSummary() {
		if i == 0 {
			status = append(status, btRow("Firewall", line))
			continue
		}
		status = append(status, btRow("", line))
	}
	if s.FW.ReadErr != nil {
		status = append(status, btRow("", stAmber.Render("could not read all ufw rules: "+btOneLine(s.FW.ReadErr.Error()))))
	}
	for i, url := range s.LAN {
		label := "From home"
		if i > 0 {
			label = ""
		}
		status = append(status, btRow(label, stCyan.Render(url)+" "+stMuted.Render("(plain HTTP)")))
	}
	if len(s.LAN) == 0 {
		status = append(status, btRow("From home", stMuted.Render("no local network address found")))
	}
	return btPageChrome{
		title:    "Local Network Access",
		badge:    m.firewallBadge(),
		subtitle: "other devices at home • firewall changes need sudo • port " + port,
		status:   status,
		mode:     "LIVE 1s",
	}
}

// firewallSummary says in plain words what ufw does with the port.
func (m *btModel) firewallSummary() []string {
	st := m.snap.FW
	port := listenPort(m.cfg.ListenAddr)
	switch {
	case !st.Installed:
		return []string{stMuted.Render("no ufw firewall on this PC: port " + port + " is not blocked")}
	case !st.Enabled:
		return []string{stAmber.Render("ufw is installed but turned off: port " + port + " is not blocked")}
	case len(st.Allowed) == 0:
		return []string{stRed.Render("port " + port + " BLOCKED: other devices cannot connect")}
	}
	var from []string
	anywhere := false
	for _, r := range st.Allowed {
		src := r.Source
		if r.anywhere() {
			src, anywhere = "anywhere", true
		}
		if !slices.Contains(from, src) {
			from = append(from, src)
		}
	}
	out := []string{stGreen.Render("port " + port + " ALLOWED from " + strings.Join(from, ", "))}
	if anywhere {
		out = append(out, stAmber.Render("⚠ \"anywhere\" includes any network this PC joins (e.g. public Wi-Fi)"))
	}
	return out
}

// firewallBadge is the firewall's state for the page's tab.
func (m *btModel) firewallBadge() string {
	st := m.snap.FW
	switch {
	case !st.Installed:
		return stMuted.Render("● no ufw")
	case !st.Enabled:
		return stAmber.Render("● ufw off")
	case len(st.Allowed) == 0:
		return stRed.Render("● BLOCKED")
	default:
		return stGreen.Render("● ALLOWED")
	}
}

// netSections is the page's menu.
func (m *btModel) netSections() []btSection {
	port := listenPort(m.cfg.ListenAddr)
	return []btSection{{
		title:    "Local Network Access Options",
		badge:    btCount(2, "settings"),
		subtitle: "↑↓ move • ↵ open • [Esc/b] back",
		items: []btItem{
			{
				num:   1,
				label: "Who Can Connect (listen address)",
				badge: func(m *btModel) string { return btState(m.cfg.ListenAddr) },
				run:   (*btModel).openListenEdit,
			},
			{
				num:   2,
				label: "Firewall: Allow / Block Port " + port,
				badge: (*btModel).firewallActionBadge,
				run:   (*btModel).toggleFirewall,
			},
		},
	}}
}

// firewallActionBadge says what pressing the firewall entry would do.
func (m *btModel) firewallActionBadge() string {
	st := m.snap.FW
	switch {
	case !st.Installed:
		return stMuted.Render("[no ufw]")
	case !st.Enabled:
		return stAmber.Render("[ufw off · add rule]")
	case len(st.Allowed) == 0:
		return stRed.Render("[BLOCKED · allow it]")
	default:
		return stGreen.Render("[ALLOWED · block it]")
	}
}

// openListenEdit asks which addresses the server listens on.
func (m *btModel) openListenEdit() tea.Cmd {
	return m.openEdit(&btEdit{
		key:     setListen,
		title:   "Who Can Connect (listen address)",
		current: m.cfg.ListenAddr,
		help:    "0.0.0.0:8080 = reachable from your local network (the default); 127.0.0.1:8080 = only from this computer. Restart the service ([8]) to use it.",
	})
}

// toggleFirewall opens the port, or asks before closing it again.
func (m *btModel) toggleFirewall() tea.Cmd {
	st := m.snap.FW
	port := listenPort(m.cfg.ListenAddr)
	if !st.Installed {
		m.setFlash(fmt.Sprintf("No ufw firewall on this PC: port %s is not blocked.", port), false, btFlashResult)
		return nil
	}
	if st.Enabled && len(st.Allowed) > 0 {
		lines := []string{
			fmt.Sprintf("Other devices at home can reach CloudVault on port %s. Blocking it", port),
			"removes these firewall rules:",
			"",
		}
		for _, r := range st.Allowed {
			src := r.Source
			if r.anywhere() {
				src = "anywhere"
			}
			line := fmt.Sprintf("• allow %s/%s from %s", port, r.Proto, src)
			if r.Comment != "" {
				line += stMuted.Render("  # " + r.Comment)
			}
			lines = append(lines, line)
		}
		lines = append(lines, "", stMuted.Render("The web app keeps working on this computer."))
		return m.openConfirm(&btConfirm{
			title:  fmt.Sprintf("Block port %s?", port),
			lines:  lines,
			accept: "Block it",
			action: func(m *btModel) tea.Cmd {
				return m.do(actFirewallShut, "", "Blocking port "+port+"…")
			},
		})
	}
	return m.do(actFirewallOpen, "", "Allowing port "+port+" from your home network…")
}
