package release

import "time"

// SetPatience has a download wait only so long for the next byte.
func SetPatience(d time.Duration) (undo func()) {
	prev := patience
	patience = d
	return func() { patience = prev }
}

// SetKeys has this package know the keys in text, and no others.
func SetKeys(text []byte) (undo func()) {
	prev := keys
	keys = text
	return func() { keys = prev }
}

// What list_test.go has.
var (
	ThrowAwayKey = throwAwayKey
	GoodList     = goodList
	Signed       = signed
)
