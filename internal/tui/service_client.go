package tui

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"syscall"
	"time"
)

// Talking to the running service: the dashboard's requests to the local
// CloudVault server's API (/api/system/*, /api/fs/*) go through callService.

// errStalePassword means the service still runs with an older master password.
var errStalePassword = errors.New("the running service did not accept the dashboard's password (it may still use an old one); restart it with [r]")

var errServiceDown = errors.New("CloudVault service is not running; start it on the dashboard with [3] Start the Server first")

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
	req, err := http.NewRequestWithContext(ctx, method, "http://"+dialListenAddr(cfg.ListenAddr)+path, body)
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
			return data, resp.StatusCode, errStalePassword
		case e.Error != "":
			return data, resp.StatusCode, errors.New(e.Error)
		default:
			return data, resp.StatusCode, fmt.Errorf("the service answered %s", resp.Status)
		}
	}
	return data, resp.StatusCode, nil
}

// syncDebugWithRunningServer sends a notification to the background server to update debug mode.
func syncDebugWithRunningServer(enabled bool) {
	cfg := loadConfig()
	// Best effort: nothing is shown either way, and a server that is not
	// running has no debug mode to update.
	_, _, _ = callService(cfg, http.MethodPost, "/api/system/debug", map[string]bool{"verbose": enabled}, 500*time.Millisecond)
}
