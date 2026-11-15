package tui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"cloudvault/internal/auth"
)

// recordingService is a stand-in for the local CloudVault server that records
// what the dashboard sends it.
type recordingService struct {
	mu        sync.Mutex
	auth      []string
	debugBody map[string]bool
	tsStatus  int
}

func startRecordingService(t *testing.T, tailscaleEnabled bool) *recordingService {
	t.Helper()
	fs := &recordingService{tsStatus: http.StatusOK}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fs.mu.Lock()
		defer fs.mu.Unlock()
		fs.auth = append(fs.auth, r.Header.Get("Authorization"))
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/system/tailscale":
			w.WriteHeader(fs.tsStatus)
			_, _ = w.Write([]byte(`{"enabled":true,"connected":true,"ip":"192.0.2.5","hostname":"cloudvault","serve_active":true,"peers_count":1,"peers_list":["cloudvault [Embedded]"]}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/system/debug":
			_, _ = w.Write([]byte(`{"overall_status":"HEALTHY","verbose_debug":true}`))
		case r.Method == http.MethodPost && r.URL.Path == "/api/system/debug":
			_ = json.NewDecoder(r.Body).Decode(&fs.debugBody)
			_, _ = w.Write([]byte(`{}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	freshConfigDir(t)
	cfg := defaultConfig()
	cfg.MasterPassword = "test-password"
	cfg.ListenAddr = strings.TrimPrefix(srv.URL, "http://")
	cfg.TailscaleEnabled = tailscaleEnabled
	if err := saveConfig(cfg); err != nil {
		t.Fatal(err)
	}
	return fs
}

func TestDashboardServiceCallsSendThePassword(t *testing.T) {
	fs := startRecordingService(t, true)

	info := getTailscaleLiveInfo()
	if !info.Connected || info.IP != "192.0.2.5" || !info.ServeActive || info.PeersCount != 1 {
		t.Fatalf("embedded Tailscale status not read: %+v", info)
	}

	rep, err := FetchDaemonDiagnostics(loadConfig())
	if err != nil || rep.OverallStatus != "HEALTHY" || !rep.VerboseDebug {
		t.Fatalf("diagnostics = %+v, %v", rep, err)
	}

	syncDebugWithRunningServer(true)

	fs.mu.Lock()
	defer fs.mu.Unlock()
	if v, ok := fs.debugBody["verbose"]; !ok || !v {
		t.Fatalf("debug switch not sent: %v", fs.debugBody)
	}
	if len(fs.auth) != 3 {
		t.Fatalf("want 3 requests, got %d", len(fs.auth))
	}
	cfg := loadConfig()
	mgr := auth.NewManager()
	if err := mgr.Init(); err != nil {
		t.Fatal(err)
	}
	for _, a := range fs.auth {
		tok := strings.TrimPrefix(a, "Bearer ")
		if tok == a || tok == "test-password" || tok == cfg.MasterPassword {
			t.Fatalf("expected signed session token in Authorization header, got %q", a)
		}
		if st, _ := mgr.CheckSessionToken(tok, cfg.MasterPassword); st != auth.TokenValid {
			t.Fatalf("expected valid session token, got status %v for %q", st, a)
		}
	}
}

func TestTailscaleInfoFallsBackWhenTheServiceRefuses(t *testing.T) {
	fs := startRecordingService(t, true)
	fs.mu.Lock()
	fs.tsStatus = http.StatusUnauthorized
	fs.mu.Unlock()

	info := getTailscaleLiveInfo()
	if info.Connected || info.IP != "Daemon stopped" {
		t.Fatalf("a refused request must fall back to the saved settings: %+v", info)
	}
}

func TestFetchDaemonDiagnosticsWhenTheServiceIsDown(t *testing.T) {
	cfg := defaultConfig()
	cfg.ListenAddr = "127.0.0.1:1"
	if rep, err := FetchDaemonDiagnostics(cfg); err == nil || rep != nil {
		t.Fatalf("a stopped service must give an error, got %+v", rep)
	}
}
