package localapi_test

import (
	"context"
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

func TestCallSendsAToken(t *testing.T) {
	t.Parallel()
	var got string
	cfg := serve(t, func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("Authorization")
		_, _ = w.Write([]byte(`{"ok":true}`))
	})
	data, status, err := localapi.CallFor(context.Background(), time.Second, cfg, http.MethodGet, "/api/system/health", nil)
	if err != nil || status != http.StatusOK || string(data) != `{"ok":true}` {
		t.Fatalf("Call = %q, %d, %v", data, status, err)
	}
	if !strings.HasPrefix(got, "Bearer ") || len(got) < 20 {
		t.Fatalf("Authorization = %q, want a bearer token", got)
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
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			cfg := serve(t, func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tt.status)
				_, _ = w.Write([]byte(tt.body))
			})
			_, status, err := localapi.CallFor(context.Background(), time.Second, cfg, http.MethodPost, "/api/system/x", map[string]bool{"a": true})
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
	_, _, err = localapi.CallFor(context.Background(), time.Second, cfg, http.MethodGet, "/api/system/health", nil)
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
		if got := localapi.Applied(tt.err); got != tt.want {
			t.Errorf("Applied(%v) = %q, want %q", tt.err, got, tt.want)
		}
	}
}
