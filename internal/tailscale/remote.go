package tailscale

// The dashboard's Tailscale actions. Each reads the current config, saves
// what it changes atomically via config.Update and sends it to the running
// server via localapi.Client, returning the message for the footer.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"cloudvault/internal/api/localapi"
	"cloudvault/internal/config"
)

// Remote runs the dashboard's remote-access actions. Its zero value is ready.
type Remote struct {
	API     *localapi.Client
	OpenURL func(string) error
}

func (r Remote) client() *localapi.Client {
	if r.API != nil {
		return r.API
	}
	return localapi.NewClient()
}

// loadConfig reads the settings an action works on (a variable so tests can
// hand in a config).
var loadConfig = func() config.Config { return *config.LoadConfig() }

// sendSettings sends the Tailscale settings to the running server, which saves
// them and restarts its node, and returns the hostname it saved.
// localapi.ErrServiceDown means they are only in the config file and apply
// when the service starts.
func (r Remote) sendSettings(ctx context.Context, cfg config.Config, resetNode bool) (string, error) {
	defer Invalidate()
	authKey := cfg.TailscaleAuthKey
	enabled := cfg.TailscaleEnabled
	hostname := cfg.TailscaleHostname
	https := cfg.TailscaleHTTPS
	resp, err := r.client().UpdateTailscale(ctx, cfg, localapi.TailscaleUpdate{
		AuthKey:   &authKey,
		Enabled:   &enabled,
		Hostname:  &hostname,
		HTTPS:     &https,
		ResetNode: resetNode,
	})
	if err != nil {
		return "", err
	}
	return resp.Hostname, nil
}

// updateAndSync atomically applies mut to the config file and syncs the
// resulting Tailscale settings to the running server.
func (r Remote) updateAndSync(ctx context.Context, mut func(*config.Config), resetNode bool, what string) (string, error) {
	if err := config.Update(mut); err != nil {
		return "", fmt.Errorf("could not save the settings: %w", err)
	}
	_, err := r.sendSettings(ctx, loadConfig(), resetNode)
	return what + " " + localapi.FormatApplyStatus(err), nil
}

// Toggle turns CloudVault's Tailscale node on or off.
func (r Remote) Toggle(ctx context.Context) (string, error) {
	next := !loadConfig().TailscaleEnabled
	what := "Tailscale disabled."
	if next {
		what = "Tailscale enabled."
	}
	return r.updateAndSync(ctx, func(c *config.Config) { c.TailscaleEnabled = next }, false, what)
}

// ToggleHTTPS switches between HTTPS with automatic certificates and plain
// HTTP on port 80.
func (r Remote) ToggleHTTPS(ctx context.Context) (string, error) {
	next := !loadConfig().TailscaleHTTPS
	what := "HTTP mode (port 80) enabled."
	if next {
		what = "HTTPS with automatic certificates enabled."
	}
	return r.updateAndSync(ctx, func(c *config.Config) { c.TailscaleHTTPS = next }, false, what)
}

// login asks the running server to start an interactive login; force
// replaces the current login.
func (r Remote) login(ctx context.Context, force bool) (string, error) {
	err := r.client().TailscaleLogin(ctx, 30*time.Second, loadConfig(), localapi.TailscaleLoginRequest{Force: force})
	if err != nil {
		return "", err
	}
	return "Waiting for the login link...", nil
}

// Login starts an interactive login (QR code or web link).
func (r Remote) Login(ctx context.Context) (string, error) { return r.login(ctx, false) }

// LoginAgain starts an interactive login that replaces the current one.
func (r Remote) LoginAgain(ctx context.Context) (string, error) { return r.login(ctx, true) }

// CancelLogin stops a login that is waiting for approval.
func (r Remote) CancelLogin(ctx context.Context) (string, error) {
	err := r.client().TailscaleLogin(ctx, 10*time.Second, loadConfig(), localapi.TailscaleLoginRequest{Cancel: true})
	if err != nil {
		return "", err
	}
	return "Login cancelled. The saved settings were not changed.", nil
}

// OpenedLink tells the server the login link was opened from the dashboard,
// so it records the login method.
func OpenedLink(ctx context.Context) error {
	return (Remote{}).OpenedLink(ctx)
}

// OpenedLink tells the server the login link was opened from the dashboard.
func (r Remote) OpenedLink(ctx context.Context) error {
	return r.client().TailscaleLogin(ctx, 5*time.Second, loadConfig(), localapi.TailscaleLoginRequest{OpenedLink: true})
}

// OpenLoginLink opens the active Tailscale login link in the browser and tells
// the server so it records how the login was performed.
func (r Remote) OpenLoginLink(ctx context.Context) (string, error) {
	st := ReadWith(ctx, loadConfig(), r.client())
	u := st.Service.AuthURL
	if u == "" {
		return "", errors.New("there is no login link yet; wait for it or press r for a new one")
	}
	if !strings.HasPrefix(u, "https://") || strings.ContainsAny(u, " \t\r\n\x00") {
		return "", errors.New("refusing to open unexpected login URL")
	}
	if r.OpenURL == nil {
		return "", errors.New("could not open a browser; open the link on any device")
	}
	if err := r.OpenURL(u); err != nil {
		return "", fmt.Errorf("could not open a browser (%w); open the link on any device", err)
	}
	// Best effort: only the recorded login method depends on it.
	_ = r.OpenedLink(ctx)
	return "Opened the login link in the browser.", nil
}

// Forget deletes the node's identity, so it logs in fresh.
func (r Remote) Forget(ctx context.Context) (string, error) {
	_, err := r.sendSettings(ctx, loadConfig(), true)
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
func (r Remote) setKey(ctx context.Context, value string, replace bool) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", errors.New("paste a key, or type clear to remove the saved one")
	}
	if strings.EqualFold(value, "clear") {
		return r.updateAndSync(ctx, func(c *config.Config) { c.TailscaleAuthKey = "" }, false, "Auth key cleared.")
	}
	return r.updateAndSync(ctx, func(c *config.Config) {
		c.TailscaleAuthKey = value
		c.TailscaleEnabled = true
	}, replace, "Auth key saved; embedded Tailscale enabled.")
}

// SetAuthKey saves an auth key that logs the node in without a browser.
func (r Remote) SetAuthKey(ctx context.Context, value string) (string, error) {
	return r.setKey(ctx, value, false)
}

// ReplaceAuthKey saves an auth key and replaces the current login with it.
func (r Remote) ReplaceAuthKey(ctx context.Context, value string) (string, error) {
	return r.setKey(ctx, value, true)
}

// SetName saves the device name (always cloudvault[-suffix]).
func (r Remote) SetName(ctx context.Context, value string) (string, error) {
	full, err := config.NormalizeHostname(strings.TrimSpace(value))
	if err != nil {
		return "", fmt.Errorf("checking the name: %w", err)
	}
	if err := config.Update(func(c *config.Config) { c.TailscaleHostname = full }); err != nil {
		return "", fmt.Errorf("could not save the settings: %w", err)
	}
	saved, serr := r.sendSettings(ctx, loadConfig(), false)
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
