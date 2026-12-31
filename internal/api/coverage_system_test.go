package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cloudvault/internal/auth"
	"cloudvault/internal/config"
	"cloudvault/internal/diag"
	"cloudvault/internal/storage"
	"cloudvault/internal/tailscale"
)

func TestSystemEndpoints_HealthDebugLogsTailscaleSettingsAndReset(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))

	root := filepath.Join(home, "vault")
	_ = os.MkdirAll(root, 0755)
	st, err := storage.New(storage.Options{RootDir: root, TrashDir: filepath.Join(root, ".trash")})
	if err != nil {
		t.Fatal(err)
	}
	authMgr := auth.NewManager()
	_ = authMgr.Init(filepath.Join(home, "session.key"))
	cfg := config.DefaultConfig()
	cfg.MasterPassword = "sys-test-password"
	cfg.StorageDir = root
	tsMgr := tailscale.NewManager(tailscale.ManagerOptions{StateDir: filepath.Join(home, "ts")})

	var resetErr error
	srv, err := NewServer(ServerOptions{
		Storage:        st,
		AuthManager:    authMgr,
		Tailscale:      tsMgr,
		Config:         cfg,
		OnReset:        func() error { return resetErr },
		OnUpdateConfig: func(fn func(*config.Config)) error { fn(cfg); return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	defer srv.CloseMedia()
	handler := srv.Routes()

	tok, _ := authMgr.CreateSessionToken(time.Minute, cfg.MasterPassword)
	doLocal := func(method, target, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, target, strings.NewReader(body))
		req.RemoteAddr = "127.0.0.1:12345"
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}

	// SanitizeHealthSummaryForClient covers /home, /usr, PID, ext4, PASS vs FAIL
	raw := HealthSummary{}
	raw.CloudVault.ListenAddr = ":8080"
	raw.Health.Checks = []diag.DoctorCheckItem{
		{Name: "A", Status: "PASS", Details: "/home/user/vault"},
		{Name: "B", Status: "FAIL", Details: "/usr/bin/ffmpeg missing"},
		{Name: "C", Status: "PASS", Details: "running PID 42"},
		{Name: "D", Status: "PASS", Details: "mounted ext4"},
	}
	san := sanitizeHealthSummaryForClient(raw)
	if san.CloudVault.StorageDir != "/" || san.CloudVault.PID != 0 || san.CloudVault.ListenAddr != "localhost:8080" {
		t.Fatalf("sanitized cloudvault = %+v", san.CloudVault)
	}
	if san.Health.Checks[0].Details != "Operational" || san.Health.Checks[1].Details != "Check failed" ||
		!strings.Contains(san.Health.Checks[2].Details, "active") || !strings.Contains(san.Health.Checks[3].Details, "writable") {
		t.Fatalf("sanitized checks = %+v", san.Health.Checks)
	}

	// GET /api/system/health
	if rec := doLocal(http.MethodGet, "/api/system/health", ""); rec.Code != http.StatusOK {
		t.Fatalf("health = %d %s", rec.Code, rec.Body.String())
	}

	// GET & POST /api/system/debug (explicit bool + toggle)
	t.Cleanup(func() { diag.SetVerboseDebug(false) })
	if rec := doLocal(http.MethodGet, "/api/system/debug", ""); rec.Code != http.StatusOK {
		t.Fatalf("debug GET = %d", rec.Code)
	}
	if rec := doLocal(http.MethodPost, "/api/system/debug", `{"verbose":true}`); rec.Code != http.StatusOK || !diag.IsVerboseDebug() {
		t.Fatalf("debug POST true = %d verbose=%v", rec.Code, diag.IsVerboseDebug())
	}
	if rec := doLocal(http.MethodPost, "/api/system/debug", `{}`); rec.Code != http.StatusOK || diag.IsVerboseDebug() {
		t.Fatalf("debug POST toggle = %d verbose=%v", rec.Code, diag.IsVerboseDebug())
	}

	// GET /api/system/logs (stream=ops|debug|all) & POST /api/system/logs/clear
	diag.ClearLogs()
	diag.SetVerboseDebug(true)
	diag.LogError("TEST", errors.New("err"), "sample error")
	diag.LogDebug("TEST", "sample debug trace")
	if rec := doLocal(http.MethodGet, "/api/system/logs?limit=10&level=error&category=TEST", ""); rec.Code != http.StatusOK {
		t.Fatalf("logs GET = %d", rec.Code)
	}
	if rec := doLocal(http.MethodGet, "/api/system/logs?limit=10&stream=ops&category=TEST", ""); rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "sample debug trace") {
		t.Fatalf("logs stream=ops leaked debug: %d %s", rec.Code, rec.Body.String())
	}
	if rec := doLocal(http.MethodGet, "/api/system/logs?limit=10&stream=debug&category=TEST", ""); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "sample debug trace") {
		t.Fatalf("logs stream=debug missing debug: %d %s", rec.Code, rec.Body.String())
	}
	// Login in debug mode must never log the master password or bearer token.
	loginRec := doLocal(http.MethodPost, "/api/login", `{"password":"sys-test-password"}`)
	if loginRec.Code != http.StatusOK {
		t.Fatalf("login = %d %s", loginRec.Code, loginRec.Body.String())
	}
	allLogsRec := doLocal(http.MethodGet, "/api/system/logs?limit=50&stream=all", "")
	if strings.Contains(allLogsRec.Body.String(), "sys-test-password") || strings.Contains(allLogsRec.Body.String(), tok) {
		t.Fatalf("secret leaked into logs: %s", allLogsRec.Body.String())
	}
	diag.SetVerboseDebug(false)
	if rec := doLocal(http.MethodPost, "/api/system/logs/clear", ""); rec.Code != http.StatusOK {
		t.Fatalf("logs clear = %d", rec.Code)
	}

	// GET & POST /api/system/settings
	if rec := doLocal(http.MethodGet, "/api/system/settings", ""); rec.Code != http.StatusOK {
		t.Fatalf("settings GET = %d", rec.Code)
	}
	if rec := doLocal(http.MethodPost, "/api/system/settings", `{bad`); rec.Code != http.StatusBadRequest {
		t.Fatalf("settings POST bad json = %d", rec.Code)
	}
	if rec := doLocal(http.MethodPost, "/api/system/settings", `{"webapp_enabled":false}`); rec.Code != http.StatusOK || cfg.WebappEnabled {
		t.Fatalf("settings POST webapp=false = %d webapp=%v", rec.Code, cfg.WebappEnabled)
	}

	// GET & POST /api/system/tailscale
	if rec := doLocal(http.MethodGet, "/api/system/tailscale", ""); rec.Code != http.StatusOK {
		t.Fatalf("tailscale GET = %d", rec.Code)
	}
	if rec := doLocal(http.MethodPost, "/api/system/tailscale", `{bad`); rec.Code != http.StatusBadRequest {
		t.Fatalf("tailscale POST bad json = %d", rec.Code)
	}
	if rec := doLocal(http.MethodPost, "/api/system/tailscale", `{"hostname":"!!!"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("tailscale POST bad hostname = %d", rec.Code)
	}
	if rec := doLocal(http.MethodPost, "/api/system/tailscale", `{"enabled":false,"https":false,"hostname":"box","reset_node":true}`); rec.Code != http.StatusOK {
		t.Fatalf("tailscale POST update = %d %s", rec.Code, rec.Body.String())
	}

	srv.tailscale = nil // a server without remote access saves its settings all the same
	if rec := doLocal(http.MethodPost, "/api/system/tailscale", `{"enabled":true,"hostname":"home"}`); rec.Code != http.StatusOK || cfg.TailscaleHostname != "cloudvault-home" {
		t.Fatalf("tailscale POST without a node = %d %s, name %q", rec.Code, rec.Body.String(), cfg.TailscaleHostname)
	}
	srv.tailscale = tsMgr

	// POST /api/system/tailscale/login (bad json, opened_link, cancel)
	if rec := doLocal(http.MethodPost, "/api/system/tailscale/login", `{bad`); rec.Code != http.StatusBadRequest {
		t.Fatalf("ts login bad json = %d", rec.Code)
	}
	if rec := doLocal(http.MethodPost, "/api/system/tailscale/login", `{"opened_link":true}`); rec.Code != http.StatusOK {
		t.Fatalf("ts login opened_link = %d", rec.Code)
	}
	if rec := doLocal(http.MethodPost, "/api/system/tailscale/login", `{"cancel":true}`); rec.Code != http.StatusOK {
		t.Fatalf("ts login cancel = %d", rec.Code)
	}

	// POST /api/system/reset error then success
	resetErr = errors.New("disk full")
	if rec := doLocal(http.MethodPost, "/api/system/reset", `{}`); rec.Code != http.StatusInternalServerError {
		t.Fatalf("reset error = %d", rec.Code)
	}
	resetErr = nil
	if rec := doLocal(http.MethodPost, "/api/system/reset", `{}`); rec.Code != http.StatusOK {
		t.Fatalf("reset ok = %d %s", rec.Code, rec.Body.String())
	}

	// Direct GetHealthSummary with nil tailscale branch
	srv.tailscale = nil
	var buf bytes.Buffer
	_ = json.NewEncoder(&buf).Encode(srv.GetHealthSummary())
	if !strings.Contains(buf.String(), `"ip":"Disabled"`) {
		t.Fatalf("nil tailscale summary = %s", buf.String())
	}
}
