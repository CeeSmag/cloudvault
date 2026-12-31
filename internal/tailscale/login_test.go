package tailscale

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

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
	m.Stop()
	if active, _ := m.LoginProgress(); active {
		t.Fatal("Stop did not clear active flag")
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

// A login that has failed takes its link along: approving that would log in a node that the
// settings do not know of. One that was replaced leaves the node to the new one, and one
// that is logged in, but not saved, goes on running.
func TestALoginThatFailedTakesItsLinkAlong(t *testing.T) {
	for name, tt := range map[string]struct {
		gen       int
		err       error
		state     string
		stop      bool
		wantError string
	}{
		"nobody approved it": {2, context.DeadlineExceeded, StateNeedsLogin, true, "approved the login within 15 minutes"},
		"no link came":       {2, ErrNoLoginURL, StateNeedsLogin, true, ErrNoLoginURL.Error()},
		"not saved":          {2, errors.New("the disk is full"), StateRunning, false, "the disk is full"},
		"it worked":          {2, nil, StateRunning, false, ""},
		"it was replaced":    {1, context.DeadlineExceeded, StateNeedsLogin, false, ""},
		"it was cancelled":   {1, context.Canceled, StateNeedsLogin, false, ""},
	} {
		m := NewManager(ManagerOptions{})
		m.login.gen, m.status.BackendState = 2, tt.state
		stop := false
		_ = currentLogin{m, tt.gen}.do(func() error { stop = m.endLogin(tt.err); return nil })
		if _, says := m.LoginProgress(); stop != tt.stop || !strings.Contains(says, tt.wantError) || (says == "") != (tt.wantError == "") {
			t.Errorf("%s: stop %v, %q", name, stop, says)
		}
	}
}

func TestTheLinkOfALoginEndsWithItsTime(t *testing.T) {
	prev := interactiveLoginTimeout
	interactiveLoginTimeout = time.Millisecond
	t.Cleanup(func() { interactiveLoginTimeout = prev })
	const link = "https://login.tailscale.com/a/123"
	m := NewManager(ManagerOptions{})
	m.status.BackendState, m.status.AuthURL, m.authURL = StateNeedsLogin, link, link
	m.beginLogin(func(string) error { return nil })
	m.login.wg.Wait()
	if _, left := m.LoginStatus(); left != "" || m.Status().AuthURL != "" {
		t.Errorf("it still offers %q", left)
	}
	if active, says := m.LoginProgress(); active || !strings.Contains(says, "nobody approved") {
		t.Errorf("active %v, %q", active, says)
	}
}
