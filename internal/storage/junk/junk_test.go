package junk

import (
	"testing"
)

func TestIsOSJunk(t *testing.T) {
	defer SetIgnoreOSJunk(false)

	// When disabled, nothing is junk
	SetIgnoreOSJunk(false)
	if IsOSJunk("Thumbs.db") || IsOSJunk(".DS_Store") || IsOSJunk("photo.jpg") {
		t.Errorf("IsOSJunk returned true while disabled")
	}

	// When enabled, junk files are recognized
	SetIgnoreOSJunk(true)
	junkList := []string{
		"Thumbs.db",
		"thumbs.db",
		"THUMBS.DB",
		"ehthumbs.db",
		".DS_Store",
		".ds_store",
		"$RECYCLE.BIN",
		".Spotlight-V100",
		".Trashes",
		".fseventsd",
		"._photo.jpg",
		".~lock.document.odt#",
	}

	for _, name := range junkList {
		if !IsOSJunk(name) {
			t.Errorf("IsOSJunk(%q) = false, want true", name)
		}
	}

	validList := []string{
		"photo.jpg",
		"desktop.ini",
		"~$document.docx",
		"notes.txt",
		"Thumbs.txt",
	}

	for _, name := range validList {
		if IsOSJunk(name) {
			t.Errorf("IsOSJunk(%q) = true, want false", name)
		}
	}
}
