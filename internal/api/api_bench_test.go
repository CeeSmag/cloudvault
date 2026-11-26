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
)

func setupBenchServerWith(b *testing.B) (*api.Server, *storage.Storage, http.Handler, string) {
	b.Helper()
	tempDir := b.TempDir()
	storeDir := filepath.Join(tempDir, "vault")
	trashDir := filepath.Join(tempDir, "trash")
	if err := os.MkdirAll(storeDir, 0755); err != nil {
		b.Fatalf("mkdir vault: %v", err)
	}
	store, err := storage.New(storage.Options{RootDir: storeDir, TrashDir: trashDir})
	if err != nil {
		b.Fatalf("init storage: %v", err)
	}
	b.Cleanup(func() { _ = store.Close() })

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
		b.Fatalf("new server: %v", err)
	}
	return srv, store, srv.Routes(), cfg.MasterPassword
}

func loginBenchToken(b *testing.B, handler http.Handler, password string) string {
	b.Helper()
	body := fmt.Sprintf(`{"password":%q}`, password)
	req := httptest.NewRequest(http.MethodPost, "/api/login", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		b.Fatalf("login failed: %d %s", rec.Code, rec.Body.String())
	}
	var res struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &res); err != nil || res.Token == "" {
		b.Fatalf("extract login token: %v", err)
	}
	return res.Token
}

func BenchmarkAPIPing(b *testing.B) {
	_, _, handler, _ := setupBenchServerWith(b)
	req := httptest.NewRequest(http.MethodGet, "/api/ping", nil)
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			b.Fatalf("ping status = %d", rec.Code)
		}
	}
}

func BenchmarkAPIFSList(b *testing.B) {
	_, store, handler, pass := setupBenchServerWith(b)
	ctx := context.Background()
	for i := range 50 {
		if err := store.CreateFile(ctx, fmt.Sprintf("/file-%02d.txt", i), []byte("benchmark payload")); err != nil {
			b.Fatalf("seed file: %v", err)
		}
	}
	token := loginBenchToken(b, handler, pass)

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		req := httptest.NewRequest(http.MethodGet, "/api/fs/list?path=/", nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			b.Fatalf("list status = %d", rec.Code)
		}
	}
}

func BenchmarkAPIBatchStat(b *testing.B) {
	_, store, handler, pass := setupBenchServerWith(b)
	ctx := context.Background()
	paths := make([]string, 0, 25)
	for i := range 25 {
		p := fmt.Sprintf("/item-%02d.txt", i)
		if err := store.CreateFile(ctx, p, []byte("payload")); err != nil {
			b.Fatalf("seed file: %v", err)
		}
		paths = append(paths, fmt.Sprintf("%q", p))
	}
	token := loginBenchToken(b, handler, pass)
	body := `{"paths":[` + strings.Join(paths, ",") + `]}`

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		req := httptest.NewRequest(http.MethodPost, "/api/fs/stat", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			b.Fatalf("stat status = %d", rec.Code)
		}
	}
}
