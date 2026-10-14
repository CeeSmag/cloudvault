package junk

import (
	"strings"
	"sync/atomic"
)

var ignoreOSJunk atomic.Bool

// SetIgnoreOSJunk enables or disables filtering of OS metadata junk.
func SetIgnoreOSJunk(v bool) {
	ignoreOSJunk.Store(v)
}

// GetIgnoreOSJunk returns whether OS metadata junk filtering is enabled.
func GetIgnoreOSJunk() bool {
	return ignoreOSJunk.Load()
}

var defaultOSJunkNames = map[string]bool{
	"Thumbs.db":       true,
	"ehthumbs.db":     true,
	".DS_Store":       true,
	"$RECYCLE.BIN":    true,
	".Spotlight-V100": true,
	".Trashes":        true,
	".fseventsd":      true,
}

// IsOSJunk reports whether a file or directory name is considered OS metadata junk.
func IsOSJunk(name string) bool {
	if !GetIgnoreOSJunk() {
		return false
	}
	if defaultOSJunkNames[name] {
		return true
	}
	lower := strings.ToLower(name)
	if lower == "thumbs.db" || lower == "ehthumbs.db" || lower == ".ds_store" || lower == "$recycle.bin" {
		return true
	}
	if strings.HasPrefix(name, "._") {
		return true
	}
	if strings.HasPrefix(name, ".~lock.") {
		return true
	}
	return false
}
