package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestVideoFeatures(t *testing.T) {
	// Point CLOUDVAULT_TEST_VIDEO_DIR at a storage root containing
	// new/sample.mov (and optionally new/sample.mkv) to run these tests.
	videoRoot := os.Getenv("CLOUDVAULT_TEST_VIDEO_DIR")
	if videoRoot == "" {
		t.Skip("CLOUDVAULT_TEST_VIDEO_DIR not set, skipping")
	}
	testFile := filepath.Join(videoRoot, "new", "sample.mov")
	if _, err := os.Stat(testFile); os.IsNotExist(err) {
		t.Skip("Test video file not present, skipping")
	}
	rootDir = videoRoot

	// 1. Test isMP4FastStart detection
	t.Run("FastStartDetection", func(t *testing.T) {
		isFast := isMP4FastStart(testFile)
		if !isFast {
			t.Errorf("Expected sample.mov to be detected as faststart")
		}
	})

	// 2. Test getVideoMetadata probe
	t.Run("VideoMetadataProbe", func(t *testing.T) {
		meta, err := getVideoMetadata(testFile)
		if err != nil {
			t.Fatalf("Failed to probe video: %v", err)
		}
		if meta.Duration <= 0 {
			t.Errorf("Expected duration > 0, got %f", meta.Duration)
		}
		if meta.VideoCodec != "h264" {
			t.Errorf("Expected video codec h264, got %s", meta.VideoCodec)
		}
		if meta.AudioCodec != "aac" {
			t.Errorf("Expected audio codec aac, got %s", meta.AudioCodec)
		}
	})

	// 3. Test Video Info Endpoint
	t.Run("VideoInfoEndpoint", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/fs/video/info?path=/new/sample.mov", nil)
		w := httptest.NewRecorder()
		handleVideoInfo(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("Expected 200 OK, got %d. Body: %s", w.Code, w.Body.String())
		}

		var meta VideoMetadata
		if err := json.NewDecoder(w.Body).Decode(&meta); err != nil {
			t.Fatalf("Failed to parse json: %v", err)
		}
		if meta.Duration <= 0 {
			t.Errorf("Expected positive duration in API response")
		}
	})

	// 4. Test Video Stream Endpoint generates fragmented MP4 bytes
	t.Run("VideoStreamEndpoint", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), 1*time.Second)
		defer cancel()
		req := httptest.NewRequest(http.MethodGet, "/api/fs/video/stream?path=/new/sample.mov&ss=0", nil).WithContext(ctx)
		w := httptest.NewRecorder()
		handleVideoStream(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("Expected 200 OK, got %d", w.Code)
		}
		if ct := w.Header().Get("Content-Type"); ct != "video/mp4" {
			t.Errorf("Expected Content-Type video/mp4, got %s", ct)
		}
		if w.Body.Len() < 1000 {
			t.Errorf("Expected stream to output at least 1000 bytes, got %d", w.Body.Len())
		}
	})

	// 5. Test MKV needs_stream detection
	t.Run("MKVStreamingDetection", func(t *testing.T) {
		mkvFile := filepath.Join(videoRoot, "new", "sample.mkv")
		if _, err := os.Stat(mkvFile); err != nil {
			return
		}
		meta, err := getVideoMetadata(mkvFile)
		if err != nil {
			t.Fatalf("Failed to probe MKV: %v", err)
		}
		if !meta.NeedsStream {
			t.Errorf("Expected MKV to require streaming")
		}
		if meta.Recommended != "stream" {
			t.Errorf("Expected recommended=stream for MKV, got %s", meta.Recommended)
		}
	})

	// 6. Test Video Optimize Status Endpoint
	t.Run("VideoOptimizeStatusExists", func(t *testing.T) {
		webPath := filepath.Join(videoRoot, "new", "sample_web.mp4")
		createdTemp := false
		if _, err := os.Stat(webPath); os.IsNotExist(err) {
			_ = os.WriteFile(webPath, []byte("dummy mp4"), 0644)
			createdTemp = true
		}
		if createdTemp {
			defer os.Remove(webPath)
		}

		req := httptest.NewRequest(http.MethodGet, "/api/fs/video/optimize?path=/new/sample.mov", nil)
		w := httptest.NewRecorder()
		handleVideoOptimizeStatus(w, req)

		if w.Code != http.StatusOK {
			t.Fatalf("Expected 200 OK, got %d", w.Code)
		}

		var res struct {
			Status        string  `json:"status"`
			AlreadyExists bool    `json:"already_exists"`
			Progress      float64 `json:"progress"`
			DestFilename  string  `json:"dest_filename"`
		}
		if err := json.NewDecoder(w.Body).Decode(&res); err != nil {
			t.Fatalf("Failed to parse response: %v", err)
		}

		// Since sample_web.mp4 exists in /new:
		if res.Status != "exists" || !res.AlreadyExists {
			t.Errorf("Expected status=exists and already_exists=true, got status=%s already_exists=%v", res.Status, res.AlreadyExists)
		}
		if res.DestFilename != "sample_web.mp4" {
			t.Errorf("Expected dest_filename sample_web.mp4, got %s", res.DestFilename)
		}
	})

	// 7. Test Video Optimizer Tracker Duplicate Protection and Cancel
	t.Run("OptimizerTrackerDuplicateAndCancel", func(t *testing.T) {
		testKey := "mock/job_test.mkv"
		GlobalOptimizerTracker.RegisterJob(testKey, "/mock/job_test_web.mp4", "job_test_web.mp4", 120.0, nil)

		// Test progress update
		GlobalOptimizerTracker.ProcessProgressLine(testKey, "speed", "2.5x", 120.0)
		GlobalOptimizerTracker.ProcessProgressLine(testKey, "out_time_us", "60000000", 120.0) // 60s out of 120s = 50%

		job := GlobalOptimizerTracker.GetJob(testKey)
		if job == nil {
			t.Fatalf("Expected job to exist in tracker")
		}
		if job.ProgressPct != 50.0 {
			t.Errorf("Expected progress 50%%, got %.1f%%", job.ProgressPct)
		}
		if job.Speed != "2.5x" {
			t.Errorf("Expected speed 2.5x, got %s", job.Speed)
		}

		// Check duplicate POST returns already_active
		body := strings.NewReader(`{"path":"mock/job_test.mkv"}`)
		postReq := httptest.NewRequest(http.MethodPost, "/api/fs/video/optimize", body)
		w := httptest.NewRecorder()
		handleVideoOptimize(w, postReq)

		var postRes struct {
			AlreadyActive bool   `json:"already_active"`
			Status        string `json:"status"`
		}
		_ = json.NewDecoder(w.Body).Decode(&postRes)
		if !postRes.AlreadyActive || postRes.Status != "converting" {
			t.Errorf("Expected already_active duplicate protection, got %+v", postRes)
		}

		// Test cancel
		delReq := httptest.NewRequest(http.MethodDelete, "/api/fs/video/optimize?path=mock/job_test.mkv", nil)
		delW := httptest.NewRecorder()
		handleVideoOptimizeCancel(delW, delReq)

		if delW.Code != http.StatusOK {
			t.Errorf("Expected 200 OK on cancel, got %d", delW.Code)
		}
		jobAfter := GlobalOptimizerTracker.GetJob(testKey)
		if jobAfter.Status != "cancelled" {
			t.Errorf("Expected status cancelled, got %s", jobAfter.Status)
		}
	})
}
