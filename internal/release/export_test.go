package release

import "time"

// SetPatience has a download wait only so long for the next byte.
func SetPatience(d time.Duration) (undo func()) {
	prev := patience
	patience = d
	return func() { patience = prev }
}
