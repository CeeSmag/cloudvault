package api_test

import (
	"context"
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
	"github.com/cucumber/godog"
)

type apiWorld struct {
	t         *testing.T
	srv       *api.Server
	store     *storage.Storage
	handler   http.Handler
	password  string
	rootDir   string
	token     string
	lastResp  *httptest.ResponseRecorder
	lastETag  string
	feedEpoch string
	feedSeq   int64
}

func (w *apiWorld) reset() {
	if w.store != nil {
		_ = w.store.Close()
	}
	tempDir := w.t.TempDir()
	storeDir := filepath.Join(tempDir, "vault")
	trashDir := filepath.Join(tempDir, "trash")
	_ = os.MkdirAll(storeDir, 0755)

	store, err := storage.New(storage.Options{RootDir: storeDir, TrashDir: trashDir})
	if err != nil {
		w.t.Fatalf("bdd storage init: %v", err)
	}
	w.t.Cleanup(func() { _ = store.Close() })

	authMgr := auth.NewManager()
	authMgr.SetSecret([]byte("01234567890123456789012345678901"))
	cfg := config.DefaultConfig()
	cfg.MasterPassword = "test-password"
	cfg.StorageDir = storeDir

	tsMgr := tailscale.NewManager(tailscale.ManagerOptions{
		StateDir: filepath.Join(tempDir, "tsnet-state"),
	})

	srv, err := api.NewServer(api.ServerOptions{
		Storage:     store,
		AuthManager: authMgr,
		Tailscale:   tsMgr,
		Config:      cfg,
		OnReset:     func() error { return nil },
	})
	if err != nil {
		w.t.Fatalf("bdd server init: %v", err)
	}

	w.srv = srv
	w.store = store
	w.handler = srv.Routes()
	w.password = cfg.MasterPassword
	w.rootDir = storeDir
	w.token = ""
	w.lastResp = nil
	w.lastETag = ""
	w.feedEpoch = ""
	w.feedSeq = 0
}

func (w *apiWorld) doRequest(method, target, body string, headers map[string]string, remoteAddr string) {
	var reader *strings.Reader
	if body != "" {
		reader = strings.NewReader(body)
	} else {
		reader = strings.NewReader("")
	}
	req := httptest.NewRequest(method, target, reader)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if remoteAddr != "" {
		req.RemoteAddr = remoteAddr
	}
	rec := httptest.NewRecorder()
	w.handler.ServeHTTP(rec, req)
	w.lastResp = rec
	if etag := rec.Header().Get("ETag"); etag != "" {
		w.lastETag = etag
	}
}

func (w *apiWorld) aFreshCloudVaultServer() error {
	w.reset()
	return nil
}

func (w *apiWorld) anAuthenticatedCloudVaultSession() error {
	w.reset()
	if err := w.iLogInWithTheMasterPassword(); err != nil {
		return err
	}
	if w.lastResp.Code != http.StatusOK || w.token == "" {
		return fmt.Errorf("expected successful login, got status %d body %s", w.lastResp.Code, w.lastResp.Body.String())
	}
	return nil
}

func (w *apiWorld) aFileExistsWithContent(relPath, content string) error {
	return w.store.CreateFile(context.Background(), relPath, []byte(content))
}

func (w *apiWorld) iLogInWithTheMasterPassword() error {
	payload := fmt.Sprintf(`{"password":%q}`, w.password)
	w.doRequest(http.MethodPost, "/api/login", payload, nil, "")
	if w.lastResp.Code == http.StatusOK {
		var res map[string]any
		if err := json.Unmarshal(w.lastResp.Body.Bytes(), &res); err == nil {
			if tok, ok := res["token"].(string); ok {
				w.token = tok
			}
		}
	}
	return nil
}

func (w *apiWorld) iSendRequestTo(method, path string) error {
	w.doRequest(method, path, "", nil, "")
	return nil
}

func (w *apiWorld) iSendRequestWithRawPasswordBearer(method, path string) error {
	w.doRequest(method, path, "", map[string]string{
		"Authorization": "Bearer " + w.password,
	}, "")
	return nil
}

func (w *apiWorld) iSendAuthenticatedRequestTo(method, path string) error {
	w.doRequest(method, path, "", map[string]string{
		"Authorization": "Bearer " + w.token,
	}, "")
	return nil
}

func (w *apiWorld) iSendAuthenticatedRemoteRequestTo(method, path, remoteAddr string) error {
	w.doRequest(method, path, "", map[string]string{
		"Authorization": "Bearer " + w.token,
	}, remoteAddr)
	return nil
}

func (w *apiWorld) iSendAuthenticatedRequestWithLastETag(method, path, headerName string) error {
	w.doRequest(method, path, "", map[string]string{
		"Authorization": "Bearer " + w.token,
		headerName:      w.lastETag,
	}, "")
	return nil
}

func (w *apiWorld) iPostJSONTo(body, path string) error {
	w.doRequest(http.MethodPost, path, body, nil, "")
	return nil
}

func (w *apiWorld) iPostAuthenticatedJSONTo(body, path string) error {
	w.doRequest(http.MethodPost, path, body, map[string]string{
		"Authorization": "Bearer " + w.token,
	}, "")
	return nil
}

func (w *apiWorld) iPostAuthenticatedJSONWithHeader(body, path, headerName, headerVal string) error {
	w.doRequest(http.MethodPost, path, body, map[string]string{
		"Authorization": "Bearer " + w.token,
		headerName:      headerVal,
	}, "")
	return nil
}

func (w *apiWorld) iRestoreTheFirstTrashedItem() error {
	var items []struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(w.lastResp.Body.Bytes(), &items); err != nil {
		return fmt.Errorf("decode trash list: %w (body: %s)", err, w.lastResp.Body.String())
	}
	if len(items) == 0 {
		return fmt.Errorf("expected at least one trashed item")
	}
	payload := fmt.Sprintf(`{"id":%q}`, items[0].ID)
	w.doRequest(http.MethodPost, "/api/fs/trash/restore", payload, map[string]string{
		"Authorization": "Bearer " + w.token,
	}, "")
	return nil
}

func (w *apiWorld) iBootstrapTheChangeFeed() error {
	w.doRequest(http.MethodGet, "/api/fs/changes", "", map[string]string{
		"Authorization": "Bearer " + w.token,
	}, "")
	if w.lastResp.Code == http.StatusOK {
		var res struct {
			Epoch string `json:"epoch"`
			Seq   int64  `json:"seq"`
		}
		if err := json.Unmarshal(w.lastResp.Body.Bytes(), &res); err == nil {
			w.feedEpoch = res.Epoch
			w.feedSeq = res.Seq
		}
	}
	return nil
}

func (w *apiWorld) iFetchChangesSinceBootstrappedCursor() error {
	path := fmt.Sprintf("/api/fs/changes?since=%d&epoch=%s", w.feedSeq, w.feedEpoch)
	w.doRequest(http.MethodGet, path, "", map[string]string{
		"Authorization": "Bearer " + w.token,
	}, "")
	return nil
}

func (w *apiWorld) theResponseStatusShouldBe(code int) error {
	if w.lastResp.Code != code {
		return fmt.Errorf("status = %d, want %d (body: %s)", w.lastResp.Code, code, w.lastResp.Body.String())
	}
	return nil
}

func (w *apiWorld) theResponseJSONShouldContainKey(key string) error {
	var m map[string]any
	if err := json.Unmarshal(w.lastResp.Body.Bytes(), &m); err != nil {
		return fmt.Errorf("response is not JSON object: %w (body: %s)", err, w.lastResp.Body.String())
	}
	if _, ok := m[key]; !ok {
		return fmt.Errorf("JSON missing key %q in %s", key, w.lastResp.Body.String())
	}
	return nil
}

func (w *apiWorld) theResponseShouldSetCookie(name string) error {
	for _, c := range w.lastResp.Result().Cookies() {
		if c.Name == name && c.Value != "" {
			return nil
		}
	}
	return fmt.Errorf("cookie %q not set in response", name)
}

func (w *apiWorld) theResponseBodyShouldEqual(want string) error {
	got := w.lastResp.Body.String()
	if got != want {
		return fmt.Errorf("body = %q, want %q", got, want)
	}
	return nil
}

func (w *apiWorld) theResponseBodyShouldContain(substr string) error {
	got := w.lastResp.Body.String()
	if !strings.Contains(got, substr) {
		return fmt.Errorf("body %q does not contain %q", got, substr)
	}
	return nil
}

func (w *apiWorld) theResponseBodyShouldNotContain(substr string) error {
	got := w.lastResp.Body.String()
	if strings.Contains(got, substr) {
		return fmt.Errorf("body unexpectedly contained %q: %s", substr, got)
	}
	return nil
}

func (w *apiWorld) theResponseBodyShouldNotLeakStorageRoot() error {
	return w.theResponseBodyShouldNotContain(w.rootDir)
}

func (w *apiWorld) theResponseHeaderShouldNotBeEmpty(name string) error {
	if strings.TrimSpace(w.lastResp.Header().Get(name)) == "" {
		return fmt.Errorf("expected non-empty header %q", name)
	}
	return nil
}

func (w *apiWorld) theResponseHeaderShouldBeEmpty(name string) error {
	if got := w.lastResp.Header().Get(name); got != "" {
		return fmt.Errorf("expected empty header %q, got %q", name, got)
	}
	return nil
}

func TestFeatures(t *testing.T) {
	suite := godog.TestSuite{
		Name: "cloudvault-api",
		ScenarioInitializer: func(sc *godog.ScenarioContext) {
			w := &apiWorld{t: t}
			sc.Step(`^a fresh CloudVault server$`, w.aFreshCloudVaultServer)
			sc.Step(`^an authenticated CloudVault session$`, w.anAuthenticatedCloudVaultSession)
			sc.Step(`^a file "([^"]*)" exists with content "([^"]*)"$`, w.aFileExistsWithContent)
			sc.Step(`^I log in with the master password$`, w.iLogInWithTheMasterPassword)
			sc.Step(`^I send a "([^"]*)" request to "([^"]*)"$`, w.iSendRequestTo)
			sc.Step(`^I send a "([^"]*)" request to "([^"]*)" with raw password Bearer auth$`, w.iSendRequestWithRawPasswordBearer)
			sc.Step(`^I send an authenticated "([^"]*)" request to "([^"]*)"$`, w.iSendAuthenticatedRequestTo)
			sc.Step(`^I send an authenticated remote "([^"]*)" request to "([^"]*)" from "([^"]*)"$`, w.iSendAuthenticatedRemoteRequestTo)
			sc.Step(`^I send an authenticated "([^"]*)" request to "([^"]*)" with header "([^"]*)" set to the last ETag$`, w.iSendAuthenticatedRequestWithLastETag)
			sc.Step(`^I POST JSON '([^']*)' to "([^"]*)"$`, w.iPostJSONTo)
			sc.Step(`^I POST authenticated JSON '([^']*)' to "([^"]*)"$`, w.iPostAuthenticatedJSONTo)
			sc.Step(`^I POST authenticated JSON '([^']*)' to "([^"]*)" with header "([^"]*)" set to "([^"]*)"$`, w.iPostAuthenticatedJSONWithHeader)
			sc.Step(`^I restore the first trashed item$`, w.iRestoreTheFirstTrashedItem)
			sc.Step(`^I bootstrap the change feed$`, w.iBootstrapTheChangeFeed)
			sc.Step(`^I fetch changes since the bootstrapped cursor$`, w.iFetchChangesSinceBootstrappedCursor)
			sc.Step(`^the response status should be (\d+)$`, w.theResponseStatusShouldBe)
			sc.Step(`^the response JSON should contain key "([^"]*)"$`, w.theResponseJSONShouldContainKey)
			sc.Step(`^the response should set cookie "([^"]*)"$`, w.theResponseShouldSetCookie)
			sc.Step(`^the response body should equal "([^"]*)"$`, w.theResponseBodyShouldEqual)
			sc.Step(`^the response body should contain "([^"]*)"$`, w.theResponseBodyShouldContain)
			sc.Step(`^the response body should contain '([^']*)'$`, w.theResponseBodyShouldContain)
			sc.Step(`^the response body should not contain "([^"]*)"$`, w.theResponseBodyShouldNotContain)
			sc.Step(`^the response body should not leak the storage root path$`, w.theResponseBodyShouldNotLeakStorageRoot)
			sc.Step(`^the response header "([^"]*)" should not be empty$`, w.theResponseHeaderShouldNotBeEmpty)
			sc.Step(`^the response header "([^"]*)" should be empty$`, w.theResponseHeaderShouldBeEmpty)
		},
		Options: &godog.Options{
			Format:   "pretty",
			Paths:    []string{"features"},
			TestingT: t,
		},
	}

	if suite.Run() != 0 {
		t.Fatal("non-zero status returned, failed to run Gherkin feature tests")
	}
}
