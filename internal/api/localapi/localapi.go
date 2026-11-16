// Package localapi is the client the terminal dashboard uses to talk to the
// CloudVault server running on this machine: its local-only /api/system/*
// endpoints and the few /api/fs/* calls the dashboard makes. Requests carry a
// short-lived session token made from the master password in the config, and
// errors are worded for the user (not running, no answer in time, wrong
// password, or the server's own message).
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
	"syscall"
	"time"

	"cloudvault/internal/auth"
	"cloudvault/internal/config"
)

// ErrServiceDown means nothing answers on the listen address: the service is
// not running.
var ErrServiceDown = errors.New("CloudVault service is not running; start it on the dashboard with [3] Start the Server first")

// ErrStalePassword means the running service refused the dashboard's password:
// it still runs with an older master password.
var ErrStalePassword = errors.New("the running service did not accept the dashboard's password (it may still use an old one); restart it with [r]")

// tokenLifetime is how long the token made for one request stays valid.
const tokenLifetime = 5 * time.Minute

// Call sends one request to the local CloudVault service and returns the
// response body and status. A payload, when not nil, is sent as JSON. ctx
// bounds the whole request; give it a deadline.
func Call(ctx context.Context, cfg config.Config, method, path string, payload any) ([]byte, int, error) {
	var body io.Reader
	if payload != nil {
		data, err := json.Marshal(payload)
		if err != nil {
			return nil, 0, fmt.Errorf("encoding the request: %w", err)
		}
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://"+config.DialListenAddr(cfg.ListenAddr)+path, body)
	if err != nil {
		return nil, 0, fmt.Errorf("building the request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if cfg.MasterPassword != "" {
		mgr := auth.NewManager()
		if err := mgr.Init(); err == nil {
			tok, _ := mgr.CreateSessionToken(tokenLifetime, cfg.MasterPassword) // the second value is the expiry, not needed here
			req.Header.Set("Authorization", "Bearer "+tok)
		}
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		var opErr *net.OpError
		switch {
		case errors.Is(err, syscall.ECONNREFUSED), errors.As(err, &opErr) && opErr.Op == "dial":
			return nil, 0, ErrServiceDown
		case errors.Is(err, context.DeadlineExceeded):
			return nil, 0, errors.New("the CloudVault service did not answer in time")
		}
		return nil, 0, fmt.Errorf("could not reach the CloudVault service: %w", err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, resp.StatusCode, fmt.Errorf("reading the service's answer: %w", err)
	}
	if resp.StatusCode >= 400 {
		var e struct {
			Error string `json:"error"`
		}
		// A body that is not JSON just has no message to show.
		_ = json.Unmarshal(data, &e)
		switch {
		case resp.StatusCode == http.StatusUnauthorized:
			return data, resp.StatusCode, ErrStalePassword
		case e.Error != "":
			return data, resp.StatusCode, errors.New(e.Error)
		default:
			return data, resp.StatusCode, fmt.Errorf("the service answered %s", resp.Status)
		}
	}
	return data, resp.StatusCode, nil
}

// CallFor is Call with a timeout of its own.
func CallFor(ctx context.Context, timeout time.Duration, cfg config.Config, method, path string, payload any) ([]byte, int, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return Call(ctx, cfg, method, path, payload)
}

// Applied reports whether a change saved to the config reached the running
// service, as a sentence for the footer.
func Applied(err error) string {
	switch {
	case err == nil:
		return "Applied."
	case errors.Is(err, ErrServiceDown):
		return "Saved; it applies when the service starts."
	}
	return "Saved, but the running service was not updated: " + err.Error()
}
