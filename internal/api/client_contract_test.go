package api_test

import (
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The /api/ping flags VaultDrive reads. Dropping one breaks the client, so this
// list is separate from pingFeatures: it names what the client depends on.
var clientReadFlags = []string{
	"upload-length", "upload-checksum", "download-digest", "checksum-endpoint",
	"durable-writes", "resume-multipart", "resume-if-match", "upload-session-idle-expiry",
}

func TestPingKeepsTheFlagsTheClientReads(t *testing.T) {
	res := pingResponse(t, newIntegrityClient(t))
	var got []string
	for _, f := range res["features"].([]any) {
		got = append(got, f.(string))
	}
	for _, f := range clientReadFlags {
		if !slices.Contains(got, f) {
			t.Errorf("/api/ping no longer announces %q, which VaultDrive reads", f)
		}
	}
}

// VaultDrive sizes its drive from these fields: used = vault_bytes +
// trash_bytes, free = upload_available_bytes. vault_bytes must leave out the
// trash and the cache, and trash_bytes must count what is in the trash.
func TestStatsFieldsTheDriveSizeIsBuiltFrom(t *testing.T) {
	c := newIntegrityClient(t)
	write := func(rel string, n int) {
		p := filepath.Join(c.root, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, make([]byte, n), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("keep.bin", 1000)
	write("dir/also.bin", 24)
	write("gone.bin", 300)
	write(".cache/thumb.bin", 500) // internal: never counted as the user's files

	rec := c.do(http.MethodPost, "/api/fs/trash", strings.NewReader(`{"path":"/gone.bin"}`),
		map[string]string{"Content-Type": "application/json"})
	expectCode(t, rec, http.StatusOK, "")

	stats := decode(t, c.do(http.MethodGet, "/api/fs/stats", nil, nil))
	if got := stats["vault_bytes"]; got != float64(1024) {
		t.Errorf("vault_bytes = %v, want 1024 (without the trash and the cache)", got)
	}
	if got := stats["trash_bytes"]; got != float64(300) {
		t.Errorf("trash_bytes = %v, want 300", got)
	}
	for _, field := range []string{"upload_available_bytes", "disk_reserve_bytes", "disk_free_bytes", "disk_total_bytes"} {
		if _, ok := stats[field]; !ok {
			t.Errorf("/api/fs/stats lost %q", field)
		}
	}
	// There is no per-file size limit, so nothing may announce one.
	for field := range stats {
		if strings.HasPrefix(field, "max_upload") {
			t.Errorf("/api/fs/stats still has %q", field)
		}
	}
}
