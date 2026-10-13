package config

// Version is CloudVault's version, shown in the dashboard and by /api/ping.
// Release builds can set it: go build -ldflags "-X cloudvault/internal/config.Version=1.2.1 -X cloudvault/internal/config.Commit=abc".
var (
	Version = "1.2.1"
	Commit  = ""
)
