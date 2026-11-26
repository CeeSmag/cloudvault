package api_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"cloudvault/internal/api"
	"cloudvault/internal/auth"
	"cloudvault/internal/config"
	"cloudvault/internal/diag"
	"cloudvault/internal/media"
	"cloudvault/internal/storage"
	"cloudvault/internal/tailscale"
)

func setupTestServer(t *testing.T) (*api.Server, http.Handler, string, string) {
	t.Helper()
	srv, _, handler, pass, root := setupTestServerWith(t, storage.Options{})
	return srv, handler, pass, root
}

// setupTestServerWith is setupTestServer with storage options of the test's
// choosing (the folders are always temporary); it also returns the storage.
func setupTestServerWith(t *testing.T, opts storage.Options, mods ...func(*api.ServerOptions)) (*api.Server, *storage.Storage, http.Handler, string, string) {
	t.Helper()
	tempDir := t.TempDir()
	storeDir := filepath.Join(tempDir, "vault")
	trashDir := filepath.Join(tempDir, "trash")
	_ = os.MkdirAll(storeDir, 0755)

	opts.RootDir, opts.TrashDir = storeDir, trashDir
	store, err := storage.New(opts)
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

	so := api.ServerOptions{
		Storage:     store,
		AuthManager: authMgr,
		Tailscale:   tsMgr,
		Config:      cfg,
		OnReset: func() error {
			return nil
		},
	}
	for _, mod := range mods {
		mod(&so)
	}
	srv, err := api.NewServer(so)
	if err != nil {
		t.Fatalf("failed to create server: %v", err)
	}

	return srv, store, srv.Routes(), masterPass, storeDir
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

// The version comes from the build (scripts/build.sh stamps it), never from a
// constant someone edits.
func TestPingReportsBuildVersionAndCommit(t *testing.T) {
	oldVersion, oldCommit := config.Version, config.Commit
	t.Cleanup(func() { config.Version, config.Commit = oldVersion, oldCommit })
	config.Version, config.Commit = "2026.10.19.3", "abc1234"

	_, handler, _, _ := setupTestServer(t)
	req := httptest.NewRequest(http.MethodGet, "/api/ping", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	var res map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil {
		t.Fatalf("failed to decode response: %v", err)
	}
	if res["version"] != "2026.10.19.3" || res["commit"] != "abc1234" {
		t.Fatalf("ping version/commit = %v / %v, want the stamped build values", res["version"], res["commit"])
	}

	config.Commit = ""
	rec = httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/ping", nil))
	res = map[string]any{}
	_ = json.Unmarshal(rec.Body.Bytes(), &res)
	if _, has := res["commit"]; has {
		t.Fatalf("ping reports a commit when the build has none: %v", res["commit"])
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

	// 4. Logout (clears cookie and revokes token)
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

	// 4b. Reusing the logged-out token must be rejected
	revokedReq := httptest.NewRequest(http.MethodGet, "/api/session", nil)
	revokedReq.Header.Set("Authorization", "Bearer "+token)
	revokedRec := httptest.NewRecorder()
	handler.ServeHTTP(revokedRec, revokedReq)
	if revokedRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for revoked token after logout, got %d", revokedRec.Code)
	}

	// 4c. Sending raw master password as Bearer token must be rejected
	rawPassReq := httptest.NewRequest(http.MethodGet, "/api/session", nil)
	rawPassReq.Header.Set("Authorization", "Bearer "+masterPass)
	rawPassRec := httptest.NewRecorder()
	handler.ServeHTTP(rawPassRec, rawPassReq)
	if rawPassRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 when raw master password is used as Bearer token, got %d", rawPassRec.Code)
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

// The WebDAV mount was removed: /dav/ answers with a JSON 404 for every method.
func TestRemovedWebDAVAnswersJSONNotFound(t *testing.T) {
	_, handler, _, _ := setupTestServer(t)
	for _, method := range []string{"PROPFIND", "PUT", http.MethodGet, "OPTIONS"} {
		for _, path := range []string{"/dav/", "/dav/a.txt", "/dav"} {
			req := httptest.NewRequest(method, path, nil)
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			if rec.Code != http.StatusNotFound {
				t.Errorf("%s %s: HTTP %d, want 404", method, path, rec.Code)
				continue
			}
			if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
				t.Errorf("%s %s: Content-Type %q, want JSON", method, path, ct)
			}
			if !strings.Contains(rec.Body.String(), `"not_found"`) {
				t.Errorf("%s %s: body %q has no not_found code", method, path, rec.Body.String())
			}
		}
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

func TestHLSStreamingAndSeekAndSubtitles(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not installed; skipping HLS integration test")
	}
	if _, err := exec.LookPath("ffprobe"); err != nil {
		t.Skip("ffprobe not installed; skipping HLS integration test")
	}

	_, handler, masterPass, storeDir := setupTestServer(t)
	token := loginAndGetToken(t, handler, masterPass)

	srtPath := filepath.Join(t.TempDir(), "sub.srt")
	srtContent := "1\n00:00:00,500 --> 00:00:03,000\nHello Mobile Browser\n"
	if err := os.WriteFile(srtPath, []byte(srtContent), 0644); err != nil {
		t.Fatalf("failed to write test srt: %v", err)
	}

	mkvPath := filepath.Join(storeDir, "sample.mkv")
	genCmd := exec.Command("ffmpeg",
		"-y", "-hide_banner", "-loglevel", "error",
		"-f", "lavfi", "-i", "testsrc=duration=9:size=320x180:rate=24",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=9",
		"-i", srtPath,
		"-c:v", "libx264", "-pix_fmt", "yuv420p", "-preset", "ultrafast",
		"-c:a", "ac3",
		"-c:s", "srt",
		mkvPath,
	)
	if out, err := genCmd.CombinedOutput(); err != nil {
		t.Fatalf("failed to generate test mkv: %v (%s)", err, string(out))
	}

	// 1. Probe /api/fs/video/info
	infoReq := httptest.NewRequest(http.MethodGet, "/api/fs/video/info?path=/sample.mkv", nil)
	infoReq.Header.Set("Authorization", "Bearer "+token)
	infoRec := httptest.NewRecorder()
	handler.ServeHTTP(infoRec, infoReq)
	if infoRec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK from /api/fs/video/info, got %d: %s", infoRec.Code, infoRec.Body.String())
	}
	var meta media.VideoMetadata
	if err := json.Unmarshal(infoRec.Body.Bytes(), &meta); err != nil {
		t.Fatalf("failed to decode VideoMetadata: %v", err)
	}
	if !meta.NeedsStream || meta.CanDirectPlay {
		t.Fatalf("expected MKV to require stream, got NeedsStream=%v CanDirectPlay=%v", meta.NeedsStream, meta.CanDirectPlay)
	}
	if !meta.CanDirectRemux {
		t.Fatalf("expected 8-bit H.264 MKV to have CanDirectRemux=true")
	}
	if len(meta.Subtitles) != 1 {
		t.Fatalf("expected 1 subtitle track, got %d", len(meta.Subtitles))
	}

	// 2. Request VOD HLS Playlist
	m3u8Req := httptest.NewRequest(http.MethodGet, "/api/fs/video/hls/index.m3u8?path=/sample.mkv&quality=720p", nil)
	m3u8Req.Header.Set("Authorization", "Bearer "+token)
	m3u8Rec := httptest.NewRecorder()
	handler.ServeHTTP(m3u8Rec, m3u8Req)
	if m3u8Rec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK from /api/fs/video/hls/index.m3u8, got %d: %s", m3u8Rec.Code, m3u8Rec.Body.String())
	}
	playlist := m3u8Rec.Body.String()
	if !strings.Contains(playlist, "#EXT-X-PLAYLIST-TYPE:VOD") || !strings.Contains(playlist, "#EXT-X-ENDLIST") {
		t.Fatalf("expected complete VOD playlist, got:\n%s", playlist)
	}
	if !strings.Contains(playlist, "seg=0") || !strings.Contains(playlist, "seg=2") {
		t.Fatalf("expected segment entries seg=0 and seg=2 in playlist:\n%s", playlist)
	}

	// 3. Request initial segment 0
	seg0Req := httptest.NewRequest(http.MethodGet, "/api/fs/video/hls/segment?path=/sample.mkv&quality=720p&seg=0", nil)
	seg0Req.Header.Set("Authorization", "Bearer "+token)
	seg0Rec := httptest.NewRecorder()
	handler.ServeHTTP(seg0Rec, seg0Req)
	if seg0Rec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK for segment 0, got %d: %s", seg0Rec.Code, seg0Rec.Body.String())
	}
	if seg0Rec.Body.Len() < 188 || seg0Rec.Body.Bytes()[0] != 0x47 {
		t.Fatalf("expected valid MPEG-TS packet starting with 0x47 for seg 0, len=%d", seg0Rec.Body.Len())
	}

	// 4. Seek directly to segment 2
	seg2Req := httptest.NewRequest(http.MethodGet, "/api/fs/video/hls/segment?path=/sample.mkv&quality=720p&seg=2", nil)
	seg2Req.Header.Set("Authorization", "Bearer "+token)
	seg2Rec := httptest.NewRecorder()
	handler.ServeHTTP(seg2Rec, seg2Req)
	if seg2Rec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK for seeked segment 2, got %d: %s", seg2Rec.Code, seg2Rec.Body.String())
	}
	if seg2Rec.Body.Len() < 188 || seg2Rec.Body.Bytes()[0] != 0x47 {
		t.Fatalf("expected valid MPEG-TS packet starting with 0x47 for seg 2, len=%d", seg2Rec.Body.Len())
	}

	// 5. Extract WebVTT subtitles on the fly
	subReq := httptest.NewRequest(http.MethodGet, "/api/fs/video/subtitles?path=/sample.mkv&track=0", nil)
	subReq.Header.Set("Authorization", "Bearer "+token)
	subRec := httptest.NewRecorder()
	handler.ServeHTTP(subRec, subReq)
	if subRec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK for subtitles, got %d: %s", subRec.Code, subRec.Body.String())
	}
	if !strings.Contains(subRec.Body.String(), "WEBVTT") || !strings.Contains(subRec.Body.String(), "Hello Mobile Browser") {
		t.Fatalf("unexpected WebVTT output:\n%s", subRec.Body.String())
	}

	// 6. Stop HLS session
	stopReq := httptest.NewRequest(http.MethodDelete, "/api/fs/video/hls?path=/sample.mkv", nil)
	stopReq.Header.Set("Authorization", "Bearer "+token)
	stopRec := httptest.NewRecorder()
	handler.ServeHTTP(stopRec, stopReq)
	if stopRec.Code != http.StatusOK {
		t.Fatalf("expected 200 OK for DELETE /api/fs/video/hls, got %d", stopRec.Code)
	}
}

func TestWriteFSErrorLogsUnderlyingCauseOn500(t *testing.T) {
	diag.GlobalLogBuffer.Clear()
	req := httptest.NewRequest(http.MethodPost, "/api/fs/rename", nil)
	rec := httptest.NewRecorder()

	cause := fmt.Errorf("simulated disk I/O failure")
	h := api.RequestIDMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		api.WriteFSError(w, r, cause, "Failed to rename item")
	}))
	h.ServeHTTP(rec, req)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500, got %d", rec.Code)
	}
	reqID := rec.Header().Get("X-Request-ID")
	if reqID == "" {
		t.Fatalf("expected X-Request-ID header")
	}

	entries := diag.GlobalLogBuffer.GetEntries(10, diag.LevelError, "HTTP")
	found := false
	for _, e := range entries {
		if strings.Contains(e.Message, reqID) && strings.Contains(e.Details, "simulated disk I/O failure") {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected error log with request_id=%s and cause in Details, got entries: %+v", reqID, entries)
	}
}
