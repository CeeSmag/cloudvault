package addons

// [5] Local Network Access self-contained add-on (setup step + sub-page + firewall options).

import (
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"cloudvault/internal/tui"
)

func init() {
	RegisterSetupStep(SetupStepSpec{
		Num:   5,
		Check: CheckNetworkStep,
		Run:   OpenNetworkView,
	})
	RegisterAddonInstaller(func(m *tui.Model) {
		m.RegisterSubView(tui.ViewNet, NetSubView{})
	})
}

// CheckNetworkStep evaluates setup step [5] Local Network Access.
func CheckNetworkStep(m *tui.Model) Step {
	s, cfg := m.Snap(), m.Cfg()
	port := tui.ListenPort(cfg.ListenAddr)
	lan := Step{Label: "Local Network Access", State: StepDone, Detail: "Port " + port + " open"}
	switch {
	case !tui.ListensOnNetwork(cfg.ListenAddr):
		lan.State, lan.Detail = StepOptional, "This PC only"
	case s.FW.Installed && s.FW.Enabled && len(s.FW.Allowed) == 0:
		lan.State, lan.Detail = StepWrong, "Firewall blocks "+port
	}
	return lan
}

// OpenNetworkView opens the [5] Local Network Access sub-view.
func OpenNetworkView(m *tui.Model) tea.Cmd {
	m.SetView(tui.ViewNet)
	return nil
}

// NetSubView implements tui.SubView for [5] Local Network Access.
type NetSubView struct {
	tui.MenuSubView
}

func (NetSubView) Render(m *tui.Model, cols, rows int) []string {
	return m.RenderSubScreen(cols, rows, netChrome(m))
}

func (NetSubView) Sections(m *tui.Model) []tui.Section {
	port := tui.ListenPort(m.Cfg().ListenAddr)
	return []tui.Section{tui.NewSection(
		"net",
		"Local Network Access Options",
		tui.CountBadge(2, "settings"),
		"↑↓ move • ↵ open • [Esc/b] back",
		false,
		tui.NewItem(
			1,
			"Who Can Connect (listen address)",
			func(m *tui.Model) string { return tui.StateBadge(m.Cfg().ListenAddr) },
			openListenEdit,
		),
		tui.NewItem(
			2,
			"Firewall: Allow / Block Port "+port,
			firewallActionBadge,
			toggleFirewall,
		),
	)}
}

func netChrome(m *tui.Model) tui.PageChrome {
	s, cfg := m.Snap(), m.Cfg()
	port := tui.ListenPort(cfg.ListenAddr)

	reach := tui.StMuted.Render("(this computer only)")
	if tui.ListensOnNetwork(cfg.ListenAddr) {
		reach = tui.StMuted.Render("(reachable from the local network)")
	}
	status := []string{tui.Row("Listen", tui.StWhite.Render(cfg.ListenAddr)+" "+reach)}
	for i, line := range firewallSummary(m) {
		if i == 0 {
			status = append(status, tui.Row("Firewall", line))
			continue
		}
		status = append(status, tui.Row("", line))
	}
	if s.FW.ReadErr != nil {
		status = append(status, tui.Row("", tui.StAmber.Render("could not read all ufw rules: "+tui.OneLine(s.FW.ReadErr.Error()))))
	}
	for i, url := range s.LAN {
		label := "From home"
		if i > 0 {
			label = ""
		}
		status = append(status, tui.Row(label, tui.StCyan.Render(url)+" "+tui.StMuted.Render("(plain HTTP)")))
	}
	if len(s.LAN) == 0 {
		status = append(status, tui.Row("From home", tui.StMuted.Render("no local network address found")))
	}
	return tui.NewPageChrome(
		"Local Network Access",
		firewallBadge(m),
		"other devices at home • firewall changes need sudo • port "+port,
		"LIVE 1s",
		status,
	)
}

func firewallSummary(m *tui.Model) []string {
	st := m.Snap().FW
	port := tui.ListenPort(m.Cfg().ListenAddr)
	switch {
	case !st.Installed:
		return []string{tui.StMuted.Render("no ufw firewall on this PC: port " + port + " is not blocked")}
	case !st.Enabled:
		return []string{tui.StAmber.Render("ufw is installed but turned off: port " + port + " is not blocked")}
	case len(st.Allowed) == 0:
		return []string{tui.StRed.Render("port " + port + " BLOCKED: other devices cannot connect")}
	}
	var from []string
	anywhere := false
	for _, r := range st.Allowed {
		src := r.Source
		if r.Anywhere() {
			src, anywhere = "anywhere", true
		}
		if !slices.Contains(from, src) {
			from = append(from, src)
		}
	}
	out := []string{tui.StGreen.Render("port " + port + " ALLOWED from " + strings.Join(from, ", "))}
	if anywhere {
		out = append(out, tui.StAmber.Render("⚠ \"anywhere\" includes any network this PC joins (e.g. public Wi-Fi)"))
	}
	return out
}

func firewallBadge(m *tui.Model) string {
	st := m.Snap().FW
	switch {
	case !st.Installed:
		return tui.StMuted.Render("● no ufw")
	case !st.Enabled:
		return tui.StAmber.Render("● ufw off")
	case len(st.Allowed) == 0:
		return tui.StRed.Render("● BLOCKED")
	default:
		return tui.StGreen.Render("● ALLOWED")
	}
}

func firewallActionBadge(m *tui.Model) string {
	st := m.Snap().FW
	switch {
	case !st.Installed:
		return tui.StMuted.Render("[no ufw]")
	case !st.Enabled:
		return tui.StAmber.Render("[ufw off · add rule]")
	case len(st.Allowed) == 0:
		return tui.StRed.Render("[BLOCKED · allow it]")
	default:
		return tui.StGreen.Render("[ALLOWED · block it]")
	}
}

func openListenEdit(m *tui.Model) tea.Cmd {
	return OpenEdit(m, &EditModal{
		Key:     tui.SetListen,
		Title:   "Who Can Connect (listen address)",
		Current: m.Cfg().ListenAddr,
		Help:    "0.0.0.0:8080 = reachable from your local network (the default); 127.0.0.1:8080 = only from this computer. Restart the service ([8]) to use it.",
	})
}

func toggleFirewall(m *tui.Model) tea.Cmd {
	st := m.Snap().FW
	port := tui.ListenPort(m.Cfg().ListenAddr)
	if !st.Installed {
		m.SetFlash(fmt.Sprintf("No ufw firewall on this PC: port %s is not blocked.", port), false, tui.FlashResult)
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
			if r.Anywhere() {
				src = "anywhere"
			}
			line := fmt.Sprintf("• allow %s/%s from %s", port, r.Proto, src)
			if r.Comment != "" {
				line += tui.StMuted.Render("  # " + r.Comment)
			}
			lines = append(lines, line)
		}
		lines = append(lines, "", tui.StMuted.Render("The web app keeps working on this computer."))
		return OpenConfirm(m, &ConfirmModal{
			Title:  fmt.Sprintf("Block port %s?", port),
			Lines:  lines,
			Accept: "Block it",
			Action: func(m *tui.Model) tea.Cmd {
				return m.Do(tui.ActFirewallShut, "", "Blocking port "+port+"…")
			},
		})
	}
	return m.Do(tui.ActFirewallOpen, "", "Allowing port "+port+" from your home network…")
}
