package api_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cloudvault/internal/api"
	"cloudvault/internal/auth"
	"cloudvault/internal/config"
	"cloudvault/internal/storage"
	"cloudvault/internal/tailscale"
)

func setupTestServer(t *testing.T) (*api.Server, http.Handler, string, string) {
	t.Helper()
	tempDir := t.TempDir()
	storeDir := filepath.Join(tempDir, "vault")
	trashDir := filepath.Join(tempDir, "trash")
	_ = os.MkdirAll(storeDir, 0755)

	store, err := storage.New(storage.Options{
		RootDir:  storeDir,
		TrashDir: trashDir,
	})
	if err != nil {
		t.Fatalf("failed to init storage: %v", err)
	}

	authMgr := auth.NewManager()
	cfg := config.DefaultConfig()
	masterPass := "correct-master-password"
	cfg.MasterPassword = masterPass
	cfg.StorageDir = storeDir

	tsMgr := tailscale.NewManager(tailscale.ManagerOptions{
		StateDir: filepath.Join(tempDir, "tsnet-state"),
	})

	srv, err := api.NewServer(api.ServerOptions{
		Storage:     store,
		AuthManager: authMgr,
		Tailscale:   tsMgr,
		Config:      cfg,
		OnReset: func() error {
			return nil
		},
	})
	if err != nil {
		t.Fatalf("failed to create server: %v", err)
	}

	return srv, srv.Routes(), masterPass, storeDir
}

func loginAndGetToken(t *testing.T, handler http.Handler, password string) string {
	t.Helper()
	body := fmt.Sprintf(`{"password":%q}`, password)
	req := httptest.NewRequest(http.MethodPost, "/api/login", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("login failed: code %d, body: %s", rec.Code, rec.Body.String())
	}

	var res struct {
		Success bool   `json:"success"`
		Token   string `json:"token"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatalf("failed to parse login response: %v", err)
	}
	if res.Token == "" {
		t.Fatalf("expected non-empty token")
	}
	return res.Token
}

func TestPingEndpoint(t *testing.T) {
	_, handler, _, _ := setupTestServer(t)

	req := httptest.NewRequest(http.MethodGet, "/api/ping", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK, got %d", rec.Code)
	}

	var res map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}
	if res["status"] != "ok" || res["app"] != "cloudvault" {
		t.Fatalf("unexpected ping response: %v", res)
	}
}

func TestAuthFlow(t *testing.T) {
	_, handler, masterPass, _ := setupTestServer(t)

	// 1. Invalid password
	badReq := httptest.NewRequest(http.MethodPost, "/api/login", strings.NewReader(`{"password":"wrong-pass"}`))
	badReq.Header.Set("Content-Type", "application/json")
	badRec := httptest.NewRecorder()
	handler.ServeHTTP(badRec, badReq)
	if badRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 Unauthorized, got %d", badRec.Code)
	}

	// 2. Successful login
	token := loginAndGetToken(t, handler, masterPass)

	// 3. Check session with token
	sessReq := httptest.NewRequest(http.MethodGet, "/api/session", nil)
	sessReq.Header.Set("Authorization", "Bearer "+token)
	sessRec := httptest.NewRecorder()
	handler.ServeHTTP(sessRec, sessReq)
	if sessRec.Code != http.StatusOK {
		t.Fatalf("session check failed: code %d, body: %s", sessRec.Code, sessRec.Body.String())
	}

	// 4. Logout (clears cookie)
	logoutReq := httptest.NewRequest(http.MethodPost, "/api/logout", nil)
	logoutReq.Header.Set("Authorization", "Bearer "+token)
	logoutRec := httptest.NewRecorder()
	handler.ServeHTTP(logoutRec, logoutReq)
	if logoutRec.Code != http.StatusOK {
		t.Fatalf("logout failed: code %d", logoutRec.Code)
	}
	cookies := logoutRec.Result().Cookies()
	var cleared bool
	for _, c := range cookies {
		if c.Name == "cv_session" && (c.MaxAge < 0 || c.Value == "") {
			cleared = true
			break
		}
	}
	if !cleared {
		t.Fatalf("expected cv_session cookie to be cleared on logout")
	}

	// 5. Check session with invalid token (should be rejected)
	badSessReq := httptest.NewRequest(http.MethodGet, "/api/session", nil)
	badSessReq.Header.Set("Authorization", "Bearer invalid-token-value")
	badSessRec := httptest.NewRecorder()
	handler.ServeHTTP(badSessRec, badSessReq)
	if badSessRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for invalid token, got %d", badSessRec.Code)
	}
}

func TestFileSystemCRUD(t *testing.T) {
	_, handler, masterPass, _ := setupTestServer(t)
	token := loginAndGetToken(t, handler, masterPass)
	authHeader := "Bearer " + token

	// 1. Create a directory
	mkdirReq := httptest.NewRequest(http.MethodPost, "/api/fs/new", strings.NewReader(`{"path":"/documents","type":"dir"}`))
	mkdirReq.Header.Set("Content-Type", "application/json")
	mkdirReq.Header.Set("Authorization", authHeader)
	mkdirRec := httptest.NewRecorder()
	handler.ServeHTTP(mkdirRec, mkdirReq)
	if mkdirRec.Code != http.StatusOK {
		t.Fatalf("failed to create dir: %d, body: %s", mkdirRec.Code, mkdirRec.Body.String())
	}

	// 2. Write file content
	writeBody := `{"path":"/documents/hello.txt","content":"Hello, CloudVault!"}`
	writeReq := httptest.NewRequest(http.MethodPost, "/api/fs/content", strings.NewReader(writeBody))
	writeReq.Header.Set("Content-Type", "application/json")
	writeReq.Header.Set("Authorization", authHeader)
	writeRec := httptest.NewRecorder()
	handler.ServeHTTP(writeRec, writeReq)
	if writeRec.Code != http.StatusOK {
		t.Fatalf("failed to write content: %d, body: %s", writeRec.Code, writeRec.Body.String())
	}

	// 3. Read file content
	readReq := httptest.NewRequest(http.MethodGet, "/api/fs/content?path=/documents/hello.txt", nil)
	readReq.Header.Set("Authorization", authHeader)
	readRec := httptest.NewRecorder()
	handler.ServeHTTP(readRec, readReq)
	if readRec.Code != http.StatusOK {
		t.Fatalf("failed to read content: %d", readRec.Code)
	}
	if readRec.Body.String() != "Hello, CloudVault!" {
		t.Fatalf("content mismatch: got %q", readRec.Body.String())
	}

	// 4. List directory
	listReq := httptest.NewRequest(http.MethodGet, "/api/fs/list?path=/documents", nil)
	listReq.Header.Set("Authorization", authHeader)
	listRec := httptest.NewRecorder()
	handler.ServeHTTP(listRec, listReq)
	if listRec.Code != http.StatusOK {
		t.Fatalf("failed to list dir: %d", listRec.Code)
	}
	var items []struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(listRec.Body.Bytes(), &items); err != nil {
		t.Fatalf("failed to parse list response: %v", err)
	}
	if len(items) != 1 || items[0].Name != "hello.txt" {
		t.Fatalf("unexpected items in dir: %+v", items)
	}

	// 5. Properties
	propReq := httptest.NewRequest(http.MethodGet, "/api/fs/properties?path=/documents/hello.txt", nil)
	propReq.Header.Set("Authorization", authHeader)
	propRec := httptest.NewRecorder()
	handler.ServeHTTP(propRec, propReq)
	if propRec.Code != http.StatusOK {
		t.Fatalf("properties failed: %d", propRec.Code)
	}

	// 6. Rename
	renameReq := httptest.NewRequest(http.MethodPost, "/api/fs/rename", strings.NewReader(`{"path":"/documents/hello.txt","new_name":"notes.txt"}`))
	renameReq.Header.Set("Content-Type", "application/json")
	renameReq.Header.Set("Authorization", authHeader)
	renameRec := httptest.NewRecorder()
	handler.ServeHTTP(renameRec, renameReq)
	if renameRec.Code != http.StatusOK {
		t.Fatalf("rename failed: %d, body: %s", renameRec.Code, renameRec.Body.String())
	}

	// 7. Copy
	copyReq := httptest.NewRequest(http.MethodPost, "/api/fs/copy", strings.NewReader(`{"src":"/documents/notes.txt","dest":"/"}`))
	copyReq.Header.Set("Content-Type", "application/json")
	copyReq.Header.Set("Authorization", authHeader)
	copyRec := httptest.NewRecorder()
	handler.ServeHTTP(copyRec, copyReq)
	if copyRec.Code != http.StatusOK {
		t.Fatalf("copy failed: %d, body: %s", copyRec.Code, copyRec.Body.String())
	}

	// 8. Stats
	statsReq := httptest.NewRequest(http.MethodGet, "/api/fs/stats", nil)
	statsReq.Header.Set("Authorization", authHeader)
	statsRec := httptest.NewRecorder()
	handler.ServeHTTP(statsRec, statsReq)
	if statsRec.Code != http.StatusOK {
		t.Fatalf("stats failed: %d", statsRec.Code)
	}

	// 9. Trash
	trashReq := httptest.NewRequest(http.MethodPost, "/api/fs/trash", strings.NewReader(`{"path":"/notes.txt"}`))
	trashReq.Header.Set("Content-Type", "application/json")
	trashReq.Header.Set("Authorization", authHeader)
	trashRec := httptest.NewRecorder()
	handler.ServeHTTP(trashRec, trashReq)
	if trashRec.Code != http.StatusOK {
		t.Fatalf("trash failed: %d, body: %s", trashRec.Code, trashRec.Body.String())
	}

	// 10. List trash
	listTrashReq := httptest.NewRequest(http.MethodGet, "/api/fs/trash", nil)
	listTrashReq.Header.Set("Authorization", authHeader)
	listTrashRec := httptest.NewRecorder()
	handler.ServeHTTP(listTrashRec, listTrashReq)
	if listTrashRec.Code != http.StatusOK {
		t.Fatalf("list trash failed: %d", listTrashRec.Code)
	}

	// 11. Permanent delete
	permReq := httptest.NewRequest(http.MethodPost, "/api/fs/permanent", strings.NewReader(`{"path":"/documents"}`))
	permReq.Header.Set("Content-Type", "application/json")
	permReq.Header.Set("Authorization", authHeader)
	permRec := httptest.NewRecorder()
	handler.ServeHTTP(permRec, permReq)
	if permRec.Code != http.StatusOK {
		t.Fatalf("permanent delete failed: %d, body: %s", permRec.Code, permRec.Body.String())
	}
}

func TestSystemEndpoints(t *testing.T) {
	_, handler, masterPass, _ := setupTestServer(t)
	token := loginAndGetToken(t, handler, masterPass)
	authHeader := "Bearer " + token

	// 1. Non-local request should be rejected (404) by LocalOnly middleware
	remoteReq := httptest.NewRequest(http.MethodGet, "/api/system/health", nil)
	remoteReq.RemoteAddr = "192.0.2.1:12345"
	remoteReq.Header.Set("Authorization", authHeader)
	remoteRec := httptest.NewRecorder()
	handler.ServeHTTP(remoteRec, remoteReq)
	if remoteRec.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for remote IP on /api/system/health, got %d", remoteRec.Code)
	}

	// 2. Direct local request should succeed
	localReq := httptest.NewRequest(http.MethodGet, "/api/system/health", nil)
	localReq.RemoteAddr = "127.0.0.1:12345"
	localReq.Header.Set("Authorization", authHeader)
	localRec := httptest.NewRecorder()
	handler.ServeHTTP(localRec, localReq)
	if localRec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK for local IP, got %d, body: %s", localRec.Code, localRec.Body.String())
	}

	// 3. System debug endpoint
	debugReq := httptest.NewRequest(http.MethodGet, "/api/system/debug", nil)
	debugReq.RemoteAddr = "127.0.0.1:12345"
	debugReq.Header.Set("Authorization", authHeader)
	debugRec := httptest.NewRecorder()
	handler.ServeHTTP(debugRec, debugReq)
	if debugRec.Code != http.StatusOK {
		t.Fatalf("debug endpoint failed: %d", debugRec.Code)
	}

	// 4. System logs endpoint
	logsReq := httptest.NewRequest(http.MethodGet, "/api/system/logs?limit=10", nil)
	logsReq.RemoteAddr = "127.0.0.1:12345"
	logsReq.Header.Set("Authorization", authHeader)
	logsRec := httptest.NewRecorder()
	handler.ServeHTTP(logsRec, logsReq)
	if logsRec.Code != http.StatusOK {
		t.Fatalf("logs endpoint failed: %d", logsRec.Code)
	}

	// 5. System reset endpoint
	resetReq := httptest.NewRequest(http.MethodPost, "/api/system/reset", nil)
	resetReq.RemoteAddr = "127.0.0.1:12345"
	resetReq.Header.Set("Authorization", authHeader)
	resetRec := httptest.NewRecorder()
	handler.ServeHTTP(resetRec, resetReq)
	if resetRec.Code != http.StatusOK {
		t.Fatalf("reset endpoint failed: %d, body: %s", resetRec.Code, resetRec.Body.String())
	}

	// 6. Verify server is locked after reset (503 Service Unavailable)
	lockedReq := httptest.NewRequest(http.MethodPost, "/api/login", strings.NewReader(fmt.Sprintf(`{"password":%q}`, masterPass)))
	lockedReq.Header.Set("Content-Type", "application/json")
	lockedRec := httptest.NewRecorder()
	handler.ServeHTTP(lockedRec, lockedReq)
	if lockedRec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 Service Unavailable after reset, got %d", lockedRec.Code)
	}
}

func TestWebDAVBasicAuth(t *testing.T) {
	_, handler, masterPass, _ := setupTestServer(t)

	// PROPFIND on /dav/ with correct basic auth
	req := httptest.NewRequest("PROPFIND", "/dav/", nil)
	req.SetBasicAuth("vault", masterPass)
	req.Header.Set("Depth", "0")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	// 207 Multi-Status is standard WebDAV response
	if rec.Code != http.StatusMultiStatus {
		t.Fatalf("expected 207 Multi-Status for WebDAV PROPFIND, got %d, body: %s", rec.Code, rec.Body.String())
	}
}

func TestRawFileStreaming(t *testing.T) {
	_, handler, masterPass, storeDir := setupTestServer(t)
	token := loginAndGetToken(t, handler, masterPass)

	testFilePath := filepath.Join(storeDir, "stream.txt")
	testData := []byte("0123456789abcdefghij")
	if err := os.WriteFile(testFilePath, testData, 0644); err != nil {
		t.Fatalf("failed to create test file: %v", err)
	}

	// Full get
	req := httptest.NewRequest(http.MethodGet, "/files/stream.txt", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK for /files/, got %d", rec.Code)
	}
	if !bytes.Equal(rec.Body.Bytes(), testData) {
		t.Fatalf("data mismatch on /files/: got %q", rec.Body.String())
	}

	// Range request (bytes 5-9 -> "56789")
	rangeReq := httptest.NewRequest(http.MethodGet, "/api/fs/raw?path=/stream.txt", nil)
	rangeReq.Header.Set("Authorization", "Bearer "+token)
	rangeReq.Header.Set("Range", "bytes=5-9")
	rangeRec := httptest.NewRecorder()
	handler.ServeHTTP(rangeRec, rangeReq)
	if rangeRec.Code != http.StatusPartialContent {
		t.Fatalf("expected 206 Partial Content, got %d", rangeRec.Code)
	}
	if rangeRec.Body.String() != "56789" {
		t.Fatalf("expected '56789', got %q", rangeRec.Body.String())
	}
}
