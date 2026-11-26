package junk

import "testing"

func TestFilterAndIsOSJunkName(t *testing.T) {
	t.Parallel()

	var f Filter
	if f.Enabled() {
		t.Fatal("zero-value Filter must start disabled")
	}
	if f.IsOSJunk("Thumbs.db") || f.IsOSJunk(".DS_Store") || f.IsOSJunk("photo.jpg") {
		t.Error("Filter.IsOSJunk returned true while disabled")
	}

	f.SetEnabled(true)
	if !f.Enabled() {
		t.Fatal("Filter.Enabled() = false after SetEnabled(true)")
	}

	junkList := []string{
		"Thumbs.db",
		"thumbs.db",
		"THUMBS.DB",
		"ehthumbs.db",
		"EHTHUMBS.DB",
		".DS_Store",
		".ds_store",
		"$RECYCLE.BIN",
		"$recycle.bin",
		".Spotlight-V100",
		".Trashes",
		".fseventsd",
		"._photo.jpg",
		".~lock.document.odt#",
	}
	for _, name := range junkList {
		if !IsOSJunkName(name) {
			t.Errorf("IsOSJunkName(%q) = false, want true", name)
		}
		if !f.IsOSJunk(name) {
			t.Errorf("Filter.IsOSJunk(%q) = false, want true", name)
		}
	}

	validList := []string{
		"photo.jpg",
		"desktop.ini",
		"~$document.docx",
		"notes.txt",
		"Thumbs.txt",
		".hidden",
	}
	for _, name := range validList {
		if IsOSJunkName(name) {
			t.Errorf("IsOSJunkName(%q) = true, want false", name)
		}
		if f.IsOSJunk(name) {
			t.Errorf("Filter.IsOSJunk(%q) = true, want false", name)
		}
	}

	// Independent Filter instances never interfere with each other.
	var other Filter
	other.SetEnabled(false)
	if !f.IsOSJunk("Thumbs.db") || other.IsOSJunk("Thumbs.db") {
		t.Fatal("Filter instances must be isolated from one another")
	}
}
