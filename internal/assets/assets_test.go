package assets

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestManPageAndDocsCopyMatch(t *testing.T) {
	page := ManPage()
	if !bytes.Contains(page, []byte(".TH CLOUDVAULT 1")) {
		t.Fatalf("man page missing .TH header")
	}
	docsCopy, err := os.ReadFile(filepath.Join("..", "..", "docs", "cloudvault.1"))
	if err != nil {
		t.Fatalf("reading docs/cloudvault.1: %v", err)
	}
	if !bytes.Equal(page, docsCopy) {
		t.Fatal("docs/cloudvault.1 is out of sync with internal/assets/cloudvault.1")
	}
}

func TestIconAndDesktopEntry(t *testing.T) {
	svg := IconSVG()
	if !bytes.Contains(svg, []byte("<svg")) {
		t.Fatal("IconSVG missing <svg tag")
	}
	entry := string(DesktopEntry("/home/user/.local/bin/cloudvault"))
	for _, want := range []string{
		"[Desktop Entry]",
		"Exec=/home/user/.local/bin/cloudvault",
		"Icon=cloudvault",
		"Terminal=true",
	} {
		if !strings.Contains(entry, want) {
			t.Errorf("DesktopEntry missing %q:\n%s", want, entry)
		}
	}
	quoted := string(DesktopEntry("/opt/my dir/cloudvault\n--evil"))
	if strings.Contains(quoted, "\n--evil") {
		t.Fatalf("DesktopEntry did not strip newline injection:\n%s", quoted)
	}
	if !strings.Contains(quoted, `Exec="/opt/my dir/cloudvault--evil"`) {
		t.Fatalf("DesktopEntry did not quote path with spaces:\n%s", quoted)
	}
}

func TestCompletions(t *testing.T) {
	for _, sh := range SupportedShells() {
		script, err := Completion(sh)
		if err != nil || !strings.Contains(script, "cloudvault") {
			t.Fatalf("Completion(%q) failed: %v", sh, err)
		}
	}
	if _, err := Completion("powershell"); err == nil {
		t.Fatal("expected unsupported shell to return an error")
	}
}
