package api_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"cloudvault/internal/api"
	"cloudvault/internal/api/localapi"
	"cloudvault/internal/config"
	"cloudvault/internal/storage"
)

// localSettings sends a request for /api/system/settings from this machine.
func localSettings(t *testing.T, handler http.Handler, token, method, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, "/api/system/settings", strings.NewReader(body))
	req.RemoteAddr = "127.0.0.1:12345"
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

// The trash days are changed without a restart: saved, used by the storage and
// told in the answer. A number that cannot be chosen changes nothing.
func TestSystemSettingsChangesTheTrashDays(t *testing.T) {
	onDisk := config.DefaultConfig()
	_, st, handler, pass, _ := setupTestServerWith(t, storage.Options{TrashTTLDays: 30}, func(o *api.ServerOptions) {
		o.OnUpdateConfig = func(mut func(*config.Config)) error { mut(onDisk); return nil }
	})
	token := loginAndGetToken(t, handler, pass)

	for _, bad := range []string{"0", "-1", "3651"} {
		if rec := localSettings(t, handler, token, http.MethodPost, `{"trash_ttl_days":`+bad+`}`); rec.Code != http.StatusBadRequest {
			t.Errorf("%s days: %d %s", bad, rec.Code, rec.Body)
		}
	}
	if onDisk.TrashTTLDays != 30 || st.TrashDays() != 30 {
		t.Fatalf("a refused number was used: file %d, storage %d", onDisk.TrashTTLDays, st.TrashDays())
	}

	rec := localSettings(t, handler, token, http.MethodPost, `{"trash_ttl_days":365}`)
	var got localapi.SettingsSnapshot
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("%d %s: %v", rec.Code, rec.Body, err)
	}
	if got.TrashDays != 365 || onDisk.TrashTTLDays != 365 || st.TrashDays() != 365 {
		t.Fatalf("answer %d, file %d, storage %d, want 365", got.TrashDays, onDisk.TrashTTLDays, st.TrashDays())
	}
}

// The running server tells the dashboard its address and folder, the folder
// only as a mark: an answer never holds a path of this computer.
func TestSystemSettingsTellsAddressAndFolder(t *testing.T) {
	_, _, handler, pass, dir := setupTestServerWith(t, storage.Options{}, func(o *api.ServerOptions) { o.Config.ListenAddr = "127.0.0.1:8099" })
	rec := localSettings(t, handler, loginAndGetToken(t, handler, pass), http.MethodGet, "")
	var got localapi.SettingsSnapshot
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.ListenAddr != "127.0.0.1:8099" || got.StorageMark != localapi.FolderMark(dir) {
		t.Fatalf("settings: %+v", got)
	}
	if strings.Contains(rec.Body.String(), dir) {
		t.Fatalf("the answer names a folder of this computer: %s", rec.Body)
	}
	if localapi.FolderMark(dir) != localapi.FolderMark(dir+"/") || localapi.FolderMark(dir) == localapi.FolderMark(dir+"2") {
		t.Fatal("a mark stands for one folder, however it is written")
	}
}
