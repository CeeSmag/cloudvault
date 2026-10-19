package main

import "cloudvault/internal/config"

// Version is CloudVault's version, shown in the dashboard and by /api/ping.
// It is never edited by hand: scripts/build.sh derives YYYY.M.D.N from the git
// history and passes it with
// go build -ldflags "-X main.Version=2026.10.19.3 -X main.Commit=abc1234".
// A plain go build, go run or go test reports 0.0.0-dev.
var (
	Version = "0.0.0-dev"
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
