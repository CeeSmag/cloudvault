package tailscale

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cloudvault/internal/api/localapi"
	"cloudvault/internal/config"
)

func TestTailscale_StatusHostMeshAndRemoteActions(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))

	// Pure helpers: loginMethodText & maskKey
	for _, m := range []string{"auth_key", "interactive", "web_link", ""} {
		if loginMethodText(m, true) == "" || loginMethodText(m, false) == "" {
			t.Fatalf("empty loginMethodText for %q", m)
		}
	}
	if maskKey("") != "" || maskKey("short") != "*****" || !strings.HasPrefix(maskKey("tskey-auth-abcdefgh1234"), "tskey-au") {
		t.Fatal("maskKey mismatch")
	}

	// Stub hostTailscale for hostMesh tests
	origHost := hostTailscale
	t.Cleanup(func() { hostTailscale = origHost; Invalidate() })
	hostTailscale = func(_ context.Context, args ...string) ([]byte, error) {
		if len(args) > 0 && args[0] == "serve" {
			return []byte("https://cloudvault.example.ts.net (tailnet only)\n|-- / proxy http://127.0.0.1:8080\n"), nil
		}
		return []byte(`{
			"BackendState":"Running",
			"CertDomains":["cloudvault.example.ts.net"],
			"TailscaleIPs":["100.64.0.10"],
			"Self":{"HostName":"cloudvault-host","DNSName":"cloudvault.example.ts.net."},
			"Peer":{
				"p1":{"HostName":"laptop","DNSName":"laptop.example.ts.net.","Online":true,"Active":true},
				"p2":{"HostName":"localhost","DNSName":"phone.example.ts.net.","Online":false,"Active":false}
			}
		}`), nil
	}
	Invalidate()
	m := hostMesh(context.Background())
	if !m.Connected || !m.ServeActive || m.PeersCount != 2 || m.ActivePeersCount != 1 {
		t.Fatalf("hostMesh = %+v", m)
	}

	// Mock localapi HTTP server for ReadWith & Remote actions
	var authURL string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/system/tailscale":
			_ = json.NewEncoder(w).Encode(localapi.TailscaleStatus{
				Enabled:      true,
				Connected:    true,
				BackendState: "Running",
				IP:           "100.64.0.10",
				MagicDNS:     "cloudvault.example.ts.net",
				AuthURL:      authURL,
				LoginMethod:  "web_link",
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/system/tailscale":
			_ = json.NewEncoder(w).Encode(localapi.TailscaleUpdateResponse{
				Success:  true,
				Hostname: "cloudvault-nas",
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/system/tailscale/login":
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"success":true}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	listen := strings.TrimPrefix(srv.URL, "http://")
	cfg := config.DefaultConfig()
	cfg.ListenAddr = listen
	cfg.TailscaleEnabled = true
	cfg.TailscaleAuthKey = "tskey-auth-abcdefgh1234"
	if err := config.SaveConfig(cfg); err != nil {
		t.Fatal(err)
	}

	client := localapi.NewClient(localapi.WithHTTPClient(srv.Client()))
	authURL = "https://login.tailscale.com/a/example"
	st := ReadWith(context.Background(), *cfg, client)
	if !st.LoggedIn || len(st.QR) == 0 || !st.Mesh.Connected {
		t.Fatalf("ReadWith = %+v", st)
	}

	var opened string
	rem := Remote{
		API:     client,
		OpenURL: func(u string) error { opened = u; return nil },
	}
	ctx := context.Background()

	if msg, err := rem.Toggle(ctx); err != nil || !strings.Contains(msg, "Applied") {
		t.Fatalf("Toggle = (%q, %v)", msg, err)
	}
	if msg, err := rem.ToggleHTTPS(ctx); err != nil || !strings.Contains(msg, "Applied") {
		t.Fatalf("ToggleHTTPS = (%q, %v)", msg, err)
	}
	if msg, err := rem.Login(ctx); err != nil || !strings.Contains(msg, "Waiting") {
		t.Fatalf("Login = (%q, %v)", msg, err)
	}
	if msg, err := rem.LoginAgain(ctx); err != nil || !strings.Contains(msg, "Waiting") {
		t.Fatalf("LoginAgain = (%q, %v)", msg, err)
	}
	if msg, err := rem.CancelLogin(ctx); err != nil || !strings.Contains(msg, "cancelled") {
		t.Fatalf("CancelLogin = (%q, %v)", msg, err)
	}
	if msg, err := rem.OpenLoginLink(ctx); err != nil || opened != authURL || !strings.Contains(msg, "Opened") {
		t.Fatalf("OpenLoginLink = (%q, %v, opened=%q)", msg, err, opened)
	}
	if msg, err := rem.Forget(ctx); err != nil || !strings.Contains(msg, "forgotten") {
		t.Fatalf("Forget = (%q, %v)", msg, err)
	}
	if _, err := rem.SetAuthKey(ctx, "   "); err == nil {
		t.Fatal("expected error for blank auth key")
	}
	if msg, err := rem.SetAuthKey(ctx, "clear"); err != nil || !strings.Contains(msg, "cleared") {
		t.Fatalf("SetAuthKey(clear) = (%q, %v)", msg, err)
	}
	if msg, err := rem.ReplaceAuthKey(ctx, "tskey-auth-new"); err != nil || !strings.Contains(msg, "saved") {
		t.Fatalf("ReplaceAuthKey = (%q, %v)", msg, err)
	}
	if _, err := rem.SetName(ctx, "!!!"); err == nil {
		t.Fatal("expected error for invalid hostname")
	}
	if msg, err := rem.SetName(ctx, "nas"); err != nil || !strings.Contains(msg, "cloudvault-nas") {
		t.Fatalf("SetName = (%q, %v)", msg, err)
	}

	// OpenLoginLink error cases: nil OpenURL, failing OpenURL, empty AuthURL
	remNoBrowser := Remote{API: client}
	if _, err := remNoBrowser.OpenLoginLink(ctx); err == nil {
		t.Fatal("expected error with nil OpenURL")
	}
	remErrBrowser := Remote{API: client, OpenURL: func(string) error { return errors.New("no xdg-open") }}
	if _, err := remErrBrowser.OpenLoginLink(ctx); err == nil {
		t.Fatal("expected error when OpenURL fails")
	}
	authURL = ""
	if _, err := rem.OpenLoginLink(ctx); err == nil {
		t.Fatal("expected error when AuthURL is empty")
	}

	// Service-down Forget removes local DefaultStateDir safely inside temp HOME.
	stateDir := DefaultStateDir()
	_ = os.MkdirAll(stateDir, 0700)
	_ = os.WriteFile(filepath.Join(stateDir, "state"), []byte("x"), 0600)
	origLoad := loadConfig
	t.Cleanup(func() { loadConfig = origLoad })
	loadConfig = func() config.Config { return config.Config{ListenAddr: "127.0.0.1:1"} }
	if msg, err := rem.Forget(ctx); err != nil || !strings.Contains(msg, "forgotten") {
		t.Fatalf("Forget service-down = (%q, %v)", msg, err)
	}
	if _, err := os.Stat(stateDir); !os.IsNotExist(err) {
		t.Fatal("expected stateDir removed when service down")
	}
}
