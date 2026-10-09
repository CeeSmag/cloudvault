package main

// Sub-views with their own menu, like VaultDrive's tailscale_view.go: the
// setup steps [5] Local Network Access, [6] Remote Access (Tailscale) and
// [7] Drive App Passwords. Each shows a
// live status panel and a numbered menu; numbers run the items, Esc / b / q
// go back to the dashboard, and every question is a pop-up.

import (
	"fmt"
	"strings"
	"time"
)

type subMenu struct {
	title, badge, sub string
	status            []string
	items             []menuItem
}

func (a *dashApp) subView() subMenu {
	s := a.b.Snapshot()
	cfg := a.cfg
	switch a.view {
	case viewPort:
		return a.portView(s, cfg)
	case viewDrive:
		return a.driveView(s, cfg)
	}
	return a.tailscaleView(s, cfg)
}

// renderSubView draws header, status panel, menu and footer in exactly rows.
func (a *dashApp) renderSubView(cols, rows int) []string {
	if cols < minCols || rows < minRows {
		return tooSmall(cols, rows)
	}
	v := a.subView()
	header := panelTop(fitSegments([]stripSeg{
		{"CloudVault v" + Version, 100},
		{v.title, 90},
		{a.now().Format("15:04:05"), 40},
	}, " │ ", cols-8), "", cols)
	n := len(v.items)
	footer := a.renderFooter(cols, "LIVE 1s", []stripSeg{
		hint(fmt.Sprintf("1-%d", n), "Select", colBrightCyan, 60),
		hint("Ctrl+Q", "Stop & Exit", colRed, 25),
		hint("Esc/b", "Back", colRed, 1000),
	})

	body := rows - 2
	menuH := min(n+2, body)
	statusH := body - menuH
	maxStatus := len(v.status) + 2
	if statusH > maxStatus {
		statusH = maxStatus
	}
	menu := menuPanelFor(v.title+" Options", v.items, cols, menuH, fmt.Sprintf("[1-%d] select • [Esc/b] back", n))
	var blocks [][]string
	blocks = append(blocks, []string{header})
	if statusH >= 3 {
		blocks = append(blocks, Panel(v.title, v.badge, v.sub, cols, statusH, v.status))
	}
	blocks = append(blocks, menu)
	if spare := body - statusH*boolInt(statusH >= 3) - menuH; spare > 0 {
		blocks = append(blocks, BlankBlock(cols, spare))
	}
	blocks = append(blocks, []string{footer})
	return VStack(blocks...)
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// menuPanelFor renders a one-column menu panel; items that do not fit are
// replaced by an "enlarge" hint (the numbers keep working).
func menuPanelFor(title string, items []menuItem, w, h int, sub string) []string {
	body := renderMenuItems(items, w-4)
	if room := h - 2; room < len(body) && room >= 1 {
		body = append(body[:room-1], colYellow+"… enlarge the window (numbers still work)"+ansiReset)
	}
	return Panel(title, "", sub, w, h, body)
}

func (a *dashApp) handleSubViewKey(ev keyEvent) {
	if a.commandLineKey(ev) {
		return
	}
	if isBackKey(ev, false) {
		a.setView(viewDash)
	}
}

func (a *dashApp) dispatchSubView(c string) {
	switch a.view {
	case viewTailscale:
		a.tailscaleAction(c)
	case viewPort:
		a.portAction(c)
	case viewDrive:
		a.driveAction(c)
	}
}

// saveSetting saves one value from editor f (errors stay in the editor).
func (a *dashApp) saveSetting(key, value string, f *editField) {
	a.async(func() (string, error) { return a.b.SetConfig(key, value) }, func(a *dashApp, msg string, err error) {
		if err != nil && f != nil && a.edit == f {
			f.err = err.Error()
			return
		}
		if f != nil && a.edit == f {
			a.closeModal()
		}
		a.flashResult(msg, err)
	})
}

func state(col, text string) string { return col + "[" + text + "]" + ansiReset }

// ---------------------------------------------------------------------------
// [6] Remote Access (Tailscale)
// ---------------------------------------------------------------------------

func (a *dashApp) tailscaleView(s dashSnapshot, cfg *Config) subMenu {
	var tssErr error
	if s.TSSErr != "" {
		tssErr = fmt.Errorf("%s", s.TSSErr)
	}
	st := s.TSS
	lines := []string{loginStateLine(st, tssErr)}
	if tssErr == nil && st.loggedIn() {
		lines = append(lines, fmt.Sprintf("%sLogin method%s  %s", colMuted, ansiReset, loginMethodText(st.LoginMethod, st.HasAuthKey)))
		if st.ServeURL != "" {
			lines = append(lines, fmt.Sprintf("%sRemote URL%s    %s%s%s", colMuted, ansiReset, ansiBrightGreen, st.ServeURL, ansiReset))
		}
	}
	embedded := colRed + "Off ✗" + ansiReset
	if cfg.TailscaleEnabled {
		embedded = colNeonGreen + "On ✓" + ansiReset
	}
	key := colMuted + "not set (optional)" + ansiReset
	if cfg.TailscaleAuthKey != "" {
		key = colCyan + maskKey(cfg.TailscaleAuthKey) + " (saved)" + ansiReset
	}
	https := colNeonGreen + "Let's Encrypt auto-certificates" + ansiReset
	if !cfg.TailscaleHTTPS {
		https = colYellow + "HTTP only (port 80)" + ansiReset
	}
	lines = append(lines,
		fmt.Sprintf("%sTailscale%s     %s", colMuted, ansiReset, embedded),
		fmt.Sprintf("%sAuth key%s      %s", colMuted, ansiReset, key),
		fmt.Sprintf("%sDevice name%s   %s%s%s", colMuted, ansiReset, colWhite, cfg.TailscaleHostname, ansiReset),
		fmt.Sprintf("%sHTTPS%s         %s", colMuted, ansiReset, https),
	)

	loginState := state(colYellow, "log in ›")
	if tssErr == nil && st.loggedIn() {
		loginState = state(colNeonGreen, "logged in ✓")
	} else if st.LoginActive || st.AuthURL != "" {
		loginState = state(colOrange, "waiting for approval")
	}
	keyState := state(colMuted, "not set")
	if cfg.TailscaleAuthKey != "" {
		keyState = state(colCyan, "saved")
	}
	tsOn, tsMark := onOff(cfg.TailscaleEnabled)
	httpsOn, httpsMark := onOff(cfg.TailscaleHTTPS)
	return subMenu{
		title:  "Remote Access (Tailscale)",
		badge:  badgeTailscale(s),
		sub:    "reach CloudVault from anywhere",
		status: lines,
		items: []menuItem{
			{"[1] Turn Tailscale On / Off", fmt.Sprintf("[%s %s]", tsOn, tsMark)},
			{"[2] Log In (QR code or web link)", loginState},
			{"[3] Log In with an Auth Key (optional)", keyState},
			{"[4] Device Name", state(colWhite, cfg.TailscaleHostname)},
			{"[5] HTTPS Certificate On / Off", fmt.Sprintf("[%s %s]", httpsOn, httpsMark)},
			{"[6] Forget This Device (log in fresh)", state(colYellow, "re-register")},
		},
	}
}

func maskKey(k string) string {
	if len(k) > 12 {
		return k[:8] + "..." + k[len(k)-4:]
	}
	return strings.Repeat("•", len(k))
}

func (a *dashApp) tailscaleAction(c string) {
	switch c {
	case "1":
		a.background(actTSEnabled, "", "")
	case "2":
		a.beginLogin()
	case "3":
		a.openAuthKeyEditor()
	case "4":
		f := &editField{key: setTSHostname, title: "Device Name", current: a.cfg.TailscaleHostname,
			help: "Hostname: " + tailscaleHostnamePrefix + "-[ your name ]. VaultDrive finds this server by the \"" + tailscaleHostnamePrefix + "\" prefix, so type only your part. Blank keeps the current name, - goes back to plain \"" + tailscaleHostnamePrefix + "\"."}
		f.submit = func(a *dashApp, v string) {
			if strings.TrimSpace(v) == "" {
				a.closeModal()
				return
			}
			a.saveSetting(setTSHostname, v, f)
		}
		a.openEdit(f)
	case "5":
		a.background(actTSHTTPS, "", "")
	case "6":
		a.askConfirm(&confirmBox{
			title:  "Forget This Device?",
			accept: "Forget it",
			lines: []string{
				"This deletes this server's Tailscale identity so it registers as a new device.",
				"Afterwards log in again with [2]. Remove the old device in the Tailscale admin console, or the new one may be named " + tailscaleHostnamePrefix + "-1.",
			},
			action: func(a *dashApp) { a.background(actTSResetNode, "", "Resetting the node…") },
		})
	default:
		a.setFlash(fmt.Sprintf("Invalid option: %s. Choose 1-6, or Esc to go back.", c))
	}
}

func (a *dashApp) openAuthKeyEditor() {
	f := &editField{title: "Tailscale Auth Key (optional)", secret: true,
		help: "Not required: [2] logs in with a QR code or link. Paste a pre-approved key (tskey-auth-…) from login.tailscale.com/admin/settings/keys, or type clear to remove the saved key."}
	f.submit = func(a *dashApp, v string) {
		v = strings.TrimSpace(v)
		if v == "" {
			a.closeModal()
			return
		}
		s := a.b.Snapshot()
		if !strings.EqualFold(v, "clear") && s.TSSErr == "" && s.TSS.loggedIn() {
			// A key only logs in a node without an identity: using it now replaces the login.
			a.askOverwrite(s.TSS, func(a *dashApp) { a.saveSetting(setTSKeyReplace, v, nil) })
			return
		}
		a.saveSetting(setTSKey, v, f)
	}
	a.openEdit(f)
}

// ---------------------------------------------------------------------------
// [5] Local Network Access
// ---------------------------------------------------------------------------

func (a *dashApp) portView(s dashSnapshot, cfg *Config) subMenu {
	port := listenPort(cfg.ListenAddr)
	reach := colNeonGreen + "reachable from the local network" + ansiReset
	if !listensOnNetwork(cfg.ListenAddr) {
		reach = colYellow + "this computer only" + ansiReset
	}
	lines := []string{fmt.Sprintf("%sListen%s    %s%s%s  (%s)", colMuted, ansiReset, colWhite, cfg.ListenAddr, ansiReset, reach)}
	for i, l := range strings.Split(firewallSummary(s.FW, port), "\n") {
		label := ""
		if i == 0 {
			label = "Firewall"
		}
		lines = append(lines, fmt.Sprintf("%s%-9s%s %s", colMuted, label, ansiReset, strings.TrimSpace(l)))
	}
	if s.FW.ReadErr != nil {
		lines = append(lines, fmt.Sprintf("          %scould not read all ufw rules: %v%s", colYellow, s.FW.ReadErr, ansiReset))
	}
	for i, u := range s.LAN {
		label := ""
		if i == 0 {
			label = "From home"
		}
		lines = append(lines, fmt.Sprintf("%s%-9s%s %s%s%s %s(plain HTTP)%s", colMuted, label, ansiReset, colCyan, u, ansiReset, colMuted, ansiReset))
	}

	fwLabel := state(colMuted, "no ufw")
	switch {
	case s.FW.Installed && s.FW.Enabled && len(s.FW.Allowed) > 0:
		fwLabel = state(colNeonGreen, "ALLOWED · block it")
	case s.FW.Installed && s.FW.Enabled:
		fwLabel = state(colRed, "BLOCKED · allow it")
	case s.FW.Installed:
		fwLabel = state(colYellow, "ufw off · add rule")
	}
	return subMenu{
		title:  "Local Network Access",
		sub:    "other devices at home · ufw firewall changes need sudo",
		status: lines,
		items: []menuItem{
			{"[1] Who Can Connect (listen address)", state(colWhite, cfg.ListenAddr)},
			{fmt.Sprintf("[2] Firewall: Allow / Block Port %s", port), fwLabel},
		},
	}
}

func (a *dashApp) portAction(c string) {
	switch c {
	case "1":
		a.openEdit(&editField{key: setListen, title: "Who Can Connect (listen address)", current: a.cfg.ListenAddr,
			help: "0.0.0.0:8080 = reachable from your local network (the default); 127.0.0.1:8080 = only from this computer. Restart the service (r) to use it."})
	case "2":
		s := a.b.Snapshot()
		port := listenPort(a.cfg.ListenAddr)
		if !s.FW.Installed {
			a.setFlash("No ufw firewall on this PC: port " + port + " is not blocked.")
			return
		}
		if s.FW.Enabled && len(s.FW.Allowed) > 0 {
			lines := []string{"Other devices on your network will no longer reach CloudVault (Tailscale keeps working). These firewall rules will be removed:"}
			for _, r := range s.FW.Allowed {
				src := r.Source
				if r.anywhere() {
					src = "anywhere"
				}
				note := ""
				if r.Comment != "" {
					note = "  # " + r.Comment
				}
				lines = append(lines, fmt.Sprintf("• allow %s/%s from %s%s", port, r.Proto, src, note))
			}
			a.askConfirm(&confirmBox{title: "Block port " + port + "?", accept: "Block it", lines: lines,
				action: func(a *dashApp) { a.privileged(actFirewallShut, "", "Blocking port "+port+"…", nil) }})
			return
		}
		a.privileged(actFirewallOpen, "", "Allowing port "+port+" from your home network…", nil)
	default:
		a.setFlash(fmt.Sprintf("Invalid option: %s. Choose 1-2, or Esc to go back.", c))
	}
}

// ---------------------------------------------------------------------------
// [7] Drive App Passwords
// ---------------------------------------------------------------------------

func (a *dashApp) driveView(s dashSnapshot, cfg *Config) subMenu {
	var lines []string
	if s.TS.ServeURL != "" && s.TS.Connected {
		lines = append(lines, fmt.Sprintf("%sTailscale%s  %s%s%s %s(other devices)%s", colMuted, ansiReset, ansiBrightGreen, strings.TrimRight(s.TS.ServeURL, "/"), ansiReset, colMuted, ansiReset))
	}
	for _, u := range s.LAN {
		lines = append(lines, fmt.Sprintf("%sHome LAN%s   %s%s%s %s(plain HTTP)%s", colMuted, ansiReset, colCyan, u, ansiReset, colMuted, ansiReset))
	}
	lines = append(lines,
		fmt.Sprintf("%sThis PC%s    %s", colMuted, ansiReset, getLocalWebURL(cfg.ListenAddr)),
		fmt.Sprintf("%sWebDAV%s     the address followed by %s/ · any user name + an app password", colMuted, ansiReset, davPrefix),
		Divider("APP PASSWORDS"))
	if len(cfg.AppPasswords) == 0 {
		lines = append(lines, colMuted+"none yet: create one with [1]"+ansiReset)
	}
	for _, ap := range cfg.AppPasswords {
		lines = append(lines, fmt.Sprintf("%s%s%s  %s  %screated %s%s", colWhite, ap.ID, ansiReset, ap.Name, colMuted, time.Unix(ap.CreatedAt, 0).Format("2006-01-02"), ansiReset))
	}
	return subMenu{
		title:  "Drive App Passwords",
		badge:  fmt.Sprintf("%s● %d app password%s%s", colCyan, len(cfg.AppPasswords), map[bool]string{true: "", false: "s"}[len(cfg.AppPasswords) == 1], ansiReset),
		sub:    "VaultDrive app / WebDAV",
		status: lines,
		items: []menuItem{
			{"[1] Create an App Password", state(colNeonGreen, "create")},
			{"[2] Revoke an App Password", state(colYellow, fmt.Sprintf("%d saved", len(cfg.AppPasswords)))},
		},
	}
}

func (a *dashApp) driveAction(c string) {
	switch c {
	case "1":
		f := &editField{title: "New App Password", help: "A name for the device that will use it, e.g. Windows laptop."}
		f.submit = func(a *dashApp, name string) {
			a.async(func() (string, error) { return a.b.NewAppPassword(name) }, func(a *dashApp, plain string, err error) {
				if err != nil {
					if a.edit == f {
						f.err = err.Error()
					} else {
						a.flashResult("", err)
					}
					return
				}
				label := strings.TrimSpace(name)
				if label == "" {
					label = "Drive"
				}
				a.showNotice("App password for \""+label+"\"",
					"Enter it in the drive app now. It is shown only once (CloudVault stores only a hash).",
					"",
					"    "+ansiBold+colWhite+plain+ansiReset,
					"",
					colMuted+"Sign in with any user name and this password."+ansiReset)
			})
		}
		a.openEdit(f)
	case "2":
		aps := a.cfg.AppPasswords
		if len(aps) == 0 {
			a.setFlash("There are no app passwords to revoke.")
			return
		}
		p := &pickerBox{title: "Revoke an App Password", intro: "Devices using the revoked password are signed out."}
		for _, ap := range aps {
			ap := ap
			p.options = append(p.options, pickOption{
				label:  ap.Name,
				detail: "ID " + ap.ID + " · created " + time.Unix(ap.CreatedAt, 0).Format("2006-01-02"),
				run: func(a *dashApp) {
					a.askConfirm(&confirmBox{title: "Revoke \"" + ap.Name + "\"?", accept: "Revoke",
						lines:  []string{"Devices using this app password lose access to the drive until they get a new one."},
						action: func(a *dashApp) { a.background(actRevokeApp, ap.ID, "") }})
				},
			})
		}
		a.openPicker(p)
	default:
		a.setFlash(fmt.Sprintf("Invalid option: %s. Choose 1-2, or Esc to go back.", c))
	}
}
