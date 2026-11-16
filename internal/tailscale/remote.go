package tailscale

// The dashboard's Tailscale actions. Each reads the current config, saves
// what it changes and sends it to the running server, and returns the
// message for the footer.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"cloudvault/internal/api/localapi"
	"cloudvault/internal/config"
)

// Remote runs the dashboard's remote-access actions. Its zero value is ready.
type Remote struct{}

// loadConfig reads the settings an action works on (a variable so tests can
// hand in a config).
var loadConfig = func() config.Config { return *config.LoadConfig() }

// sendSettings sends the Tailscale settings to the running server, which saves them
// and restarts its node, and returns the hostname it saved.
// localapi.ErrServiceDown means they are only in the config file and apply
// when the service starts.
func sendSettings(ctx context.Context, cfg config.Config, resetNode bool) (string, error) {
	defer Invalidate()
	data, _, err := localapi.CallFor(ctx, 15*time.Second, cfg, http.MethodPost, "/api/system/tailscale", map[string]any{
		"auth_key":   cfg.TailscaleAuthKey,
		"enabled":    cfg.TailscaleEnabled,
		"hostname":   cfg.TailscaleHostname,
		"https":      cfg.TailscaleHTTPS,
		"reset_node": resetNode,
	})
	if err != nil {
		return "", err
	}
	var resp struct {
		Hostname string `json:"hostname"`
	}
	// An answer without a hostname keeps the one that was sent.
	_ = json.Unmarshal(data, &resp)
	return resp.Hostname, nil
}

// saveAndSync saves cfg and sends it to the running server.
func saveAndSync(ctx context.Context, cfg config.Config, resetNode bool, what string) (string, error) {
	if err := config.SaveConfig(&cfg); err != nil {
		return "", fmt.Errorf("could not save the settings: %w", err)
	}
	_, err := sendSettings(ctx, cfg, resetNode)
	return what + " " + localapi.Applied(err), nil
}

// Toggle turns CloudVault's Tailscale node on or off.
func (Remote) Toggle(ctx context.Context) (string, error) {
	cfg := loadConfig()
	cfg.TailscaleEnabled = !cfg.TailscaleEnabled
	what := "Tailscale disabled."
	if cfg.TailscaleEnabled {
		what = "Tailscale enabled."
	}
	return saveAndSync(ctx, cfg, false, what)
}

// ToggleHTTPS switches between HTTPS with automatic certificates and plain
// HTTP on port 80.
func (Remote) ToggleHTTPS(ctx context.Context) (string, error) {
	cfg := loadConfig()
	cfg.TailscaleHTTPS = !cfg.TailscaleHTTPS
	what := "HTTP mode (port 80) enabled."
	if cfg.TailscaleHTTPS {
		what = "HTTPS with automatic certificates enabled."
	}
	return saveAndSync(ctx, cfg, false, what)
}

// login asks the running server to start an interactive login; force
// replaces the current login.
func login(ctx context.Context, force bool) (string, error) {
	_, _, err := localapi.CallFor(ctx, 30*time.Second, loadConfig(), http.MethodPost, "/api/system/tailscale/login", map[string]bool{"force": force})
	if err != nil {
		return "", err
	}
	return "Waiting for the login link...", nil
}

// Login starts an interactive login (QR code or web link).
func (Remote) Login(ctx context.Context) (string, error) { return login(ctx, false) }

// LoginAgain starts an interactive login that replaces the current one.
func (Remote) LoginAgain(ctx context.Context) (string, error) { return login(ctx, true) }

// CancelLogin stops a login that is waiting for approval.
func (Remote) CancelLogin(ctx context.Context) (string, error) {
	_, _, err := localapi.CallFor(ctx, 10*time.Second, loadConfig(), http.MethodPost, "/api/system/tailscale/login", map[string]bool{"cancel": true})
	if err != nil {
		return "", err
	}
	return "Login cancelled. The saved settings were not changed.", nil
}

// OpenedLink tells the server the login link was opened from the dashboard,
// so it records the login method.
func OpenedLink(ctx context.Context) error {
	_, _, err := localapi.CallFor(ctx, 5*time.Second, loadConfig(), http.MethodPost, "/api/system/tailscale/login", map[string]bool{"opened_link": true})
	return err
}

// Forget deletes the node's identity, so it logs in fresh.
func (Remote) Forget(ctx context.Context) (string, error) {
	_, err := sendSettings(ctx, loadConfig(), true)
	if errors.Is(err, localapi.ErrServiceDown) {
		if rerr := os.RemoveAll(DefaultStateDir()); rerr != nil {
			return "", fmt.Errorf("deleting the Tailscale identity: %w", rerr)
		}
		err = nil
	}
	if err != nil {
		return "", err
	}
	return "This device was forgotten. Log in again with [2].", nil
}

// setKey saves an auth key ("clear" removes it); replace also deletes the
// current login.
func setKey(ctx context.Context, value string, replace bool) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", errors.New("paste a key, or type clear to remove the saved one")
	}
	cfg := loadConfig()
	if strings.EqualFold(value, "clear") {
		cfg.TailscaleAuthKey = ""
		return saveAndSync(ctx, cfg, false, "Auth key cleared.")
	}
	cfg.TailscaleAuthKey = value
	cfg.TailscaleEnabled = true
	return saveAndSync(ctx, cfg, replace, "Auth key saved; embedded Tailscale enabled.")
}

// SetAuthKey saves an auth key that logs the node in without a browser.
func (Remote) SetAuthKey(ctx context.Context, value string) (string, error) {
	return setKey(ctx, value, false)
}

// ReplaceAuthKey saves an auth key and replaces the current login with it.
func (Remote) ReplaceAuthKey(ctx context.Context, value string) (string, error) {
	return setKey(ctx, value, true)
}

// SetName saves the device name (always cloudvault[-suffix]).
func (Remote) SetName(ctx context.Context, value string) (string, error) {
	full, err := config.NormalizeHostname(strings.TrimSpace(value))
	if err != nil {
		return "", fmt.Errorf("checking the name: %w", err)
	}
	cfg := loadConfig()
	cfg.TailscaleHostname = full
	if err := config.SaveConfig(&cfg); err != nil {
		return "", fmt.Errorf("could not save the settings: %w", err)
	}
	saved, serr := sendSettings(ctx, cfg, false)
	if saved != "" {
		full = saved
	}
	msg := "Hostname set to " + full + ". "
	if serr == nil {
		msg += "The node restarted with it."
	} else {
		msg += "It applies when the node restarts."
	}
	return msg + ` If the name is taken in your tailnet, Tailscale adds "-1".`, nil
}
