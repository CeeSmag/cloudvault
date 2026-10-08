package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"time"
)

// Dashboard → [4] Tailscale Setup. The server process owns the Tailscale node,
// so every action goes through its local API (/api/system/tailscale*); the
// dashboard only shows the result. Changes made while the service is stopped
// are saved and apply when it starts.

// ---------------------------------------------------------------------------
// Talking to the running service
// ---------------------------------------------------------------------------

var errServiceDown = errors.New("CloudVault service is not running; start it with [1] first")

// callService sends a request to the local CloudVault service with the
// dashboard's credentials. Errors are written for the user: not running,
// no answer in time, wrong password, or the server's own message.
func callService(cfg *Config, method, path string, payload any, timeout time.Duration) ([]byte, int, error) {
	var body io.Reader
	if payload != nil {
		data, err := json.Marshal(payload)
		if err != nil {
			return nil, 0, err
		}
		body = bytes.NewReader(data)
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, "http://"+formatListenAddr(cfg.ListenAddr)+path, body)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	if cfg.MasterPassword != "" {
		req.Header.Set("Authorization", "Bearer "+cfg.MasterPassword)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		var opErr *net.OpError
		switch {
		case errors.Is(err, syscall.ECONNREFUSED), errors.As(err, &opErr) && opErr.Op == "dial":
			return nil, 0, errServiceDown
		case errors.Is(err, context.DeadlineExceeded):
			return nil, 0, fmt.Errorf("the CloudVault service did not answer within %s", timeout)
		}
		return nil, 0, fmt.Errorf("could not reach the CloudVault service: %w", err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 400 {
		var e struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(data, &e)
		switch {
		case resp.StatusCode == http.StatusUnauthorized:
			return data, resp.StatusCode, errors.New("the running service did not accept the dashboard's password (it may still use an old one); restart it with [r]")
		case e.Error != "":
			return data, resp.StatusCode, errors.New(e.Error)
		default:
			return data, resp.StatusCode, fmt.Errorf("the service answered %s", resp.Status)
		}
	}
	return data, resp.StatusCode, nil
}

// tsServiceStatus is GET /api/system/tailscale.
type tsServiceStatus struct {
	Enabled      bool   `json:"enabled"`
	Connected    bool   `json:"connected"`
	IP           string `json:"ip"`
	MagicDNS     string `json:"magic_dns"`
	ServeURL     string `json:"serve_url"`
	AuthURL      string `json:"auth_url"`
	Hostname     string `json:"hostname"`
	HTTPSEnabled bool   `json:"https_enabled"`
	HasAuthKey   bool   `json:"has_auth_key"`
	BackendState string `json:"backend_state"`
	LoginName    string `json:"login_name"`
	Tailnet      string `json:"tailnet"`
	LoginActive  bool   `json:"login_active"`
	LoginError   string `json:"login_error"`
	LoginMethod  string `json:"login_method"`
}

// loggedIn: the node runs. A service from before backend_state existed only
// reports "connected", which means the same.
func (s tsServiceStatus) loggedIn() bool {
	return s.BackendState == tsStateRunning || (s.BackendState == "" && s.Connected)
}

// loginMethodText describes how the server logged in. Tailscale does not
// tell whether a link was scanned as a QR code or opened, so those share a label.
func loginMethodText(method string, hasKey bool) string {
	switch method {
	case "auth_key":
		return "Auth key"
	case "interactive":
		return "QR code / web link"
	case "web_link":
		return "Web link (opened from the dashboard)"
	}
	if hasKey {
		return "Not recorded (logged in before CloudVault recorded this; an auth key is saved)"
	}
	return "Not recorded (logged in before CloudVault recorded this)"
}

func fetchTailscaleStatus(cfg *Config) (tsServiceStatus, error) {
	var st tsServiceStatus
	data, _, err := callService(cfg, http.MethodGet, "/api/system/tailscale", nil, 3*time.Second)
	if err != nil {
		return st, err
	}
	if err := json.Unmarshal(data, &st); err != nil {
		return st, fmt.Errorf("unexpected answer from the service: %w", err)
	}
	return st, nil
}

// syncTailscaleWithRunningServer sends the Tailscale settings to the
// running service (which saves them and restarts its node) and returns the
// hostname the service saved. errServiceDown means the settings are only in
// the config file and apply when the service starts.
func syncTailscaleWithRunningServer(cfg *Config, resetNode bool) (string, error) {
	defer invalidateTailscaleCache()
	data, _, err := callService(cfg, http.MethodPost, "/api/system/tailscale", map[string]any{
		"auth_key":   cfg.TailscaleAuthKey,
		"enabled":    cfg.TailscaleEnabled,
		"hostname":   cfg.TailscaleHostname,
		"https":      cfg.TailscaleHTTPS,
		"reset_node": resetNode,
	}, 15*time.Second)
	if err != nil {
		return "", err
	}
	var resp struct {
		Hostname string `json:"hostname"`
	}
	_ = json.Unmarshal(data, &resp)
	return resp.Hostname, nil
}

// reportApplied prints how a saved Tailscale change was applied.
func reportApplied(err error) {
	switch {
	case err == nil:
		fmt.Printf("%s✓ Applied to the running service.%s\n", ansiBrightGreen, ansiReset)
	case errors.Is(err, errServiceDown):
		fmt.Printf("%sSaved. The CloudVault service is not running; the change applies when it starts.%s\n", colYellow, ansiReset)
	default:
		fmt.Printf("%s✗ Saved, but the running service was not updated: %v%s\n", ansiBrightRed, err, ansiReset)
	}
}

// saveConfigReported saves cfg and prints a failure; it returns success.
func saveConfigReported(cfg *Config) bool {
	if err := saveConfig(cfg); err != nil {
		fmt.Printf("%s✗ Could not save the settings to %s: %v%s\n", ansiBrightRed, configFilePath(), err, ansiReset)
		return false
	}
	return true
}

// loginStateLine is the status line at the top of the Tailscale menu.
func loginStateLine(st tsServiceStatus, err error) string {
	switch {
	case err != nil:
		return fmt.Sprintf("%s%v%s", colYellow, err, ansiReset)
	case st.loggedIn():
		who := st.LoginName
		if who == "" {
			who = "unknown account"
		}
		if st.Tailnet != "" {
			who += " (" + st.Tailnet + ")"
		}
		return fmt.Sprintf("%sLogged in as %s, IP %s%s", colNeonGreen, who, st.IP, ansiReset)
	case st.BackendState == tsStateNeedsMachineAuth:
		return fmt.Sprintf("%sWaiting for login approval%s", colOrange, ansiReset)
	case st.LoginActive || st.AuthURL != "":
		return fmt.Sprintf("%sWaiting for login approval%s", colOrange, ansiReset)
	default:
		return fmt.Sprintf("%sNot logged in%s", colYellow, ansiReset)
	}
}

// ---------------------------------------------------------------------------
// The submenu
// ---------------------------------------------------------------------------

// handleTailscaleConfiguration is dashboard option [4].
func handleTailscaleConfiguration(cfg *Config, reader *bufio.Reader) {
	for {
		fmt.Print("\033[H\033[2J") // Clear screen
		st, stErr := fetchTailscaleStatus(cfg)

		fmt.Printf("\n%s=======================================================%s\n", ansiBorderCol, ansiReset)
		fmt.Printf("   %sCloudVault Embedded Tailscale Configuration%s\n", ansiBrightCyan, ansiReset)
		fmt.Printf("%s=======================================================%s\n", ansiBorderCol, ansiReset)
		fmt.Printf("  %s\n", loginStateLine(st, stErr))
		if stErr == nil && st.loggedIn() {
			fmt.Printf("  Login method: %s%s%s\n", colWhite, loginMethodText(st.LoginMethod, st.HasAuthKey), ansiReset)
		}
		fmt.Println()

		statusStr := fmt.Sprintf("%sDisabled ✗%s", colRed, ansiReset)
		if cfg.TailscaleEnabled {
			statusStr = fmt.Sprintf("%sEnabled ✓%s", colNeonGreen, ansiReset)
		}
		fmt.Printf("  • Embedded Mode:  %s\n", statusStr)
		if stErr == nil && st.ServeURL != "" && st.loggedIn() {
			fmt.Printf("  • Remote URL:     %s%s%s\n", ansiBrightGreen, st.ServeURL, ansiReset)
		}
		keyDisplay := fmt.Sprintf("%s[Not set, optional]%s", colMuted, ansiReset)
		if cfg.TailscaleAuthKey != "" {
			masked := cfg.TailscaleAuthKey
			if len(masked) > 12 {
				masked = masked[:8] + "..." + masked[len(masked)-4:]
			}
			keyDisplay = fmt.Sprintf("%s%s [Configured ✓]%s", colCyan, masked, ansiReset)
		}
		fmt.Printf("  • Auth Key:       %s\n", keyDisplay)
		fmt.Printf("  • Hostname:       %s%s%s\n", colWhite, cfg.TailscaleHostname, ansiReset)
		httpsStr := fmt.Sprintf("%sEnabled (Let's Encrypt auto-certs)%s", colNeonGreen, ansiReset)
		if !cfg.TailscaleHTTPS {
			httpsStr = fmt.Sprintf("%sDisabled (HTTP port 80 only)%s", colYellow, ansiReset)
		}
		fmt.Printf("  • HTTPS Mode:     %s\n", httpsStr)

		fmt.Printf("\n%s-------------------------------------------------------%s\n", ansiBorderCol, ansiReset)
		if stErr == nil && st.loggedIn() {
			fmt.Printf("  %s[1]%s Log In / Re-login (QR code or web link)  %s(already logged in; only to replace the login)%s\n", colCyan, ansiReset, colMuted, ansiReset)
		} else {
			fmt.Printf("  %s[1]%s Log In / Re-login (QR code or web link)\n", colCyan, ansiReset)
		}
		fmt.Printf("  %s[2]%s Set Auth Key (optional)\n", colCyan, ansiReset)
		fmt.Printf("  %s[3]%s Toggle Embedded Tailscale\n", colCyan, ansiReset)
		fmt.Printf("  %s[4]%s Change Hostname\n", colCyan, ansiReset)
		fmt.Printf("  %s[5]%s Toggle HTTPS Auto-Certificates\n", colCyan, ansiReset)
		fmt.Printf("  %s[6]%s Reset Node State\n", colCyan, ansiReset)
		fmt.Printf("  %s[7]%s Reset All Settings      %s[Danger]%s\n", colCyan, ansiReset, colRed, ansiReset)
		fmt.Printf("  %s[b]%s Back\n", colCyan, ansiReset)
		fmt.Printf("%s-------------------------------------------------------%s\n", ansiBorderCol, ansiReset)
		fmt.Print("Select an option [1-7, b]: ")

		choice, err := reader.ReadString('\n')
		if err != nil && choice == "" {
			return
		}
		switch strings.ToLower(strings.TrimSpace(choice)) {
		case "1":
			tailscaleLoginScreen(cfg, reader)
		case "2":
			actionSetAuthKey(cfg, reader)
		case "3":
			cfg.TailscaleEnabled = !cfg.TailscaleEnabled
			if saveConfigReported(cfg) {
				_, err := syncTailscaleWithRunningServer(cfg, false)
				state := "disabled"
				if cfg.TailscaleEnabled {
					state = "enabled"
				}
				fmt.Printf("\n%s✓ Embedded Tailscale %s.%s\n", ansiBrightGreen, state, ansiReset)
				reportApplied(err)
			}
			time.Sleep(1500 * time.Millisecond)
		case "4":
			actionChangeHostname(cfg, reader)
		case "5":
			cfg.TailscaleHTTPS = !cfg.TailscaleHTTPS
			if saveConfigReported(cfg) {
				_, err := syncTailscaleWithRunningServer(cfg, false)
				msg := "HTTPS with auto Let's Encrypt certificates enabled"
				if !cfg.TailscaleHTTPS {
					msg = "HTTP mode (port 80) enabled"
				}
				fmt.Printf("\n%s✓ %s.%s\n", ansiBrightGreen, msg, ansiReset)
				reportApplied(err)
			}
			time.Sleep(1500 * time.Millisecond)
		case "6":
			actionResetNodeState(cfg, reader)
		case "7":
			actionResetAllSettings(cfg, reader)
		case "b", "q", "exit", "":
			invalidateTailscaleCache()
			return
		}
	}
}

// ---------------------------------------------------------------------------
// [1] Log in with a QR code or web link
// ---------------------------------------------------------------------------

// confirmOverwriteLogin shows the overwrite warning when the node is already
// logged in. It returns true to go ahead: always when not logged in, and
// only on a typed "yes" otherwise.
func confirmOverwriteLogin(out io.Writer, reader *bufio.Reader, st tsServiceStatus) bool {
	if !st.loggedIn() {
		return true
	}
	account := st.LoginName
	if account == "" {
		account = "an unknown account"
	}
	if st.Tailnet != "" {
		account += " (" + st.Tailnet + ")"
	}
	fmt.Fprintf(out, "\n%sCloudVault is already logged in to Tailscale as %s.%s\n", ansiBold+colYellow, account, ansiReset)
	fmt.Fprintf(out, "Logging in again %sOVERWRITES%s the existing login: this server's Tailscale identity is deleted and a\n", colRed, ansiReset)
	fmt.Fprintln(out, "new device is registered. VaultDrive clients lose the connection until the new login completes.")
	fmt.Fprintf(out, "If the old device is not removed in the Tailscale admin console, the new one may be named\n")
	fmt.Fprintf(out, "%s-1 (VaultDrive finds servers named %s*, and two online ones make it ask the user).\n", tailscaleHostnamePrefix, tailscaleHostnamePrefix)
	fmt.Fprint(out, "Type 'yes' to continue, anything else cancels: ")
	answer, _ := reader.ReadString('\n')
	return strings.TrimSpace(answer) == "yes"
}

var loginSpinner = []string{"◐", "◓", "◑", "◒"}

// tailscaleLoginScreen runs the login on the server and shows its progress:
// a QR code and link, approval state, then the result.
func tailscaleLoginScreen(cfg *Config, reader *bufio.Reader) {
	st, err := fetchTailscaleStatus(cfg)
	if err != nil {
		fmt.Printf("\n%s✗ %v%s\n", ansiBrightRed, err, ansiReset)
		pauseForEnter(reader)
		return
	}
	force := st.loggedIn()
	if !confirmOverwriteLogin(os.Stdout, reader, st) {
		fmt.Printf("%sCancelled. Nothing was changed.%s\n", colYellow, ansiReset)
		time.Sleep(1500 * time.Millisecond)
		return
	}
	if err := startServiceLogin(cfg, force); err != nil {
		fmt.Printf("\n%s✗ Could not start the login: %v%s\n", ansiBrightRed, err, ansiReset)
		pauseForEnter(reader)
		return
	}

	if err := setTerminalRaw(true); err == nil {
		defer func() { _ = setTerminalRaw(false) }()
	}
	canOpen := hasGraphicalSession()
	started := time.Now()
	failures := 0
	note := ""
	lastScreen := ""
	for tick := 0; ; tick++ {
		st, err = fetchTailscaleStatus(cfg)
		if err != nil {
			failures++
			if failures >= 5 {
				fmt.Printf("\r\n%s✗ Lost contact with the CloudVault service: %v%s\r\n", ansiBrightRed, err, ansiReset)
				waitForReturnKey()
				return
			}
		} else {
			failures = 0
		}

		if err == nil && st.loggedIn() {
			fmt.Print("\033[H\033[2J")
			who := st.LoginName
			if st.Tailnet != "" {
				who += " (" + st.Tailnet + ")"
			}
			fmt.Printf("\r\n  %s✓ Logged in as %s, IP %s, %s%s\r\n", ansiBrightGreen, who, st.IP, st.ServeURL, ansiReset)
			if fresh := loadConfig(); fresh != nil {
				*cfg = *fresh // the service saved Tailscale as enabled
			}
			fmt.Print("\r\n  Press Enter to return.\r\n")
			waitForReturnKey()
			return
		}

		screen := loginScreenText(st, err, time.Since(started), tick, canOpen, note)
		if screen != lastScreen {
			fmt.Print("\033[H\033[2J" + screen)
			lastScreen = screen
		}

		switch key := readDashboardKey(1 * time.Second); key {
		case "q", "esc", "\x1b":
			fmt.Printf("\r\n  Cancelling the login…\r\n")
			if _, _, cerr := callService(cfg, http.MethodPost, "/api/system/tailscale/login", map[string]bool{"cancel": true}, 10*time.Second); cerr != nil {
				fmt.Printf("\r\n%s✗ Could not cancel the login on the service: %v%s\r\n", ansiBrightRed, cerr, ansiReset)
			} else {
				fmt.Printf("\r\n%sLogin cancelled. The saved settings were not changed.%s\r\n", colYellow, ansiReset)
			}
			time.Sleep(1500 * time.Millisecond)
			invalidateTailscaleCache()
			return
		case "r":
			// A new link from a fresh login (never overwrites a completed login).
			if err := startServiceLogin(cfg, false); err != nil {
				note = "Could not get a new link: " + err.Error()
			} else {
				note, started = "Requested a new link.", time.Now()
			}
		case "o":
			if canOpen && st.AuthURL != "" {
				if err := openURLInBrowser(st.AuthURL); err != nil {
					note = "Could not open a browser: " + err.Error()
				} else {
					note = "Opened the link in the browser."
					_, _, _ = callService(cfg, http.MethodPost, "/api/system/tailscale/login", map[string]bool{"opened_link": true}, 5*time.Second)
				}
			}
		}
	}
}

func startServiceLogin(cfg *Config, force bool) error {
	_, _, err := callService(cfg, http.MethodPost, "/api/system/tailscale/login", map[string]bool{"force": force}, 30*time.Second)
	return err
}

// loginScreenText renders the login screen (with "\r\n" line ends: the
// terminal is in raw mode while it is shown).
func loginScreenText(st tsServiceStatus, fetchErr error, elapsed time.Duration, tick int, canOpen bool, note string) string {
	var b strings.Builder
	line := func(format string, args ...any) {
		fmt.Fprintf(&b, format+"\r\n", args...)
	}
	line("")
	line("  %sTailscale Login%s", ansiBrightCyan, ansiReset)
	line("")
	switch {
	case fetchErr != nil:
		line("  %sChecking the service… (%v)%s", colYellow, fetchErr, ansiReset)
	case st.LoginError != "" && !st.LoginActive:
		line("  %s✗ %s%s", ansiBrightRed, st.LoginError, ansiReset)
		line("")
		line("  Press r to try again.")
	case st.BackendState == tsStateNeedsMachineAuth:
		line("  %s◐ Logged in; waiting for an admin to approve this device in the Tailscale admin console.%s", colOrange, ansiReset)
	case st.AuthURL != "":
		cols, rows := getTerminalSize()
		qr, err := renderQR(st.AuthURL)
		if err == nil && qrFits(qr, cols, rows, 12) {
			for _, l := range qr {
				line("  %s", l)
			}
		} else {
			line("  %s(Enlarge the window to see the QR code.)%s", colMuted, ansiReset)
		}
		line("")
		line("  %s%s%s", colUnderline, st.AuthURL, ansiReset)
		line("")
		line("  Scan with your phone (Tailscale app or camera) or open the link, then approve this server.")
	default:
		frame := loginSpinner[tick%len(loginSpinner)]
		line("  %s Getting a login link from Tailscale… %ds", frame, int(elapsed.Seconds()))
	}
	line("")
	if note != "" {
		line("  %s", note)
	}
	keys := "  [q/Esc] cancel   [r] new link"
	if canOpen {
		keys += "   [o] open in a browser"
	}
	line("%s%s%s", colMuted, keys, ansiReset)
	return b.String()
}

// openURLInBrowser opens url with the desktop's opener and reports failure
// (it waits for xdg-open, which exits non-zero when nothing could open it).
func openURLInBrowser(url string) error {
	check := checkDesktopEnvironmentWithBrowser()
	if !check.Available {
		return errors.New(strings.SplitN(check.Reason, "\n", 2)[0])
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, check.Opener, append(append([]string{}, check.Args...), url)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		msg := strings.TrimSpace(string(out))
		if msg == "" {
			msg = err.Error()
		}
		return errors.New(msg)
	}
	return nil
}

// ---------------------------------------------------------------------------
// [2] Auth key, [4] hostname, [6] node reset, [7] reset all
// ---------------------------------------------------------------------------

func actionSetAuthKey(cfg *Config, reader *bufio.Reader) {
	fmt.Printf("\n%s[2] Set Auth Key (optional)%s\n", ansiBrightCyan, ansiReset)
	fmt.Println("An auth key is not required: [1] logs in with a QR code or link.")
	fmt.Println("Keys are created at https://login.tailscale.com/admin/settings/keys")
	fmt.Print("Paste the key (or type 'clear' to remove it, leave blank to cancel): ")
	keyInput, _ := reader.ReadString('\n')
	keyInput = strings.TrimSpace(keyInput)
	switch keyInput {
	case "":
		return
	case "clear":
		cfg.TailscaleAuthKey = ""
		if saveConfigReported(cfg) {
			_, err := syncTailscaleWithRunningServer(cfg, false)
			fmt.Printf("%s✓ Auth key cleared.%s\n", ansiBrightGreen, ansiReset)
			reportApplied(err)
		}
		time.Sleep(1500 * time.Millisecond)
		return
	}

	// A key only logs in a node without an identity: when logged in, using
	// it means replacing the current login.
	resetNode := false
	if st, err := fetchTailscaleStatus(cfg); err == nil && st.loggedIn() {
		if !confirmOverwriteLogin(os.Stdout, reader, st) {
			fmt.Printf("%sCancelled. Nothing was changed.%s\n", colYellow, ansiReset)
			time.Sleep(1500 * time.Millisecond)
			return
		}
		resetNode = true
	}
	cfg.TailscaleAuthKey = keyInput
	cfg.TailscaleEnabled = true
	if !saveConfigReported(cfg) {
		pauseForEnter(reader)
		return
	}
	_, err := syncTailscaleWithRunningServer(cfg, resetNode)
	fmt.Printf("%s✓ Auth key saved. Embedded Tailscale enabled.%s\n", ansiBrightGreen, ansiReset)
	reportApplied(err)
	time.Sleep(2 * time.Second)
}

func actionChangeHostname(cfg *Config, reader *bufio.Reader) {
	fmt.Printf("\n%s[4] Change Hostname%s\n", ansiBrightCyan, ansiReset)
	fmt.Printf("Hostname: %s-[ your name ]\n", tailscaleHostnamePrefix)
	fmt.Printf("Current:  %s%s%s\n", colWhite, cfg.TailscaleHostname, ansiReset)
	fmt.Printf("VaultDrive finds this server by the %q prefix, so only the part after it can be changed.\n", tailscaleHostnamePrefix+"-")
	fmt.Print("Your name (blank keeps the current one, '-' for plain \"" + tailscaleHostnamePrefix + "\"): ")
	input, _ := reader.ReadString('\n')
	input = strings.TrimSpace(input)
	if input == "" {
		return
	}
	full, err := normalizeHostname(input)
	if err != nil {
		fmt.Printf("%s✗ %v. Nothing was changed.%s\n", ansiBrightRed, err, ansiReset)
		pauseForEnter(reader)
		return
	}
	if full == cfg.TailscaleHostname {
		fmt.Printf("The hostname is already %s.\n", full)
		time.Sleep(1500 * time.Millisecond)
		return
	}
	cfg.TailscaleHostname = full
	if !saveConfigReported(cfg) {
		pauseForEnter(reader)
		return
	}
	saved, err := syncTailscaleWithRunningServer(cfg, false)
	if saved != "" && saved != full {
		cfg.TailscaleHostname = saved
		full = saved
	}
	fmt.Printf("%s✓ Hostname set to %s.%s\n", ansiBrightGreen, full, ansiReset)
	if err == nil {
		fmt.Println("It applies when the Tailscale node restarts; the running service has restarted it now.")
	} else {
		reportApplied(err)
		fmt.Println("It applies when the Tailscale node restarts.")
	}
	fmt.Println("If a device with this name already exists in your tailnet, Tailscale adds \"-1\";")
	fmt.Println("delete the old device in the Tailscale admin console to get the name back.")
	pauseForEnter(reader)
}

func actionResetNodeState(cfg *Config, reader *bufio.Reader) {
	fmt.Printf("\n%s[6] Reset Node State%s\n", ansiBrightCyan, ansiReset)
	fmt.Print("Delete this server's Tailscale identity so it registers as a new device? [y/N]: ")
	conf, _ := reader.ReadString('\n')
	if strings.ToLower(strings.TrimSpace(conf)) != "y" {
		return
	}
	_, err := syncTailscaleWithRunningServer(cfg, true)
	switch {
	case err == nil:
		fmt.Printf("%s✓ Node state wiped. Log in again with [1].%s\n", ansiBrightGreen, ansiReset)
	case errors.Is(err, errServiceDown):
		// No node is running, so the state can be deleted here.
		if rerr := resetEmbeddedTailscaleState(); rerr != nil {
			fmt.Printf("%s✗ %v%s\n", ansiBrightRed, rerr, ansiReset)
		} else {
			fmt.Printf("%s✓ Node state wiped. Log in with [1] after starting the service.%s\n", ansiBrightGreen, ansiReset)
		}
	default:
		fmt.Printf("%s✗ Could not reset the node: %v%s\n", ansiBrightRed, err, ansiReset)
	}
	pauseForEnter(reader)
}

// actionResetAllSettings is [7]: delete the config and the Tailscale
// identity (through the running service, so its node stops first), then
// run the first-time setup.
func actionResetAllSettings(cfg *Config, reader *bufio.Reader) {
	fmt.Print("\033[H\033[2J")
	fmt.Printf("%s╭───────────────────────────────────────────────────────────────╮%s\n", colRed, ansiReset)
	fmt.Printf("%s│                   Reset All Settings                          │%s\n", ansiBold+colRed, ansiReset)
	fmt.Printf("%s╰───────────────────────────────────────────────────────────────╯%s\n\n", colRed, ansiReset)
	fmt.Println("This deletes:")
	fmt.Printf("  • the config file %s:\n", configFilePath())
	fmt.Println("    master password, app passwords, port, storage path setting,")
	fmt.Println("    upload and trash limits, Tailscale settings")
	fmt.Printf("  • this server's Tailscale identity (%s)\n\n", getTailscaleStateDir())
	fmt.Printf("%sNOT touched:%s your stored files (%s), the trash,\n", ansiBold+colNeonGreen, ansiReset, cfg.StorageDir)
	fmt.Println("and the installed program and service.")
	fmt.Println("\nAfterwards you set a new master password; the service serves nothing until then.")
	fmt.Print("\nType 'reset' to continue, anything else cancels: ")
	answer, _ := reader.ReadString('\n')
	if strings.TrimSpace(answer) != "reset" {
		fmt.Printf("%sCancelled. Nothing was changed.%s\n", colYellow, ansiReset)
		time.Sleep(1500 * time.Millisecond)
		return
	}

	_, _, err := callService(cfg, http.MethodPost, "/api/system/reset", map[string]any{}, 30*time.Second)
	serviceWasRunning := err == nil
	switch {
	case err == nil:
	case errors.Is(err, errServiceDown):
		if lerr := resetAllSettingsFiles(); lerr != nil {
			fmt.Printf("%s✗ %v%s\n", ansiBrightRed, lerr, ansiReset)
			pauseForEnter(reader)
			return
		}
	default:
		fmt.Printf("%s✗ Nothing was reset: %v%s\n", ansiBrightRed, err, ansiReset)
		pauseForEnter(reader)
		return
	}
	invalidateTailscaleCache()
	fmt.Printf("%s✓ All settings were reset.%s\n", ansiBrightGreen, ansiReset)

	fresh := loadConfig()
	*cfg = *fresh
	if err := ensureMasterPassword(cfg, reader, os.Stdout); err != nil {
		fmt.Printf("%s✗ %v. Set a password with [3] before starting the service.%s\n", ansiBrightRed, err, ansiReset)
		pauseForEnter(reader)
		return
	}
	if serviceWasRunning {
		fmt.Println("\nThe running service is locked until it restarts with the new settings.")
		fmt.Print("Restart it now? [Y/n]: ")
		ans, _ := reader.ReadString('\n')
		if a := strings.ToLower(strings.TrimSpace(ans)); a == "" || a == "y" || a == "yes" {
			actionRestartService()
		} else {
			fmt.Println("Restart it later with [r] on the main dashboard.")
			time.Sleep(1500 * time.Millisecond)
		}
	}
}

func pauseForEnter(reader *bufio.Reader) {
	fmt.Print("\nPress Enter to continue...")
	_, _ = reader.ReadString('\n')
}
