package main

import (
	"context"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"cloudvault/internal/api"
	"cloudvault/internal/auth"
	"cloudvault/internal/config"
	"cloudvault/internal/storage"
)

func shortSockDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "cvsock-*")
	if err != nil {
		t.Fatalf("MkdirTemp: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

func TestListenControlSocketPermissionsAndRoundTrip(t *testing.T) {
	sockPath := filepath.Join(shortSockDir(t), "cv", "c.sock")

	ln, cleanup, err := listenControlSocket(sockPath)
	if err != nil {
		t.Fatalf("listenControlSocket: %v", err)
	}
	defer cleanup()

	info, err := os.Lstat(sockPath)
	if err != nil {
		t.Fatalf("Lstat: %v", err)
	}
	if info.Mode()&os.ModeSocket == 0 {
		t.Fatalf("mode = %v, want socket", info.Mode())
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("perm = %o, want 0600", perm)
	}

	dirInfo, err := os.Stat(filepath.Dir(sockPath))
	if err != nil {
		t.Fatalf("Stat parent: %v", err)
	}
	if perm := dirInfo.Mode().Perm(); perm != 0o700 {
		t.Fatalf("parent dir perm = %o, want 0700", perm)
	}

	// Attempting to bind the same live socket must fail cleanly.
	if _, _, err := listenControlSocket(sockPath); err == nil {
		t.Fatal("expected error binding active control socket, got nil")
	}

	dir := t.TempDir()
	st, err := storage.New(storage.Options{
		RootDir:  filepath.Join(dir, "vault"),
		TrashDir: filepath.Join(dir, "trash"),
	})
	if err != nil {
		t.Fatalf("storage.New: %v", err)
	}
	authMgr := auth.NewManager()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "cfg"))
	if err := authMgr.Init(); err != nil {
		t.Fatalf("authMgr.Init: %v", err)
	}
	cfg := config.DefaultConfig()
	cfg.StorageDir = filepath.Join(dir, "vault")
	cfg.MasterPassword = "secret-password-123"

	apiSrv, err := api.NewServer(api.ServerOptions{
		Storage:     st,
		AuthManager: authMgr,
		Config:      cfg,
	})
	if err != nil {
		t.Fatalf("NewServer: %v", err)
	}

	httpSrv := &http.Server{
		Handler:           apiSrv.ControlRoutes(),
		ReadHeaderTimeout: 5 * time.Second,
		ConnContext: func(ctx context.Context, _ net.Conn) context.Context {
			return api.WithVerifiedLocalPeer(ctx)
		},
	}
	go func() { _ = httpSrv.Serve(ln) }()
	defer func() { _ = httpSrv.Close() }()

	client := &http.Client{
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				var d net.Dialer
				return d.DialContext(ctx, "unix", sockPath)
			},
		},
	}

	// 1. /api/ping succeeds without auth.
	resp, err := client.Get("http://cloudvault.local/api/ping")
	if err != nil {
		t.Fatalf("GET /api/ping: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/ping status = %d, want 200", resp.StatusCode)
	}

	// 2. /api/system/settings MUST still require HMAC Bearer auth (defense-in-depth).
	resp, err = client.Get("http://cloudvault.local/api/system/settings")
	if err != nil {
		t.Fatalf("GET /api/system/settings unauth: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated /api/system/settings status = %d, want 401", resp.StatusCode)
	}

	// 3. /api/system/settings with valid HMAC Bearer token succeeds over Unix socket.
	tok, _ := authMgr.CreateSessionToken(time.Minute, cfg.MasterPassword)
	if tok == "" {
		t.Fatal("CreateSessionToken returned empty token")
	}
	req, _ := http.NewRequest(http.MethodGet, "http://cloudvault.local/api/system/settings", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err = client.Do(req)
	if err != nil {
		t.Fatalf("GET /api/system/settings auth: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "webapp_enabled") {
		t.Fatalf("authenticated /api/system/settings = %d %s", resp.StatusCode, string(body))
	}

	// 4. Non-control endpoints (like /api/fs/list) are NOT mounted on the control socket.
	req, _ = http.NewRequest(http.MethodGet, "http://cloudvault.local/api/fs/list", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err = client.Do(req)
	if err != nil {
		t.Fatalf("GET /api/fs/list: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("/api/fs/list on control socket status = %d, want 404", resp.StatusCode)
	}

	cleanup()
	if _, err := os.Lstat(sockPath); !os.IsNotExist(err) {
		t.Fatalf("expected socket to be removed by cleanup, got err=%v", err)
	}
}

func TestPrepareControlSocketRefusesRegularFileAndCleansStale(t *testing.T) {
	dir := shortSockDir(t)

	// Regular file must NOT be unlinked.
	regFile := filepath.Join(dir, "not-a-socket")
	if err := os.WriteFile(regFile, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := listenControlSocket(regFile); err == nil {
		t.Fatal("expected error when path is a regular file")
	}
	if _, err := os.Stat(regFile); err != nil {
		t.Fatalf("regular file should still exist: %v", err)
	}

	// Stale unconnected socket must be cleaned up and rebound.
	staleSock := filepath.Join(dir, "stale.sock")
	rawLn, err := net.Listen("unix", staleSock)
	if err != nil {
		t.Fatal(err)
	}
	// Close underlying fd without unlinking by detaching or re-creating stale node via unlink=false:
	if ul, ok := rawLn.(*net.UnixListener); ok {
		ul.SetUnlinkOnClose(false)
	}
	_ = rawLn.Close()

	ln, cleanup, err := listenControlSocket(staleSock)
	if err != nil {
		t.Fatalf("listenControlSocket on stale socket failed: %v", err)
	}
	cleanup()
	_ = ln.Close()
}
