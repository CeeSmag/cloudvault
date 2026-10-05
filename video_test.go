package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
)

func TestVideoFeatures(t *testing.T) {
	rootDir = "/home/user/cloudvault"
	testFile := "/home/user/cloudvault/new/sample.mov"
	if _, err := os.Stat(testFile); os.IsNotExist(err) {
		t.Skip("Test video file not present, skipping")
	}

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
		req := httptest.NewRequest(http.MethodGet, "/api/fs/video/stream?path=/new/sample.mov&ss=0", nil)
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
		mkvFile := "/home/user/cloudvault/new/sample.mkv"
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
}
