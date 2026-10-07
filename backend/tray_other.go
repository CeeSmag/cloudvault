//go:build !linux

package main

import (
	"fmt"
	"os"
)

func runTray() {
	fmt.Fprintln(os.Stderr, "CloudVault tray disabled: only supported on Linux desktops")
}
