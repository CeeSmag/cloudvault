// Package localapi is the typed loopback HTTP client the terminal dashboard
// uses to talk to the CloudVault server running on this machine: its
// local-only /api/system/* endpoints and /api/fs/trash cleanup. Requests carry
// a short-lived HMAC Bearer token minted from the master password in the
// config, using a pooled HTTP transport and cached session key.
package localapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"sync"
	"syscall"
	"time"

	"cloudvault/internal/auth"
	"cloudvault/internal/config"
	"cloudvault/internal/rows"
)

// ErrServiceDown means nothing answers on the listen address: the service is
// not running.
var ErrServiceDown = errors.New("the service is stopped. Start it first: " + rows.Start)

// ErrStalePassword means the running service refused the dashboard's password:
// it still runs with an older master password.
var ErrStalePassword = errors.New("the service still uses the old master password. Restart it: " + rows.Restart)

// ErrLocked means that all settings were reset while the service ran: it refuses everybody
// until it starts again.
var ErrLocked = errors.New("the configuration was reset, and the service rejects all logins. Restart it: " + rows.Restart)

// ErrNeedsRestart means the running service is an older one, which reads this
// setting only when it starts.
var ErrNeedsRestart = errors.New("the running service reads this setting only at startup")

const (
	tokenLifetime       = 5 * time.Minute
	maxResponseBytes    = 1 << 20
	settingsTimeout     = 5 * time.Second
	tailscaleReadLimit  = 3 * time.Second
	tailscaleWriteLimit = 15 * time.Second
	debugReadLimit      = 2 * time.Second
	debugWriteLimit     = time.Second
	trashEmptyLimit     = 5 * time.Minute
	resetLimit          = 30 * time.Second
)

// ClientOption configures a Client constructed with NewClient.
type ClientOption func(*Client)

// WithHTTPClient injects a custom HTTP client (primarily for tests).
// When set, requests go directly through hc without attempting the Unix socket.
func WithHTTPClient(hc *http.Client) ClientOption {
	return func(c *Client) {
		if hc != nil {
			c.httpClient = hc
			c.customHTTPClient = true
		}
	}
}

// WithControlSocket overrides the Unix domain socket path used for local IPC.
// Passing an empty string disables the Unix socket and forces loopback TCP.
func WithControlSocket(path string) ClientOption {
	return func(c *Client) {
		c.controlSocket = path
		c.controlSocketSet = true
	}
}

// WithDebugLog registers an optional debug logger called at IPC boundaries.
// Callers must guard verbose formatting; tokens and auth keys are never logged.
func WithDebugLog(fn func(format string, args ...any)) ClientOption {
	return func(c *Client) {
		c.debugLog = fn
	}
}

// Client talks to the local CloudVault daemon over the XDG runtime Unix control
// socket when available, falling back cleanly to loopback HTTP with a dedicated
// connection pool and cached session-key signer.
type Client struct {
	httpClient       *http.Client
	customHTTPClient bool
	controlSocket    string
	controlSocketSet bool
	debugLog         func(format string, args ...any)

	unixMu       sync.Mutex
	unixSockPath string
	unixClient   *http.Client

	authMu         sync.Mutex
	authMgr        *auth.Manager
	authKeyPath    string
	cachedToken    string
	cachedTokenPW  string
	cachedTokenExp time.Time
}

// NewClient constructs a pooled local IPC client.
func NewClient(opts ...ClientOption) *Client {
	tr := &http.Transport{
		MaxIdleConns:        8,
		MaxIdleConnsPerHost: 8,
		IdleConnTimeout:     60 * time.Second,
	}
	c := &Client{
		httpClient: &http.Client{Transport: tr},
	}
	for _, opt := range opts {
		opt(c)
	}
	return c
}

// CloseIdleConnections releases any pooled keep-alive sockets.
func (c *Client) CloseIdleConnections() {
	if c == nil {
		return
	}
	if c.httpClient != nil {
		c.httpClient.CloseIdleConnections()
	}
	c.unixMu.Lock()
	if c.unixClient != nil {
		c.unixClient.CloseIdleConnections()
	}
	c.unixMu.Unlock()
}

func (c *Client) resolveControlSocket() string {
	if c.customHTTPClient {
		return ""
	}
	if c.controlSocketSet {
		return c.controlSocket
	}
	return config.ControlSocketPath()
}

func (c *Client) unixClientFor(sockPath string) *http.Client {
	c.unixMu.Lock()
	defer c.unixMu.Unlock()
	if c.unixClient != nil && c.unixSockPath == sockPath {
		return c.unixClient
	}
	if c.unixClient != nil {
		c.unixClient.CloseIdleConnections()
	}
	tr := &http.Transport{
		MaxIdleConns:        4,
		MaxIdleConnsPerHost: 4,
		IdleConnTimeout:     60 * time.Second,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", sockPath)
		},
	}
	c.unixSockPath = sockPath
	c.unixClient = &http.Client{Transport: tr}
	return c.unixClient
}

func isUnixSocket(path string) bool {
	if path == "" {
		return false
	}
	info, err := os.Lstat(path)
	return err == nil && info.Mode()&os.ModeSocket != 0
}

func (c *Client) tokenFor(masterPassword string) string {
	if masterPassword == "" {
		return ""
	}
	keyPath := auth.SessionKeyPath()
	now := time.Now()
	c.authMu.Lock()
	defer c.authMu.Unlock()
	if c.authMgr == nil || c.authKeyPath != keyPath {
		mgr := auth.NewManager()
		if err := mgr.Init(); err != nil {
			return ""
		}
		c.authMgr = mgr
		c.authKeyPath = keyPath
		c.cachedToken = ""
	}
	if c.cachedToken != "" && c.cachedTokenPW == masterPassword && now.Before(c.cachedTokenExp) {
		return c.cachedToken
	}
	tok, _ := c.authMgr.CreateSessionToken(tokenLifetime, masterPassword)
	c.cachedToken = tok
	c.cachedTokenPW = masterPassword
	c.cachedTokenExp = now.Add(tokenLifetime - 30*time.Second)
	return tok
}

// Call sends one request to the local CloudVault service and returns the
// response body and HTTP status. A non-nil payload is encoded as JSON.
// When the local Unix control socket is available, Call uses it first and falls
// back transparently to loopback HTTP if dialing the socket fails.
func (c *Client) Call(ctx context.Context, cfg config.Config, method, path string, payload any) ([]byte, int, error) {
	started := time.Now()
	var payloadBytes []byte
	if payload != nil {
		var err error
		payloadBytes, err = json.Marshal(payload)
		if err != nil {
			return nil, 0, fmt.Errorf("encoding the request: %w", err)
		}
	}
	tok := c.tokenFor(cfg.MasterPassword)

	resp, err := c.sendWithFallback(ctx, cfg, method, path, payloadBytes, tok)
	if err != nil {
		c.logDebug("%s %s failed (%s): %v", method, path, time.Since(started).Round(time.Millisecond), err)
		return nil, 0, classifyTransportErr(err)
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	_, _ = io.CopyN(io.Discard, resp.Body, 4096) // drain small residual bytes for keep-alive reuse
	if err != nil {
		return nil, resp.StatusCode, fmt.Errorf("reading the response of the service: %w", err)
	}
	c.logDebug("%s %s -> %d (%s)", method, path, resp.StatusCode, time.Since(started).Round(time.Millisecond))

	if resp.StatusCode >= http.StatusBadRequest {
		return data, resp.StatusCode, classifyHTTPError(resp.StatusCode, resp.Status, data)
	}
	return data, resp.StatusCode, nil
}

func (c *Client) sendWithFallback(ctx context.Context, cfg config.Config, method, path string, payloadBytes []byte, tok string) (*http.Response, error) {
	if sockPath := c.resolveControlSocket(); isUnixSocket(sockPath) {
		resp, err := doRequest(ctx, c.unixClientFor(sockPath), "http://cloudvault.local"+path, method, payloadBytes, tok)
		if err == nil {
			return resp, nil
		}
		if ctx.Err() != nil {
			return nil, err
		}
		c.logDebug("unix socket %s failed (%v); falling back to loopback TCP", sockPath, err)
	}
	return doRequest(ctx, c.httpClient, "http://"+config.DialListenAddr(cfg.ListenAddr)+path, method, payloadBytes, tok)
}

func doRequest(ctx context.Context, hc *http.Client, rawURL, method string, payloadBytes []byte, tok string) (*http.Response, error) {
	var body io.Reader
	if payloadBytes != nil {
		body = bytes.NewReader(payloadBytes)
	}
	req, err := http.NewRequestWithContext(ctx, method, rawURL, body)
	if err != nil {
		return nil, fmt.Errorf("building the request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	return hc.Do(req)
}

// CallFor is Call with a bounded timeout derived from ctx.
func (c *Client) CallFor(ctx context.Context, timeout time.Duration, cfg config.Config, method, path string, payload any) ([]byte, int, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return c.Call(ctx, cfg, method, path, payload)
}

func (c *Client) logDebug(format string, args ...any) {
	if c.debugLog != nil {
		c.debugLog(format, args...)
	}
}

func classifyTransportErr(err error) error {
	var opErr *net.OpError
	switch {
	case errors.Is(err, syscall.ECONNREFUSED), errors.As(err, &opErr) && opErr.Op == "dial":
		return ErrServiceDown
	case errors.Is(err, context.DeadlineExceeded):
		return errors.New("the service did not respond in time")
	default:
		return fmt.Errorf("the service is not reachable: %w", err)
	}
}

func classifyHTTPError(statusCode int, statusText string, data []byte) error {
	var e struct {
		Error string `json:"error"`
	}
	// A body that is not JSON just has no message to show.
	_ = json.Unmarshal(data, &e)
	switch {
	case statusCode == http.StatusUnauthorized:
		return ErrStalePassword
	case e.Error != "":
		return errors.New(e.Error)
	default:
		return fmt.Errorf("the service returned HTTP %s", statusText)
	}
}

// GetSettings queries GET /api/system/settings.
func (c *Client) GetSettings(ctx context.Context, cfg config.Config) (SettingsSnapshot, error) {
	data, status, err := c.CallFor(ctx, settingsTimeout, cfg, http.MethodGet, "/api/system/settings", nil)
	if status == http.StatusServiceUnavailable {
		return SettingsSnapshot{}, ErrLocked
	}
	if err != nil {
		return SettingsSnapshot{}, err
	}
	if status != http.StatusOK {
		return SettingsSnapshot{}, fmt.Errorf("server returned HTTP %d", status)
	}
	var snap SettingsSnapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		return SettingsSnapshot{}, fmt.Errorf("decoding settings snapshot: %w", err)
	}
	return snap, nil
}

// SetWebapp sends POST /api/system/settings to let browsers in or not, at once.
func (c *Client) SetWebapp(ctx context.Context, cfg config.Config, enabled bool) error {
	_, _, err := c.CallFor(ctx, settingsTimeout, cfg, http.MethodPost, "/api/system/settings", SettingsUpdate{
		WebappEnabled: &enabled,
	})
	return err
}

// SetTrashDays tells the running server how many days deleted files are kept.
// ErrNeedsRestart: it took the request, but does not know the setting.
func (c *Client) SetTrashDays(ctx context.Context, cfg config.Config, days int) error {
	data, _, err := c.CallFor(ctx, settingsTimeout, cfg, http.MethodPost, "/api/system/settings", SettingsUpdate{TrashDays: &days})
	if err != nil {
		return err
	}
	var now SettingsSnapshot
	if err := json.Unmarshal(data, &now); err != nil {
		return fmt.Errorf("decoding settings snapshot: %w", err)
	}
	if now.TrashDays != days {
		return ErrNeedsRestart
	}
	return nil
}

// GetTailscale queries GET /api/system/tailscale.
func (c *Client) GetTailscale(ctx context.Context, cfg config.Config) (TailscaleStatus, error) {
	data, status, err := c.CallFor(ctx, tailscaleReadLimit, cfg, http.MethodGet, "/api/system/tailscale", nil)
	if err != nil {
		return TailscaleStatus{}, err
	}
	if status != http.StatusOK {
		return TailscaleStatus{}, fmt.Errorf("server returned HTTP %d", status)
	}
	var st TailscaleStatus
	if err := json.Unmarshal(data, &st); err != nil {
		return TailscaleStatus{}, fmt.Errorf("unexpected response from the service: %w", err)
	}
	return st, nil
}

// UpdateTailscale posts updated Tailscale settings to POST /api/system/tailscale.
func (c *Client) UpdateTailscale(ctx context.Context, cfg config.Config, req TailscaleUpdate) (TailscaleUpdateResponse, error) {
	data, _, err := c.CallFor(ctx, tailscaleWriteLimit, cfg, http.MethodPost, "/api/system/tailscale", req)
	if err != nil {
		return TailscaleUpdateResponse{}, err
	}
	var resp TailscaleUpdateResponse
	// An answer without a JSON body leaves fields zero; caller falls back to sent hostname.
	_ = json.Unmarshal(data, &resp)
	return resp, nil
}

// TailscaleLogin controls interactive login on POST /api/system/tailscale/login.
func (c *Client) TailscaleLogin(ctx context.Context, timeout time.Duration, cfg config.Config, req TailscaleLoginRequest) error {
	_, _, err := c.CallFor(ctx, timeout, cfg, http.MethodPost, "/api/system/tailscale/login", req)
	return err
}

// GetDebugReport queries GET /api/system/debug and decodes the response into dst.
func (c *Client) GetDebugReport(ctx context.Context, cfg config.Config, dst any) error {
	data, status, err := c.CallFor(ctx, debugReadLimit, cfg, http.MethodGet, "/api/system/debug", nil)
	if err != nil {
		return fmt.Errorf("fetching the server diagnostics: %w", err)
	}
	if status != http.StatusOK {
		return fmt.Errorf("server returned HTTP %d", status)
	}
	if err := json.Unmarshal(data, dst); err != nil {
		return fmt.Errorf("reading the server diagnostics: %w", err)
	}
	return nil
}

// GetHealth queries GET /api/system/health and decodes the response into dst.
func (c *Client) GetHealth(ctx context.Context, cfg config.Config, dst any) error {
	data, status, err := c.CallFor(ctx, debugReadLimit, cfg, http.MethodGet, "/api/system/health", nil)
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		return fmt.Errorf("server returned HTTP %d", status)
	}
	if err := json.Unmarshal(data, dst); err != nil {
		return fmt.Errorf("decoding health report: %w", err)
	}
	return nil
}

// GetLogs queries GET /api/system/logs (with optional query string like
// "limit=50&level=ERROR") and decodes the response into dst.
func (c *Client) GetLogs(ctx context.Context, cfg config.Config, query string, dst any) error {
	path := "/api/system/logs"
	if query != "" {
		path += "?" + query
	}
	data, status, err := c.CallFor(ctx, settingsTimeout, cfg, http.MethodGet, path, nil)
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		return fmt.Errorf("server returned HTTP %d", status)
	}
	if err := json.Unmarshal(data, dst); err != nil {
		return fmt.Errorf("decoding log entries: %w", err)
	}
	return nil
}

// SetDebug toggles verbose debug mode on POST /api/system/debug.
func (c *Client) SetDebug(ctx context.Context, cfg config.Config, verbose bool) error {
	_, _, err := c.CallFor(ctx, debugWriteLimit, cfg, http.MethodPost, "/api/system/debug", DebugToggleRequest{
		Verbose: &verbose,
	})
	return err
}

// EmptyTrash asks the running server to purge all items in the trash.
func (c *Client) EmptyTrash(ctx context.Context, cfg config.Config) error {
	_, _, err := c.CallFor(ctx, trashEmptyLimit, cfg, http.MethodDelete, "/api/fs/trash?all=true", nil)
	return err
}

// ResetAll asks the running server to reset all settings and lock access.
func (c *Client) ResetAll(ctx context.Context, cfg config.Config) error {
	_, _, err := c.CallFor(ctx, resetLimit, cfg, http.MethodPost, "/api/system/reset", struct{}{})
	return err
}

// FormatApplyStatus reports whether a change saved to the config reached the running
// service, as a sentence for the footer.
func FormatApplyStatus(err error) string {
	switch {
	case err == nil:
		return "Applied."
	case errors.Is(err, ErrServiceDown):
		return "Applied on the next start."
	}
	return "Saved but not applied: " + err.Error()
}
