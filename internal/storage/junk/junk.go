// Package junk classifies desktop OS metadata junk files (such as Thumbs.db,
// .DS_Store, AppleDouble ._* files, and LibreOffice lock files) and provides a
// per-instance Filter without package-level mutable state.
package junk

import (
	"strings"
	"sync/atomic"
)

var defaultOSJunkNames = map[string]bool{
	"Thumbs.db":       true,
	"ehthumbs.db":     true,
	".DS_Store":       true,
	"$RECYCLE.BIN":    true,
	".Spotlight-V100": true,
	".Trashes":        true,
	".fseventsd":      true,
}

// IsOSJunkName reports whether name matches a known OS metadata junk filename,
// regardless of whether filtering is enabled.
func IsOSJunkName(name string) bool {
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
	return strings.HasPrefix(name, ".~lock.")
}

// Filter is a concurrency-safe, per-vault toggle for OS metadata junk filtering.
type Filter struct {
	enabled atomic.Bool
}

// SetEnabled turns OS junk filtering on or off for this Filter.
func (f *Filter) SetEnabled(v bool) {
	f.enabled.Store(v)
}

// Enabled reports whether OS junk filtering is currently active.
func (f *Filter) Enabled() bool {
	return f.enabled.Load()
}

// IsOSJunk reports whether name should be filtered out as OS junk.
func (f *Filter) IsOSJunk(name string) bool {
	return f.enabled.Load() && IsOSJunkName(name)
}
