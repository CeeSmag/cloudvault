package tailscale

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"cloudvault/internal/api/localapi"
	"cloudvault/internal/config"
)

func TestManagerLoginProgressAndCancel(t *testing.T) {
	t.Parallel()
	var nilMgr *Manager
	if active, errMsg := nilMgr.LoginProgress(); active || errMsg != "" {
		t.Fatalf("nil LoginProgress = %v, %q", active, errMsg)
	}
	nilMgr.MarkLoginLinkOpened()
	nilMgr.CancelLogin(false, nil, nil)

	m := NewManager(ManagerOptions{})
	if active, errMsg := m.LoginProgress(); active || errMsg != "" {
		t.Fatalf("initial LoginProgress = %v, %q", active, errMsg)
	}
	m.login.mu.Lock()
	m.login.active = true
	m.login.mu.Unlock()
	m.MarkLoginLinkOpened()
	m.login.mu.Lock()
	opened := m.login.openedLink
	m.login.mu.Unlock()
	if !opened {
		t.Fatal("MarkLoginLinkOpened did not record openedLink")
	}
	m.CancelLogin(false, nil, nil)
	if active, _ := m.LoginProgress(); active {
		t.Fatal("CancelLogin did not clear active flag")
	}
}

func TestRemoteOpenLoginLink(t *testing.T) {
	var postedPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			postedPath = r.URL.Path
			_, _ = w.Write([]byte(`{"success":true}`))
			return
		}
		_, _ = w.Write([]byte(`{"auth_url":"https://login.example.ts.net/a/123"}`))
	}))
	t.Cleanup(srv.Close)

	cfg := *config.DefaultConfig()
	cfg.MasterPassword = "test-password"
	cfg.ListenAddr = strings.TrimPrefix(srv.URL, "http://")
	if err := config.SaveConfig(&cfg); err != nil {
		t.Fatal(err)
	}

	var openedURL string
	r := Remote{
		API: localapi.NewClient(),
		OpenURL: func(u string) error {
			openedURL = u
			return nil
		},
	}
	msg, err := r.OpenLoginLink(context.Background())
	if err != nil || !strings.Contains(msg, "Opened") {
		t.Fatalf("OpenLoginLink = %q, %v", msg, err)
	}
	if openedURL != "https://login.example.ts.net/a/123" || postedPath != "/api/system/tailscale/login" {
		t.Fatalf("opened=%q posted=%q", openedURL, postedPath)
	}

	rFail := Remote{
		API:     localapi.NewClient(),
		OpenURL: func(string) error { return errors.New("no display") },
	}
	if _, err := rFail.OpenLoginLink(context.Background()); err == nil || !strings.Contains(err.Error(), "no display") {
		t.Fatalf("expected browser error, got %v", err)
	}
}
