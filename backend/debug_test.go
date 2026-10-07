package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDebugSubsystem(t *testing.T) {
	t.Run("RingBufferBasicAndWrapAround", func(t *testing.T) {
		rb := NewRingBuffer(5)
		if rb.Count() != 0 {
			t.Fatalf("expected initial count 0, got %d", rb.Count())
		}

		// Add 3 items
		for i := 1; i <= 3; i++ {
			rb.Add(LogEntry{
				Level:    LevelInfo,
				Category: "TEST",
				Message:  fmt.Sprintf("msg %d", i),
			})
		}
		if rb.Count() != 3 {
			t.Fatalf("expected count 3, got %d", rb.Count())
		}

		entries := rb.GetEntries(10, LevelDebug, "")
		if len(entries) != 3 {
			t.Fatalf("expected 3 entries, got %d", len(entries))
		}
		// Most recent first
		if entries[0].Message != "msg 3" {
			t.Fatalf("expected newest 'msg 3', got %s", entries[0].Message)
		}

		// Add 4 more items to force wrap-around in capacity 5
		for i := 4; i <= 7; i++ {
			rb.Add(LogEntry{
				Level:    LevelInfo,
				Category: "TEST",
				Message:  fmt.Sprintf("msg %d", i),
			})
		}
		if rb.Count() != 5 {
			t.Fatalf("expected capped count 5, got %d", rb.Count())
		}

		entries = rb.GetEntries(10, LevelDebug, "")
		if len(entries) != 5 {
			t.Fatalf("expected 5 entries, got %d", len(entries))
		}
		if entries[0].Message != "msg 7" {
			t.Fatalf("expected newest 'msg 7', got %s", entries[0].Message)
		}
		if entries[4].Message != "msg 3" {
			t.Fatalf("expected oldest preserved 'msg 3', got %s", entries[4].Message)
		}
	})

	t.Run("RingBufferFiltering", func(t *testing.T) {
		rb := NewRingBuffer(10)
		rb.Add(LogEntry{Level: LevelDebug, Category: "HTTP", Message: "debug req"})
		rb.Add(LogEntry{Level: LevelInfo, Category: "FS", Message: "file created"})
		rb.Add(LogEntry{Level: LevelWarn, Category: "FS", Message: "file overwrite warning"})
		rb.Add(LogEntry{Level: LevelError, Category: "VIDEO", Message: "transcode failed"})

		// Filter by category
		fsEntries := rb.GetEntries(10, LevelDebug, "FS")
		if len(fsEntries) != 2 {
			t.Fatalf("expected 2 FS entries, got %d", len(fsEntries))
		}

		// Filter by min level WARN
		warnOrAbove := rb.GetEntries(10, LevelWarn, "")
		if len(warnOrAbove) != 2 {
			t.Fatalf("expected 2 WARN/ERROR entries, got %d", len(warnOrAbove))
		}

		// GetErrors convenience method
		errors := rb.GetErrors(10)
		if len(errors) != 2 {
			t.Fatalf("expected 2 errors/warnings, got %d", len(errors))
		}
		if errors[0].Level != LevelError {
			t.Fatalf("expected first error to be LevelError, got %s", errors[0].Level)
		}

		// Clear buffer
		rb.Clear()
		if rb.Count() != 0 {
			t.Fatalf("expected 0 after clear, got %d", rb.Count())
		}
	})

	t.Run("DoctorHealthCheck", func(t *testing.T) {
		tempDir := t.TempDir()
		cfg := &Config{
			StorageDir:     tempDir,
			TrashDir:       filepath.Join(tempDir, ".trash"),
			ListenAddr:     "127.0.0.1:58432",
			MasterPassword: "testpassword",
			MaxUploadMB:    100,
			TrashTTLDays:   7,
		}

		report := RunCloudVaultDoctor(cfg)
		if len(report.Checks) < 5 {
			t.Fatalf("expected at least 5 doctor checks, got %d", len(report.Checks))
		}

		// Storage check must be PASS
		var storageFound bool
		for _, c := range report.Checks {
			if c.Name == "Root Storage Directory" {
				storageFound = true
				if c.Status != "PASS" {
					t.Fatalf("expected Root Storage Directory to be PASS, got %s (err: %s)", c.Status, c.Error)
				}
			}
		}
		if !storageFound {
			t.Fatal("Root Storage Directory check not found in doctor report")
		}

		if report.Metrics["goroutines"] == nil || report.Metrics["goroutines"].(int) <= 0 {
			t.Fatal("expected positive goroutines metric")
		}
	})

	t.Run("DiagnosticReportGeneration", func(t *testing.T) {
		tempDir := t.TempDir()
		cfg := &Config{
			StorageDir:     tempDir,
			TrashDir:       filepath.Join(tempDir, ".trash"),
			ListenAddr:     "127.0.0.1:58433",
			MasterPassword: "secretpassword",
		}

		reportText := GenerateDiagnosticReport(cfg)
		if !strings.Contains(reportText, "CLOUDVAULT SYSTEM DIAGNOSTIC REPORT") {
			t.Fatal("report missing main title")
		}
		if !strings.Contains(reportText, "AUTOMATED SYSTEM HEALTH CHECKS:") {
			t.Fatal("report missing checks section")
		}
		if !strings.Contains(reportText, "RUNTIME & HARDWARE METRICS:") {
			t.Fatal("report missing metrics section")
		}
	})

	t.Run("ActiveStreamTracking", func(t *testing.T) {
		tracker := &StreamTracker{
			streams: make(map[string]*ActiveStreamInfo),
		}

		cleanup := tracker.RegisterStream("stream-1", "movie.mp4", "192.168.1.50", "720p")
		streams := tracker.GetActiveStreams()
		if len(streams) != 1 {
			t.Fatalf("expected 1 active stream, got %d", len(streams))
		}
		if streams[0].Path != "movie.mp4" || streams[0].Quality != "720p" {
			t.Fatalf("unexpected stream info: %+v", streams[0])
		}

		cleanup()
		streams = tracker.GetActiveStreams()
		if len(streams) != 0 {
			t.Fatalf("expected 0 active streams after cleanup, got %d", len(streams))
		}
	})

	t.Run("HTTPLoggingMiddlewareAndPanicRecovery", func(t *testing.T) {
		GlobalLogBuffer.Clear()

		mux := http.NewServeMux()
		mux.HandleFunc("/ok", func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte("ok response"))
		})
		mux.HandleFunc("/panic-route", func(w http.ResponseWriter, r *http.Request) {
			panic("simulated critical crash")
		})

		handler := debugLoggingMiddleware(recoverMiddleware(mux))

		// Test normal request
		reqOK := httptest.NewRequest(http.MethodGet, "/ok", nil)
		recOK := httptest.NewRecorder()
		handler.ServeHTTP(recOK, reqOK)

		if recOK.Code != http.StatusOK {
			t.Fatalf("expected status 200, got %d", recOK.Code)
		}

		// Test panic recovery
		reqPanic := httptest.NewRequest(http.MethodGet, "/panic-route", nil)
		recPanic := httptest.NewRecorder()
		handler.ServeHTTP(recPanic, reqPanic)

		if recPanic.Code != http.StatusInternalServerError {
			t.Fatalf("expected status 500 on panic, got %d", recPanic.Code)
		}
		if !strings.Contains(recPanic.Body.String(), "request_id") || strings.Contains(recPanic.Body.String(), "simulated") {
			t.Fatalf("expected panic JSON response, got %s", recPanic.Body.String())
		}

		// Verify panic was logged as ERROR in GlobalLogBuffer
		errors := GlobalLogBuffer.GetErrors(10)
		var panicLogged bool
		for _, e := range errors {
			if e.Category == "PANIC" && strings.Contains(e.Details, "simulated critical crash") {
				panicLogged = true
				break
			}
		}
		if !panicLogged {
			t.Fatal("expected PANIC log entry in GlobalLogBuffer")
		}
	})

	t.Run("DebugAPIEndpoints", func(t *testing.T) {
		GlobalLogBuffer.Clear()
		GlobalLogBuffer.Add(LogEntry{
			Level:    LevelInfo,
			Category: "HTTP",
			Message:  "api test log",
		})

		// GET /api/system/logs
		reqLogs := httptest.NewRequest(http.MethodGet, "/api/system/logs?limit=10", nil)
		recLogs := httptest.NewRecorder()
		handleSystemLogs(recLogs, reqLogs)

		if recLogs.Code != http.StatusOK {
			t.Fatalf("expected 200 from /api/system/logs, got %d", recLogs.Code)
		}
		var logResp struct {
			Total int        `json:"total"`
			Logs  []LogEntry `json:"logs"`
		}
		if err := json.NewDecoder(recLogs.Body).Decode(&logResp); err != nil {
			t.Fatalf("failed to decode logs JSON: %v", err)
		}
		if logResp.Total != 1 || len(logResp.Logs) != 1 {
			t.Fatalf("expected 1 log, got total=%d", logResp.Total)
		}

		// POST /api/system/debug (toggle verbose)
		SetVerboseDebug(false)
		payload := bytes.NewBufferString(`{"verbose": true}`)
		reqToggle := httptest.NewRequest(http.MethodPost, "/api/system/debug", payload)
		recToggle := httptest.NewRecorder()
		handleSystemDebug(recToggle, reqToggle)

		if recToggle.Code != http.StatusOK {
			t.Fatalf("expected 200 from /api/system/debug toggle, got %d", recToggle.Code)
		}
		if !IsVerboseDebug() {
			t.Fatal("expected verbose debug to be true after toggle")
		}

		// POST /api/system/logs/clear
		reqClear := httptest.NewRequest(http.MethodPost, "/api/system/logs/clear", nil)
		recClear := httptest.NewRecorder()
		handleSystemLogsClear(recClear, reqClear)

		if recClear.Code != http.StatusOK {
			t.Fatalf("expected 200 from clear, got %d", recClear.Code)
		}
		if GlobalLogBuffer.Count() != 0 {
			t.Fatalf("expected 0 logs after clear, got %d", GlobalLogBuffer.Count())
		}
	})

	t.Run("FetchDaemonDiagnosticsAndLiveStreams", func(t *testing.T) {
		// 1. Simulate active daemon with in-flight stream
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/system/debug" {
				rep := DoctorReport{
					OverallStatus: "HEALTHY",
					ActiveStreams: []ActiveStreamInfo{
						{
							ID:        "stream-test-1",
							Path:      "/new/movie.mkv",
							Quality:   "original",
							ClientIP:  "192.0.2.5:54321",
							StartTime: time.Now().Add(-10 * time.Minute),
							Duration:  "10m00s",
						},
					},
					RecentErrors: []LogEntry{
						{
							ID:       1,
							Level:    LevelWarn,
							Category: "FS",
							Message:  "Simulated warning",
						},
					},
					Metrics: map[string]interface{}{
						"goroutines":       18,
						"heap_alloc_mb":    4.5,
						"log_buffer_count": 42,
					},
					VerboseDebug: true,
				}
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(rep)
				return
			}
			http.NotFound(w, r)
		}))
		defer ts.Close()

		cfg := &Config{
			ListenAddr: strings.TrimPrefix(ts.URL, "http://"),
		}

		rep, err := FetchDaemonDiagnostics(cfg)
		if err != nil {
			t.Fatalf("FetchDaemonDiagnostics failed: %v", err)
		}
		if len(rep.ActiveStreams) != 1 {
			t.Fatalf("expected 1 active stream, got %d", len(rep.ActiveStreams))
		}
		if rep.ActiveStreams[0].Path != "/new/movie.mkv" || rep.ActiveStreams[0].Quality != "original" {
			t.Fatalf("unexpected stream info: %+v", rep.ActiveStreams[0])
		}
		if len(rep.RecentErrors) != 1 || rep.RecentErrors[0].Category != "FS" {
			t.Fatalf("unexpected error info: %+v", rep.RecentErrors)
		}

		// 2. Test GetDiagnosticsReport with live daemon
		liveRep := GetDiagnosticsReport(cfg)
		if len(liveRep.ActiveStreams) != 1 {
			t.Fatalf("expected GetDiagnosticsReport to return daemon active stream, got %d", len(liveRep.ActiveStreams))
		}

		// 3. Test fallback when daemon is unreachable
		offlineCfg := &Config{
			ListenAddr: "127.0.0.1:59998",
			StorageDir: t.TempDir(),
			TrashDir:   filepath.Join(t.TempDir(), ".trash"),
		}
		fallbackRep := GetDiagnosticsReport(offlineCfg)
		if fallbackRep == nil || fallbackRep.OverallStatus == "" {
			t.Fatal("expected non-nil fallback report when daemon is offline")
		}
	})

	t.Run("HealthSummaryAPI", func(t *testing.T) {
		tempDir := t.TempDir()
		cfg := &Config{
			ListenAddr:     "127.0.0.1:8080",
			StorageDir:     tempDir,
			TrashDir:       filepath.Join(tempDir, ".trash"),
			MasterPassword: "testpassword",
		}

		summary := GetHealthSummary(cfg)
		if !summary.CloudVault.Online {
			t.Errorf("expected CloudVault.Online to be true")
		}
		if summary.CloudVault.PID <= 0 {
			t.Errorf("expected valid PID, got %d", summary.CloudVault.PID)
		}
		if summary.Health.ChecksTotal <= 0 {
			t.Errorf("expected checks > 0, got %d", summary.Health.ChecksTotal)
		}

		// Test HTTP endpoint GET /api/system/health
		req := httptest.NewRequest(http.MethodGet, "/api/system/health", nil)
		rec := httptest.NewRecorder()
		handleSystemHealth(rec, req)

		if rec.Code != http.StatusOK {
			t.Fatalf("expected 200 OK from /api/system/health, got %d", rec.Code)
		}

		var parsed HealthSummary
		if err := json.NewDecoder(rec.Body).Decode(&parsed); err != nil {
			t.Fatalf("failed to decode health summary response: %v", err)
		}

		if parsed.CloudVault.ListenAddr == "" {
			t.Errorf("expected non-empty ListenAddr")
		}
	})
}

func TestRuntimeConfigReflectsRunningServer(t *testing.T) {
	oldRoot, oldTrash, oldAddr := rootDir, trashDirPath, listenAddr
	t.Cleanup(func() { rootDir, trashDirPath, listenAddr = oldRoot, oldTrash, oldAddr })
	rootDir, trashDirPath, listenAddr = "/srv/vault-under-test", "/srv/vault-under-test/.trash", "127.0.0.1:9999"
	cfg := runtimeConfig()
	if cfg.StorageDir != rootDir || cfg.TrashDir != trashDirPath || cfg.ListenAddr != listenAddr {
		t.Fatalf("runtimeConfig must describe the live server, got %+v", cfg)
	}
}
