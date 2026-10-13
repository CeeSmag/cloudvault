package main

import "cloudvault/internal/config"

// Version is CloudVault's version, shown in the dashboard and by /api/ping.
// Release builds can set it: go build -ldflags "-X main.Version=1.2.1 -X main.Commit=abc".
var (
	Version = "1.2.1"
	Commit  = ""
)

func init() {
	if Version != "" {
		config.Version = Version
	}
	if Commit != "" {
		config.Commit = Commit
	}
}
