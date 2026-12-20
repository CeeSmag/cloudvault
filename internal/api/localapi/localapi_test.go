package localapi_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cloudvault/internal/api/localapi"
	"cloudvault/internal/config"
)

// TestMain points HOME and the XDG folders at a temporary directory, so the
// session key the client creates never lands in the real ~/.config.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "cloudvault-localapi-test-home-*")
	if err != nil {
		fmt.Fprintln(os.Stderr, "TestMain:", err)
		os.Exit(1)
	}
	for k, v := range map[string]string{
		"HOME":            dir,
		"XDG_CONFIG_HOME": filepath.Join(dir, ".config"),
		"XDG_DATA_HOME":   filepath.Join(dir, ".local", "share"),
		"XDG_CACHE_HOME":  filepath.Join(dir, ".cache"),
		"XDG_STATE_HOME":  filepath.Join(dir, ".local", "state"),
		"XDG_RUNTIME_DIR": filepath.Join(dir, "run"),
		"TMPDIR":          dir,
		"SUDO_USER":       "",
		"DISPLAY":         "",
		"WAYLAND_DISPLAY": "",
	} {
		if err := os.Setenv(k, v); err != nil {
			fmt.Fprintln(os.Stderr, "TestMain:", err)
			os.Exit(1)
		}
	}
	code := m.Run()
	_ = os.RemoveAll(dir) // best effort: a leftover temp dir is harmless
	os.Exit(code)
}

func serve(t *testing.T, h http.HandlerFunc) config.Config {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	cfg := *config.DefaultConfig()
	cfg.MasterPassword = "test-password"
	cfg.ListenAddr = strings.TrimPrefix(srv.URL, "http://")
	return cfg
}

func TestCallSendsATokenAndReusesAuthManager(t *testing.T) {
	t.Parallel()
	var tokens []string
	cfg := serve(t, func(w http.ResponseWriter, r *http.Request) {
		tokens = append(tokens, r.Header.Get("Authorization"))
		_, _ = w.Write([]byte(`{"ok":true}`))
	})
	var logs []string
	c := localapi.NewClient(localapi.WithDebugLog(func(format string, args ...any) {
		logs = append(logs, fmt.Sprintf(format, args...))
	}))
	t.Cleanup(c.CloseIdleConnections)

	for range 2 {
		data, status, err := c.CallFor(context.Background(), time.Second, cfg, http.MethodGet, "/api/system/health", nil)
		if err != nil || status != http.StatusOK || string(data) != `{"ok":true}` {
			t.Fatalf("Call = %q, %d, %v", data, status, err)
		}
	}
	if len(tokens) != 2 {
		t.Fatalf("got %d requests, want 2", len(tokens))
	}
	for _, tok := range tokens {
		if !strings.HasPrefix(tok, "Bearer ") || len(tok) < 20 {
			t.Fatalf("Authorization = %q, want a bearer token", tok)
		}
	}
	if len(logs) != 2 {
		t.Fatalf("debug logs = %v, want 2 entries", logs)
	}
	for _, line := range logs {
		if strings.Contains(line, "Bearer") || strings.Contains(line, "test-password") {
			t.Fatalf("debug log leaked credentials: %q", line)
		}
	}
}

func TestTypedEndpoints(t *testing.T) {
	t.Parallel()
	var seen []string
	cfg := serve(t, func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.Method+" "+r.URL.RequestURI())
		switch r.URL.Path {
		case "/api/system/settings":
			if r.Method == http.MethodGet {
				_ = json.NewEncoder(w).Encode(localapi.SettingsSnapshot{StorageLimitMB: 1024, WebappEnabled: true})
				return
			}
			var u localapi.SettingsUpdate
			if err := json.NewDecoder(r.Body).Decode(&u); err != nil || u.WebappEnabled == nil || *u.WebappEnabled {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			_, _ = w.Write([]byte(`{"ok":true}`))
		case "/api/system/tailscale":
			if r.Method == http.MethodGet {
				_ = json.NewEncoder(w).Encode(localapi.TailscaleStatus{Enabled: true, Connected: true, Hostname: "cloudvault-host"})
				return
			}
			_ = json.NewEncoder(w).Encode(localapi.TailscaleUpdateResponse{Success: true, Hostname: "cloudvault-host"})
		case "/api/system/tailscale/login":
			_, _ = w.Write([]byte(`{"success":true}`))
		case "/api/system/debug":
			if r.Method == http.MethodGet {
				_, _ = w.Write([]byte(`{"overall_status":"HEALTHY"}`))
				return
			}
			_, _ = w.Write([]byte(`{"success":true}`))
		case "/api/fs/trash", "/api/system/reset":
			_, _ = w.Write([]byte(`{"success":true}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})

	c := localapi.NewClient()
	t.Cleanup(c.CloseIdleConnections)

	snap, err := c.GetSettings(context.Background(), cfg)
	if err != nil || snap.StorageLimitMB != 1024 || !snap.WebappEnabled {
		t.Fatalf("GetSettings = %+v, %v", snap, err)
	}
	if err := c.SetWebapp(context.Background(), cfg, false); err != nil {
		t.Fatalf("SetWebapp: %v", err)
	}
	ts, err := c.GetTailscale(context.Background(), cfg)
	if err != nil || !ts.Connected || ts.Hostname != "cloudvault-host" {
		t.Fatalf("GetTailscale = %+v, %v", ts, err)
	}
	hn := "cloudvault-host"
	upd, err := c.UpdateTailscale(context.Background(), cfg, localapi.TailscaleUpdate{Hostname: &hn})
	if err != nil || upd.Hostname != "cloudvault-host" {
		t.Fatalf("UpdateTailscale = %+v, %v", upd, err)
	}
	if err := c.TailscaleLogin(context.Background(), time.Second, cfg, localapi.TailscaleLoginRequest{Cancel: true}); err != nil {
		t.Fatalf("TailscaleLogin: %v", err)
	}
	var dbg struct {
		Status string `json:"overall_status"`
	}
	if err := c.GetDebugReport(context.Background(), cfg, &dbg); err != nil || dbg.Status != "HEALTHY" {
		t.Fatalf("GetDebugReport = %+v, %v", dbg, err)
	}
	if err := c.SetDebug(context.Background(), cfg, true); err != nil {
		t.Fatalf("SetDebug: %v", err)
	}
	if err := c.EmptyTrash(context.Background(), cfg); err != nil {
		t.Fatalf("EmptyTrash: %v", err)
	}
	if err := c.ResetAll(context.Background(), cfg); err != nil {
		t.Fatalf("ResetAll: %v", err)
	}
	if len(seen) != 9 {
		t.Fatalf("expected 9 requests, got %d: %v", len(seen), seen)
	}
}

func TestCallErrors(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		status  int
		body    string
		wantErr string
		wantIs  error
	}{
		{name: "unauthorized", status: http.StatusUnauthorized, body: `{"error":"x"}`, wantIs: localapi.ErrStalePassword},
		{name: "server message", status: http.StatusBadRequest, body: `{"error":"storage limit too small"}`, wantErr: "storage limit too small"},
		{name: "no message", status: http.StatusInternalServerError, body: `oops`, wantErr: "the service answered 500 Internal Server Error"},
	}
	c := localapi.NewClient()
	t.Cleanup(c.CloseIdleConnections)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			cfg := serve(t, func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(tt.body))
			})
			_, status, err := c.CallFor(context.Background(), time.Second, cfg, http.MethodPost, "/api/system/x", map[string]bool{"a": true})
			if status != tt.status {
				t.Fatalf("status = %d, want %d", status, tt.status)
			}
			switch {
			case tt.wantIs != nil && !errors.Is(err, tt.wantIs):
				t.Fatalf("err = %v, want %v", err, tt.wantIs)
			case tt.wantErr != "" && (err == nil || err.Error() != tt.wantErr):
				t.Fatalf("err = %v, want %q", err, tt.wantErr)
			}
		})
	}
}

func TestCallWhenNothingListens(t *testing.T) {
	t.Parallel()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}
	cfg := *config.DefaultConfig()
	cfg.ListenAddr = addr
	c := localapi.NewClient()
	t.Cleanup(c.CloseIdleConnections)
	_, _, err = c.CallFor(context.Background(), time.Second, cfg, http.MethodGet, "/api/system/health", nil)
	if !errors.Is(err, localapi.ErrServiceDown) {
		t.Fatalf("err = %v, want ErrServiceDown", err)
	}
}

func TestApplied(t *testing.T) {
	t.Parallel()
	tests := []struct {
		err  error
		want string
	}{
		{nil, "Applied."},
		{localapi.ErrServiceDown, "Saved; it applies when the service starts."},
		{errors.New("boom"), "Saved, but the running service was not updated: boom"},
	}
	for _, tt := range tests {
		if got := localapi.FormatApplyStatus(tt.err); got != tt.want {
			t.Errorf("FormatApplyStatus(%v) = %q, want %q", tt.err, got, tt.want)
		}
	}
}

func shortSockDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "cvla-*")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

func TestCallPrefersUnixControlSocket(t *testing.T) {
	t.Parallel()
	sockPath := filepath.Join(shortSockDir(t), "c.sock")
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		t.Fatalf("net.Listen unix: %v", err)
	}
	t.Cleanup(func() { _ = ln.Close() })

	var viaUnix bool
	srv := &http.Server{
		ReadHeaderTimeout: 5 * time.Second,
		Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			viaUnix = true
			if r.URL.Path == "/api/system/health" {
				_, _ = w.Write([]byte(`{"status":"HEALTHY"}`))
				return
			}
			_, _ = w.Write([]byte(`{"logs":[]}`))
		}),
	}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })

	// Point TCP ListenAddr at an unreachable port so only the Unix socket can succeed.
	cfg := *config.DefaultConfig()
	cfg.MasterPassword = "test-password"
	cfg.ListenAddr = "127.0.0.1:1"

	c := localapi.NewClient(localapi.WithControlSocket(sockPath))
	t.Cleanup(c.CloseIdleConnections)

	var health map[string]string
	if err := c.GetHealth(context.Background(), cfg, &health); err != nil {
		t.Fatalf("GetHealth via unix socket: %v", err)
	}
	if !viaUnix || health["status"] != "HEALTHY" {
		t.Fatalf("viaUnix=%v health=%v, want true HEALTHY", viaUnix, health)
	}
	var logs map[string]any
	if err := c.GetLogs(context.Background(), cfg, "limit=10", &logs); err != nil {
		t.Fatalf("GetLogs via unix socket: %v", err)
	}
}

func TestCallFallsBackToLoopbackWhenSocketStale(t *testing.T) {
	t.Parallel()
	staleSock := filepath.Join(shortSockDir(t), "s.sock")
	ln, err := net.Listen("unix", staleSock)
	if err != nil {
		t.Fatalf("net.Listen unix: %v", err)
	}
	if ul, ok := ln.(*net.UnixListener); ok {
		ul.SetUnlinkOnClose(false)
	}
	_ = ln.Close()

	var viaTCP bool
	cfg := serve(t, func(w http.ResponseWriter, _ *http.Request) {
		viaTCP = true
		_, _ = w.Write([]byte(`{"ok":true}`))
	})

	c := localapi.NewClient(localapi.WithControlSocket(staleSock))
	t.Cleanup(c.CloseIdleConnections)

	data, status, err := c.CallFor(context.Background(), time.Second, cfg, http.MethodPost, "/api/system/debug", map[string]bool{"verbose": true})
	if err != nil || status != http.StatusOK || string(data) != `{"ok":true}` || !viaTCP {
		t.Fatalf("fallback Call = %q, %d, %v, viaTCP=%v", data, status, err, viaTCP)
	}
}
