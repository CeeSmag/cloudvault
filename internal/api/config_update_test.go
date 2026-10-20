package api_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"cloudvault/internal/api"
	"cloudvault/internal/config"
	"cloudvault/internal/storage"
)

// Saving Tailscale settings from the server changes only those: a storage
// limit the dashboard saved while the server still runs with its older copy
// must survive (it waits for a restart, it is not undone).
func TestServerSavesOnlyWhatItChanges(t *testing.T) {
	onDisk := config.DefaultConfig()
	onDisk.StorageLimitMB = 20480 // saved by the dashboard after the server started
	onDisk.MasterPassword = "newer-password"
	_, _, handler, pass, _ := setupTestServerWith(t, storage.Options{}, func(o *api.ServerOptions) {
		o.OnUpdateConfig = func(mut func(*config.Config)) error {
			mut(onDisk)
			return nil
		}
	})
	token := loginAndGetToken(t, handler, pass)

	req := httptest.NewRequest(http.MethodPost, "/api/system/tailscale", strings.NewReader(`{"hostname":"office","https":false}`))
	req.RemoteAddr = "127.0.0.1:12345"
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("tailscale settings: %d %s", rec.Code, rec.Body)
	}
	if onDisk.TailscaleHostname != "cloudvault-office" || onDisk.TailscaleHTTPS {
		t.Errorf("the Tailscale change was not saved: %q https=%v", onDisk.TailscaleHostname, onDisk.TailscaleHTTPS)
	}
	if onDisk.StorageLimitMB != 20480 || onDisk.MasterPassword != "newer-password" {
		t.Errorf("the server undid newer saves: limit %d, password %q", onDisk.StorageLimitMB, onDisk.MasterPassword)
	}
}

// /api/system/settings answers what the running server uses, and only to
// requests from this machine.
func TestSystemSettingsAnswersTheRunningValues(t *testing.T) {
	_, _, handler, pass, _ := setupTestServerWith(t, storage.Options{StorageLimitMB: 20480, DiskReserveMB: 1024})
	token := loginAndGetToken(t, handler, pass)
	get := func(remote string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/api/system/settings", nil)
		req.RemoteAddr = remote
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	if rec := get("192.0.2.1:12345"); rec.Code != http.StatusNotFound {
		t.Fatalf("a remote request got %d", rec.Code)
	}
	rec := get("127.0.0.1:12345")
	got := decode(t, rec)
	if got["storage_limit_mb"] != float64(20480) || got["disk_reserve_mb"] != float64(1024) || got["hardware_accel"] != "auto" {
		t.Fatalf("settings: %v", got)
	}
}
