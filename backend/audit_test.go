package main

import (
	"archive/zip"
	"bytes"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFixes(t *testing.T) {
	tempDir, err := os.MkdirTemp("", "cv-audit-test-*")
	if err != nil {
		t.Fatalf("Failed to create tempDir: %v", err)
	}
	defer os.RemoveAll(tempDir)

	rootDir = tempDir
	trashDirPath = filepath.Join(tempDir, ".trash")
	masterPassword = "secret-password"
	initAuth()

	// 1. Test Copy Folder into Subfolder Protection
	t.Run("PreventInfiniteCopyLoop", func(t *testing.T) {
		src := filepath.Join(tempDir, "docs")
		_ = os.MkdirAll(src, 0755)
		_ = os.WriteFile(filepath.Join(src, "file.txt"), []byte("hello"), 0644)

		dest := filepath.Join(src, "backup")
		err := handleCopyInternal(src, dest)
		if err == nil {
			t.Fatalf("Expected error when copying folder into subfolder, but got nil")
		}
		if !strings.Contains(err.Error(), "cannot copy a folder into itself") {
			t.Fatalf("Unexpected error message: %v", err)
		}
	})

	// 2. Test SafePath Sibling Folder Collision
	t.Run("SafePathBoundaryCheck", func(t *testing.T) {
		// safePath with ".." should be rejected
		_, err := safePath("../outside")
		if err == nil {
			t.Fatalf("Expected traversal error, got nil")
		}
	})

	// 3. Test File Content Reader 5MB Size Cap
	t.Run("FileContentSizeLimit", func(t *testing.T) {
		largeFile := filepath.Join(tempDir, "large.bin")
		// Create 6MB file
		f, _ := os.Create(largeFile)
		_ = f.Truncate(6 * 1024 * 1024)
		_ = f.Close()

		req := httptest.NewRequest(http.MethodGet, "/api/fs/content?path=/large.bin", nil)
		w := httptest.NewRecorder()
		handleFileContent(w, req)
		if w.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("Expected 413 Payload Too Large for 6MB file, got %d", w.Code)
		}
	})

	// 4. Test Decompression Bomb Protection
	t.Run("ThumbnailBombProtection", func(t *testing.T) {
		bombPath := filepath.Join(tempDir, "bomb.png")
		f, _ := os.Create(bombPath)
		// 9000x9000 config
		img := image.NewRGBA(image.Rect(0, 0, 9000, 9000))
		img.Set(0, 0, color.RGBA{255, 0, 0, 255})
		_ = png.Encode(f, img)
		_ = f.Close()

		req := httptest.NewRequest(http.MethodGet, "/api/fs/thumbnail?path=/bomb.png", nil)
		w := httptest.NewRecorder()
		handleThumbnail(w, req)
		// Should fall back to serving raw file safely (200 OK without OOM)
		if w.Code != http.StatusOK {
			t.Fatalf("Expected 200 OK fallback, got %d", w.Code)
		}
	})

	// 5. Test Atomic Config File Write and Permissions
	t.Run("ConfigAtomicPermissions", func(t *testing.T) {
		target := configFilePath()
		origBytes, origErr := os.ReadFile(target)
		if origErr == nil {
			defer func() {
				_ = os.WriteFile(target, origBytes, 0600)
			}()
		}

		cfg := defaultConfig()
		cfg.MasterPassword = "test-atomic-password"
		err := saveConfig(cfg)
		if err != nil {
			t.Fatalf("Failed to save config: %v", err)
		}
		fi, err := os.Stat(target)
		if err != nil {
			t.Fatalf("Failed to stat config file: %v", err)
		}
		// Must be 0600 on unix
		perm := fi.Mode().Perm()
		if perm != 0600 {
			t.Fatalf("Expected config file permission 0600, got %04o", perm)
		}
	})

	// 6. Test Login Rate Limiting
	t.Run("LoginRateLimiting", func(t *testing.T) {
		// 10 failed attempts should be allowed, 11th should return 429
		for i := 0; i < 10; i++ {
			reqBody := `{"password":"wrong"}`
			req := httptest.NewRequest(http.MethodPost, "/api/login", bytes.NewBufferString(reqBody))
			req.RemoteAddr = "192.0.2.1:12345"
			w := httptest.NewRecorder()
			handleLogin(w, req)
			if w.Code != http.StatusUnauthorized {
				t.Fatalf("Expected 401 on attempt %d, got %d", i+1, w.Code)
			}
		}

		reqBody := `{"password":"wrong"}`
		req := httptest.NewRequest(http.MethodPost, "/api/login", bytes.NewBufferString(reqBody))
		req.RemoteAddr = "192.0.2.1:12345"
		w := httptest.NewRecorder()
		handleLogin(w, req)
		if w.Code != http.StatusTooManyRequests {
			t.Fatalf("Expected 429 Too Many Requests on 11th attempt, got %d", w.Code)
		}
	})

	// 7. Test Streaming Zip Download
	t.Run("StreamingZipDownload", func(t *testing.T) {
		docsDir := filepath.Join(tempDir, "zip_test")
		_ = os.MkdirAll(docsDir, 0755)
		_ = os.WriteFile(filepath.Join(docsDir, "a.txt"), []byte("file A content"), 0644)
		_ = os.WriteFile(filepath.Join(docsDir, "b.txt"), []byte("file B content"), 0644)

		req := httptest.NewRequest(http.MethodGet, "/api/fs/download?paths=/zip_test", nil)
		w := httptest.NewRecorder()
		handleDownloadArchive(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("Expected 200 OK for zip download, got %d", w.Code)
		}
		if ct := w.Header().Get("Content-Type"); ct != "application/zip" {
			t.Fatalf("Expected Content-Type application/zip, got %s", ct)
		}

		zipReader, err := zip.NewReader(bytes.NewReader(w.Body.Bytes()), int64(w.Body.Len()))
		if err != nil {
			t.Fatalf("Failed to parse response as zip archive: %v", err)
		}

		foundA, foundB := false, false
		for _, f := range zipReader.File {
			if strings.HasSuffix(f.Name, "a.txt") {
				foundA = true
			}
			if strings.HasSuffix(f.Name, "b.txt") {
				foundB = true
			}
		}
		if !foundA || !foundB {
			t.Fatalf("Expected archive to contain a.txt and b.txt, found files: %v", zipReader.File)
		}
	})

	// 8. Test Conflict Filename Resolution
	t.Run("ConflictFilenameResolution", func(t *testing.T) {
		cDir := filepath.Join(tempDir, "conflict_test")
		_ = os.MkdirAll(cDir, 0755)
		_ = os.WriteFile(filepath.Join(cDir, "photo.jpg"), []byte("1"), 0644)

		// Test overwrite
		target, _, ok := resolveConflictFilename(cDir, "photo.jpg", "overwrite")
		if !ok || target != filepath.Join(cDir, "photo.jpg") {
			t.Fatalf("Expected overwrite to return same path, got %s", target)
		}

		// Test skip
		_, _, ok = resolveConflictFilename(cDir, "photo.jpg", "skip")
		if ok {
			t.Fatalf("Expected skip to return false, got true")
		}

		// Test rename
		_, finalName, ok := resolveConflictFilename(cDir, "photo.jpg", "rename")
		if !ok || finalName != "photo (1).jpg" {
			t.Fatalf("Expected rename to produce 'photo (1).jpg', got %s", finalName)
		}
	})

	// 9. Test Birthtime and Created At Attribute
	t.Run("BirthtimeAndCreatedAttr", func(t *testing.T) {
		bDir := filepath.Join(tempDir, "birth_test")
		_ = os.MkdirAll(bDir, 0755)
		fPath := filepath.Join(bDir, "test.txt")
		_ = os.WriteFile(fPath, []byte("content"), 0644)

		targetTimestamp := int64(1750000000000)
		setFileCreatedAttr(fPath, targetTimestamp)

		fi, err := getFileInfo(fPath, "/birth_test/test.txt")
		if err != nil {
			t.Fatalf("getFileInfo failed: %v", err)
		}

		if fi.CreatedAt != targetTimestamp {
			t.Fatalf("Expected CreatedAt %d, got %d", targetTimestamp, fi.CreatedAt)
		}
	})

	// 10. Test Symlink Escape Sandbox Detection
	t.Run("SymlinkEscapeSandboxDetection", func(t *testing.T) {
		outsideDir, err := os.MkdirTemp("", "outside-sandbox-*")
		if err != nil {
			t.Fatal(err)
		}
		defer os.RemoveAll(outsideDir)

		symlinkPath := filepath.Join(tempDir, "sneaky_link")
		_ = os.Symlink(outsideDir, symlinkPath)

		_, err = safePath("sneaky_link")
		if err == nil {
			t.Fatal("expected symlink pointing outside rootDir to be rejected by safePath, but got nil")
		}
		if !strings.Contains(err.Error(), "escapes root directory") {
			t.Fatalf("unexpected error message: %v", err)
		}
	})

	// 11. Test Null Byte Traversal Rejection
	t.Run("NullByteInjectionRejection", func(t *testing.T) {
		_, err := safePath("docs\x00/secret.txt")
		if err == nil {
			t.Fatal("expected null byte in path to be rejected, but got nil")
		}
	})

	// 12. Test Security Headers & OS Obfuscation
	t.Run("SecurityHeadersAndOSObfuscation", func(t *testing.T) {
		dummyHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
		})
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("GET", "/", nil)

		securityHeadersMiddleware(dummyHandler).ServeHTTP(rec, req)

		if rec.Header().Get("Server") != "" || rec.Header().Get("X-Powered-By") != "" {
			t.Errorf("server-identifying headers must not be sent, got Server=%q", rec.Header().Get("Server"))
		}
		for _, h := range []string{"Content-Security-Policy", "X-Frame-Options", "Referrer-Policy", "Permissions-Policy"} {
			if rec.Header().Get(h) == "" {
				t.Errorf("missing security header %s", h)
			}
		}
		if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("expected X-Content-Type-Options: nosniff, got: %q", rec.Header().Get("X-Content-Type-Options"))
		}
	})

	// 13. Test Sanitized Health Endpoint (Zero OS Disclosure)
	t.Run("SanitizedHealthEndpointZeroOSLeakage", func(t *testing.T) {
		cfg := defaultConfig()
		cfg.StorageDir = "/home/secretuser/private_vault"
		summary := GetHealthSummary(cfg)

		sanitized := sanitizeHealthSummaryForClient(summary)

		// StorageDir MUST be virtualized to "/"
		if sanitized.CloudVault.StorageDir != "/" {
			t.Errorf("expected virtualized StorageDir '/', got: %q", sanitized.CloudVault.StorageDir)
		}
		// PID MUST be 0
		if sanitized.CloudVault.PID != 0 {
			t.Errorf("expected PID 0, got: %d", sanitized.CloudVault.PID)
		}
		// ListenAddr MUST be populated network address
		if sanitized.CloudVault.ListenAddr == "" {
			t.Errorf("expected populated network ListenAddr")
		}
		// Errors.Recent MUST be nil
		if sanitized.Errors.Recent != nil {
			t.Errorf("expected nil Errors.Recent, got %v", sanitized.Errors.Recent)
		}

		// Verify no check details contain /home/
		for _, c := range sanitized.Health.Checks {
			if strings.Contains(c.Details, "/home/") || strings.Contains(c.Details, "secretuser") {
				t.Errorf("leak detected in check %q details: %s", c.Name, c.Details)
			}
		}
	})
}
