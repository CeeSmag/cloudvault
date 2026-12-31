package media

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestSecurity_FFmpegArgsRestrictProtocolWhitelist(t *testing.T) {
	streamArgs := BuildStreamArgs("/tmp/v.mkv", "0", "720p", "libx264")
	if !hasProtocolWhitelistFile(streamArgs) {
		t.Fatalf("BuildStreamArgs missing -protocol_whitelist file: %v", streamArgs)
	}
	if !slices.Contains(streamArgs, "file:/tmp/v.mkv") {
		t.Fatalf("BuildStreamArgs missing file: prefix: %v", streamArgs)
	}

	hlsArgs := buildHLSFFmpegArgs("/tmp/v.mkv", "/tmp/c", "720p", CPUDevice(), 0, 0, 80)
	if !hasProtocolWhitelistFile(hlsArgs) {
		t.Fatalf("buildHLSFFmpegArgs missing -protocol_whitelist file: %v", hlsArgs)
	}
}

func hasProtocolWhitelistFile(args []string) bool {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == "-protocol_whitelist" && args[i+1] == "file" {
			return true
		}
	}
	return false
}

func TestSecurity_IsMP4FastStartBoundedAtoms(t *testing.T) {
	p := filepath.Join(t.TempDir(), "bomb.mp4")
	// 10,000 tiny 8-byte "free" atoms: must terminate well before scanning all.
	buf := make([]byte, 8*10000)
	for i := 0; i < 10000; i++ {
		binary.BigEndian.PutUint32(buf[i*8:i*8+4], 8)
		copy(buf[i*8+4:i*8+8], "free")
	}
	if err := os.WriteFile(p, buf, 0o600); err != nil {
		t.Fatal(err)
	}
	if IsMP4FastStart(p) {
		t.Fatal("bomb.mp4 without moov should not report fast start")
	}
}
