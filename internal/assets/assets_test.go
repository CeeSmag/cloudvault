package assets

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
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
	// CloudVault has one logo: that of the icon beside the clock, without its dot.
	tray, err := os.ReadFile("../tray/trayicons/tray-on.svg")
	if svg := regexp.MustCompile(` *<circle.*\n`).ReplaceAll(tray, nil); err != nil || !bytes.Equal(svg, IconSVG()) || bytes.Equal(svg, tray) {
		t.Errorf("the logo is another one than that beside the clock: %v", err)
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
