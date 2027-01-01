package api_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"cloudvault/internal/api"
	"cloudvault/internal/config"
	"cloudvault/internal/release"
	"cloudvault/internal/release/fakegithub"
	"cloudvault/internal/storage"
)

func TestSPAHandlerEnabledAndDisabled(t *testing.T) {
	testFS := fstest.MapFS{
		"index.html":       {Data: []byte("<html><body>CloudVault SPA</body></html>")},
		"assets/style.css": {Data: []byte("body { background: #000; }")},
	}

	enabled := true
	h := api.SPAHandler(testFS, func() bool { return enabled })

	// When enabled, root serves index.html
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "CloudVault SPA") {
		t.Fatalf("enabled root: code %d, body %q", rec.Code, rec.Body.String())
	}

	// When enabled, static assets are served
	req = httptest.NewRequest(http.MethodGet, "/assets/style.css", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "background: #000") {
		t.Fatalf("enabled asset: code %d, body %q", rec.Code, rec.Body.String())
	}

	// When disabled, browser requests receive standard 404 HTML page
	enabled = false
	req = httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Accept", "text/html,application/xhtml+xml")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("disabled root: got status %d, want 404", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "text/html") {
		t.Fatalf("disabled root content-type: %q, want text/html", ct)
	}
	if !strings.Contains(rec.Body.String(), "<h1>404 Not Found</h1>") {
		t.Fatalf("disabled root body: %s", rec.Body.String())
	}

	// When disabled, JSON clients receive 404 JSON error
	req = httptest.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("Accept", "application/json")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("disabled root JSON: got status %d, want 404", rec.Code)
	}
	var errResp map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &errResp); err != nil {
		t.Fatalf("disabled root returned non-JSON: %v (%s)", err, rec.Body.String())
	}
	if errResp["code"] != "not_found" || errResp["error"] != "Not found" {
		t.Fatalf("disabled root unexpected JSON: %v", errResp)
	}

	// Assets also return 404 when disabled
	req = httptest.NewRequest(http.MethodGet, "/assets/style.css", nil)
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("disabled asset: got status %d, want 404", rec.Code)
	}
}

func TestWebappDisableAndHotReloadWithClientCompatibility(t *testing.T) {
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	fakegithub.New(t).OfferWeb(t, "1.0.0", map[string]string{"index.html": "<html>CloudVault SPA</html>", "assets/app.js": "console.log('spa')"})
	if err := release.InstallWeb(t.Context(), io.Discard); err != nil {
		t.Fatal(err)
	}

	var cfg *config.Config
	_, _, handler, pass, _ := setupTestServerWith(t, storage.Options{}, func(o *api.ServerOptions) {
		cfg = o.Config
		cfg.WebappEnabled = true
		o.OnUpdateConfig = func(mut func(*config.Config)) error {
			mut(cfg)
			return nil
		}
	})
	token := loginAndGetToken(t, handler, pass)

	// 1. Web app is initially enabled
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "CloudVault SPA") {
		t.Fatalf("initial root: code %d, body %q", rec.Code, rec.Body.String())
	}

	// 2. Hot-reload: Disable Web App via POST /api/system/settings
	req = httptest.NewRequest(http.MethodPost, "/api/system/settings", strings.NewReader(`{"webapp_enabled":false}`))
	req.RemoteAddr = "127.0.0.1:12345"
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("hot-reload POST /api/system/settings: %d %s", rec.Code, rec.Body.String())
	}
	var settingsResp map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &settingsResp); err != nil {
		t.Fatalf("parse settings response: %v", err)
	}
	if settingsResp["webapp_enabled"] != false {
		t.Fatalf("expected webapp_enabled=false in response, got %v", settingsResp["webapp_enabled"])
	}
	if cfg.WebappEnabled != false {
		t.Fatalf("expected cfg.WebappEnabled to be updated to false on disk")
	}

	// 3. Verify web app requests now receive 404 Not Found HTML page
	req = httptest.NewRequest(http.MethodGet, "/", nil)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("disabled webapp root: got code %d, want 404", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "404 Not Found") || !strings.Contains(rec.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("expected 404 Not Found HTML, got %s (content-type: %s)", rec.Body.String(), rec.Header().Get("Content-Type"))
	}

	req = httptest.NewRequest(http.MethodGet, "/assets/app.js", nil)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("disabled webapp asset: got code %d, want 404", rec.Code)
	}

	// 4. CRITICAL: Native clients like VaultDrive MUST STILL WORK completely!
	// Test /api/ping
	req = httptest.NewRequest(http.MethodGet, "/api/ping", nil)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("VaultDrive /api/ping: got %d, want 200", rec.Code)
	}

	// Test /api/login
	loginReq := httptest.NewRequest(http.MethodPost, "/api/login", strings.NewReader(`{"password":"`+pass+`"}`))
	loginReq.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, loginReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("VaultDrive /api/login: got %d, want 200", rec.Code)
	}

	// Test /api/fs/list
	listReq := httptest.NewRequest(http.MethodGet, "/api/fs/list?path=/", nil)
	listReq.Header.Set("Authorization", "Bearer "+token)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, listReq)
	if rec.Code != http.StatusOK {
		t.Fatalf("VaultDrive /api/fs/list: got %d, want 200", rec.Code)
	}

	// 5. Hot-reload: Re-enable Web App via POST /api/system/settings
	req = httptest.NewRequest(http.MethodPost, "/api/system/settings", strings.NewReader(`{"webapp_enabled":true}`))
	req.RemoteAddr = "127.0.0.1:12345"
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("re-enable POST /api/system/settings: %d %s", rec.Code, rec.Body.String())
	}

	// Verify web app is immediately active again
	req = httptest.NewRequest(http.MethodGet, "/", nil)
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "CloudVault SPA") {
		t.Fatalf("re-enabled root: code %d, body %q", rec.Code, rec.Body.String())
	}
}
