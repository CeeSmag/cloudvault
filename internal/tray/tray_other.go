//go:build !linux

package tray

import (
	"fmt"
	"os"
)

type Callbacks struct {
	CheckStatus func() (bool, error)
	LaunchDash  func()
	LaunchWeb   func()
}

func Run(cb Callbacks) {
	fmt.Fprintln(os.Stderr, "CloudVault tray disabled: only supported on Linux desktops")
}
