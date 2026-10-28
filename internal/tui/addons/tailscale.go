package addons

// [6] Remote Access (Tailscale) self-contained add-on (setup step + sub-page + QR login modal + shortcut + tick hook).

import (
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"cloudvault/internal/tui"
)

func init() {
	RegisterSetupStep(SetupStepSpec{
		Num:   6,
		Check: CheckTailscaleStep,
		Run:   OpenTailscaleView,
	})
	RegisterAddonInstaller(func(m *tui.Model) {
		m.RegisterSubView(tui.ViewTS, TSSubView{})
		m.RegisterShortcut("t", OpenTailscaleView)
		m.RegisterTickHook(TrackLogin)
	})
}

// CheckTailscaleStep evaluates setup step [6] Remote Access (Tailscale).
func CheckTailscaleStep(m *tui.Model) Step {
	s, cfg := m.Snap(), m.Cfg()
	remote := Step{Label: "Remote Access (Tailscale)", State: StepDone, Detail: "Connected"}
	switch {
	case !cfg.TailscaleEnabled:
		remote.State, remote.Detail = StepOptional, "Off · optional"
	case s.TSSErr != "" && !s.CVOnline:
		remote.State, remote.Detail = StepTodo, "Start server first"
	case s.TSS.LoginActive || s.TSS.AuthURL != "":
		remote.State, remote.Detail = StepTodo, "Approve login"
	case !s.TSS.LoggedIn() && !s.TS.Connected:
		remote.State, remote.Detail = StepTodo, "Log in needed"
	case cfg.TailscaleHTTPS && !s.TS.ServeActive:
		remote.State, remote.Detail = StepWrong, "HTTPS not active"
	}
	return remote
}

// OpenTailscaleView opens the [6] Remote Access (Tailscale) sub-view.
func OpenTailscaleView(m *tui.Model) tea.Cmd {
	m.SetView(tui.ViewTS)
	return nil
}

const loginHold = 2 * time.Second

var loginSpinner = []string{"◐", "◓", "◑", "◒"}

const loginPluginStateKey = "tailscale_login"

// TSSubView implements tui.SubView for [6] Remote Access (Tailscale).
type TSSubView struct {
	tui.MenuSubView
}

func (TSSubView) Render(m *tui.Model, cols, rows int) []string {
	return m.RenderSubScreen(cols, rows, tsChrome(m))
}

func (TSSubView) Sections(_ *tui.Model) []tui.Section {
	return []tui.Section{tui.NewSection(
		"ts",
		"Remote Access Options",
		tui.CountBadge(6, "settings"),
		"↑↓ move • ↵ open • [Esc/b] back",
		false,
		tui.NewItem(1, "Turn Tailscale On / Off",
			func(m *tui.Model) string { return tui.OnOff(m.Cfg().TailscaleEnabled) },
			func(m *tui.Model) tea.Cmd { return m.Do(tui.ActTSEnabled, "", "") }),
		tui.NewItem(2, "Log In (QR code or web link)",
			loginBadge,
			BeginLogin),
		tui.NewItem(3, "Log In with an Auth Key (optional)",
			authKeyBadge,
			openAuthKeyEdit),
		tui.NewItem(4, "Device Name",
			func(m *tui.Model) string { return tui.StateBadge(m.Cfg().TailscaleHostname) },
			openHostnameEdit),
		tui.NewItem(5, "HTTPS Certificate On / Off",
			func(m *tui.Model) string { return tui.OnOff(m.Cfg().TailscaleHTTPS) },
			func(m *tui.Model) tea.Cmd { return m.Do(tui.ActTSHTTPS, "", "") }),
		tui.NewItem(6, "Forget This Device (log in fresh)",
			func(*tui.Model) string { return tui.StAmber.Render("[re-register]") },
			confirmResetNode),
	)}
}

func tsChrome(m *tui.Model) tui.PageChrome {
	s, cfg := m.Snap(), m.Cfg()
	status := []string{tui.Row("Login", loginStateLine(m))}
	if s.TSS.LoggedIn() {
		status = append(status,
			tui.Row("Method", tui.StMuted.Render(tui.LoginMethodText(s.TSS.LoginMethod, s.TSS.HasAuthKey))))
		if s.TS.ServeURL != "" {
			status = append(status, tui.Row("URL", tui.StCyan.Render(s.TS.ServeURL)))
		}
	}
	key := tui.StMuted.Render("not set (optional)")
	if cfg.TailscaleAuthKey != "" {
		key = tui.StCyan.Render(maskKey(cfg.TailscaleAuthKey)) + " " + tui.StMuted.Render("(saved)")
	}
	https := tui.StMuted.Render("HTTP only (port 80)")
	if cfg.TailscaleHTTPS {
		https = "Let's Encrypt auto-certificates"
	}
	status = append(status,
		tui.Row("Mesh", tui.OnOff(cfg.TailscaleEnabled)),
		tui.Row("Auth key", key),
		tui.Row("Device", tui.StWhite.Render(cfg.TailscaleHostname)),
		tui.Row("HTTPS", https),
	)
	return tui.NewPageChrome(
		"Remote Access (Tailscale)",
		m.TSBadge(),
		"reach CloudVault from anywhere",
		"LIVE 1s",
		status,
	)
}

func loginStateLine(m *tui.Model) string {
	s := m.Snap()
	switch {
	case s.TSSErr != "":
		return tui.StAmber.Render(tui.OneLine(s.TSSErr))
	case s.TSS.LoggedIn():
		who := s.TSS.LoginName
		if who == "" {
			who = "this tailnet"
		}
		line := tui.StGreen.Render("Logged in as " + who)
		if s.TSS.Tailnet != "" {
			line += " " + tui.StMuted.Render("("+s.TSS.Tailnet+")")
		}
		if s.TSS.IP != "" {
			line += " " + tui.StMuted.Render("IP "+s.TSS.IP)
		}
		return line
	case s.TSS.BackendState == "NeedsMachineAuth":
		return tui.StOrange.Render("Logged in; waiting for an admin to approve this device")
	case s.TSS.LoginActive || s.TSS.AuthURL != "":
		return tui.StOrange.Render("Waiting for login approval")
	case s.TSS.LoginError != "":
		return tui.StRed.Render(tui.OneLine(s.TSS.LoginError))
	default:
		return tui.StRed.Render("Not logged in")
	}
}

func maskKey(key string) string {
	if len(key) <= 12 {
		return strings.Repeat("•", len(key))
	}
	return key[:8] + strings.Repeat("•", 6) + key[len(key)-4:]
}

func loginBadge(m *tui.Model) string {
	s := m.Snap()
	switch {
	case s.TSS.LoggedIn():
		return tui.StGreen.Render("[logged in ✓]")
	case s.TSS.LoginActive || s.TSS.AuthURL != "":
		return tui.StOrange.Render("[waiting for approval]")
	default:
		return tui.StAmber.Render("[log in ›]")
	}
}

func authKeyBadge(m *tui.Model) string {
	if m.Cfg().TailscaleAuthKey != "" {
		return tui.StCyan.Render("[saved]")
	}
	return tui.StMuted.Render("[not set]")
}

func openAuthKeyEdit(m *tui.Model) tea.Cmd {
	return OpenEdit(m, &EditModal{
		Key:    tui.SetTSKey,
		Title:  "Tailscale Auth Key (optional)",
		Secret: true,
		Help:   "A key that looks like tskey-auth-… from login.tailscale.com/admin/settings/keys. It logs this machine in without a browser. Type clear to remove a saved key.",
		Submit: saveAuthKey,
	})
}

func saveAuthKey(m *tui.Model, value string) tea.Cmd {
	if value == "" {
		m.CloseModal()
		m.SetFlash("Nothing was changed.", false, tui.FlashHint)
		return nil
	}
	if m.Snap().TSS.LoggedIn() && value != "clear" {
		m.CloseModal()
		return askOverwrite(m, func(m *tui.Model) tea.Cmd { return m.Set(tui.SetTSKeyReplace, value) })
	}
	if ed, ok := m.ActiveModal().(*EditModal); ok && ed != nil {
		ed.Token = m.Token() + 1
	}
	return m.Set(tui.SetTSKey, value)
}

func openHostnameEdit(m *tui.Model) tea.Cmd {
	return OpenEdit(m, &EditModal{
		Key:     tui.SetTSHostname,
		Title:   "Device Name",
		Current: m.Cfg().TailscaleHostname,
		Help:    "The name this server has on your tailnet. It always starts with " + tui.TailscaleHostnamePrefix + ", so typing a word makes " + tui.TailscaleHostnamePrefix + "-<word>. Blank keeps the current name; - resets it to " + tui.TailscaleHostnamePrefix + ".",
	})
}

func confirmResetNode(m *tui.Model) tea.Cmd {
	return OpenConfirm(m, &ConfirmModal{
		Title: "Forget This Device?",
		Lines: []string{
			"This deletes the Tailscale identity this server logged in with, so it",
			"has to log in again and may appear under a new name in your tailnet.",
			"",
			tui.StMuted.Render("VaultDrive clients lose remote access until the new login is done."),
		},
		Accept: "Forget it",
		Action: func(m *tui.Model) tea.Cmd { return m.Do(tui.ActTSResetNode, "", "Resetting the node…") },
	})
}

// --- Tailscale QR / Web Link Login Modal & State Machine ---

// LoginModal is the Tailscale QR/link login pop-up state.
type LoginModal struct {
	Forced    bool
	Requested bool
	SawOut    bool
	DoneAt    time.Time
	StartedAt time.Time
	Note      string
}

func (l *LoginModal) Kind() tui.ModalKind { return tui.ModalLogin }

func activeLoginState(m *tui.Model) *LoginModal {
	if l, ok := m.PluginState(loginPluginStateKey).(*LoginModal); ok {
		return l
	}
	return nil
}

// BeginLogin starts a login, warning first when one is already in place.
func BeginLogin(m *tui.Model) tea.Cmd {
	if errText := m.Snap().TSSErr; errText != "" {
		m.SetFlash("✗ "+tui.OneLine(errText), true, tui.FlashResult)
		return nil
	}
	if !m.Snap().TSS.LoggedIn() {
		return startLogin(m, false)
	}
	return askOverwrite(m, func(m *tui.Model) tea.Cmd { return startLogin(m, true) })
}

func startLogin(m *tui.Model, force bool) tea.Cmd {
	m.CloseModal()
	l := &LoginModal{Forced: force, Requested: true, StartedAt: m.Now()}
	m.SetPluginState(loginPluginStateKey, l)
	m.OpenModal(l)
	arg := ""
	if force {
		arg = "force"
	}
	return m.DoDirect(tui.ActTSLogin, arg)
}

func askOverwrite(m *tui.Model, then func(*tui.Model) tea.Cmd) tea.Cmd {
	s := m.Snap().TSS
	who := s.LoginName
	if who == "" {
		who = "an account"
	}
	tailnet := s.Tailnet
	if tailnet == "" {
		tailnet = "your tailnet"
	}
	return OpenTyped(m, &TypedModal{
		Title: "Already logged in",
		Lines: []string{
			"This server is logged in as " + tui.StWhite.Render(who) + " on " + tui.StWhite.Render(tailnet) + ".",
			"",
			"Logging in again deletes the identity it uses now, so:",
			"• VaultDrive clients lose remote access until the new login is approved.",
			"• The device may come back under a new name, such as " + m.Cfg().TailscaleHostname + "-1.",
			"",
			tui.StMuted.Render("Nothing changes if you cancel."),
		},
		Word:   "yes",
		Prompt: "Type yes to continue, Esc cancels:",
		Action: then,
	})
}

// TrackLogin watches the login state on every tick and closes the pop-up once
// the node is logged in.
func TrackLogin(m *tui.Model, now time.Time) tea.Cmd {
	l := activeLoginState(m)
	if l == nil || !l.Requested {
		return nil
	}
	loggedIn := m.Snap().TSS.LoggedIn()
	if !loggedIn {
		l.SawOut = true
		return nil
	}
	if !l.SawOut && !l.Forced {
		return nil
	}
	if l.DoneAt.IsZero() {
		l.DoneAt = now
		return nil
	}
	if now.Sub(l.DoneAt) < loginHold {
		return nil
	}
	who := m.Snap().TSS.LoginName
	if who == "" {
		who = "this tailnet"
	}
	m.SetPluginState(loginPluginStateKey, nil)
	m.CloseModal()
	m.SetFlash("✓ Logged in to Tailscale as "+who+".", false, tui.FlashResult)
	return m.Refresh()
}

func (l *LoginModal) HandleKey(m *tui.Model, msg tea.KeyPressMsg) tea.Cmd {
	switch tui.KeyName(msg) {
	case "esc", "q":
		finished := !l.DoneAt.IsZero()
		m.SetPluginState(loginPluginStateKey, nil)
		m.CloseModal()
		if finished {
			return nil
		}
		return m.Do(tui.ActTSLoginStop, "", "Cancelling the login…")
	case "r":
		l.Note = "Requested a new link."
		l.StartedAt = m.Now()
		arg := ""
		if l.Forced {
			arg = "force"
		}
		return m.DoDirect(tui.ActTSLogin, arg)
	case "o":
		url := m.Snap().TSS.AuthURL
		if url == "" {
			return nil
		}
		l.Note = "Opened the link in the browser."
		return tea.Batch(m.OpenURL(url), m.DoDirect(tui.ActTSOpenedLink, ""))
	}
	return nil
}

func (l *LoginModal) Render(m *tui.Model, cols, rows int) []string {
	s := m.Snap()
	title := "Tailscale Login"
	if l.Forced {
		title += " · replaces the current login"
	}
	w := tui.ModalWidth(cols, 70)
	inner := w - 4
	var body []string

	switch {
	case !l.DoneAt.IsZero():
		who := s.TSS.LoginName
		if who == "" {
			who = "this tailnet"
		}
		body = append(body, tui.StGreen.Render("✓ Logged in as "+who))
		if s.TSS.IP != "" {
			body = append(body, tui.StMuted.Render("IP "+s.TSS.IP+" · "+s.TS.ServeURL))
		}
	case s.TSSErr != "":
		body = append(body, tui.Wrap(tui.StAmber.Render("Checking the service… ("+tui.OneLine(s.TSSErr)+")"), inner)...)
	case s.TSS.LoginError != "" && !s.TSS.LoginActive:
		body = append(body, tui.Wrap(tui.StRed.Render("✗ "+tui.OneLine(s.TSS.LoginError)), inner)...)
		body = append(body, "", tui.StMuted.Render("Press r to try again."))
	case s.TSS.BackendState == "NeedsMachineAuth":
		body = append(body, tui.Wrap(tui.StOrange.Render("◐ Logged in; waiting for an admin to approve this device…"), inner)...)
	case s.TSS.AuthURL != "":
		qr, err := tui.RenderQR(s.TSS.AuthURL)
		if err == nil && qrFits(qr, inner, rows, 12) {
			for _, line := range qr {
				body = append(body, tui.Center(line, inner))
			}
			body = append(body, "")
		} else {
			body = append(body, tui.Wrap(tui.StMuted.Render("Enlarge the window to see the QR code, or open this link on any device:"), inner)...)
		}
		body = append(body, tui.Wrap(tui.StCyan.Render(s.TSS.AuthURL), inner)...)
		body = append(body, "", tui.StMuted.Render("Scan with your phone (Tailscale app or camera) or open the link,"))
		body = append(body, tui.StMuted.Render("then approve this server."))
	default:
		spin := loginSpinner[m.Ticks()%len(loginSpinner)]
		waited := int(m.Now().Sub(l.StartedAt).Seconds())
		body = append(body, tui.StCyan.Render(spin)+" Getting a login link from Tailscale… "+tui.StMuted.Render(strconv.Itoa(waited)+"s"))
		body = append(body, "", tui.StMuted.Render("This usually takes 5–10 seconds."))
	}

	if l.Note != "" {
		body = append(body, "", tui.StMuted.Render(l.Note))
	}
	keys := tui.StMuted.Render("Esc") + " Cancel  " + tui.StMuted.Render("r") + " New link"
	if !l.DoneAt.IsZero() {
		keys = tui.StMuted.Render("Esc") + " Close"
	} else if m.CanOpenBrowser() && s.TSS.AuthURL != "" {
		keys += "  " + tui.StMuted.Render("o") + " Open in browser"
	}
	body = append(body, "", keys)
	return tui.ClipHeight(tui.Popup(title, "", w, body), rows)
}

func qrFits(qr []string, cols, rows, reserve int) bool {
	if len(qr) == 0 {
		return false
	}
	return tui.Width(qr[0]) <= cols && len(qr)+reserve <= rows
}
