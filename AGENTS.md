# AGENTS.md

This file provides guidance for AI coding agents working in this repository.

See [CLAUDE.md](file:///path/to/cloudvault/CLAUDE.md) for architecture, commands, and test safety rules.

## Mandatory Implementation Workflow

- **On every implementation, you need to commit, build, and update bin** (`scripts/build.sh` to update `./cloudvault`).
- Keep commits focused and provide descriptive commit messages.
- Always verify changes before committing:
  - Backend: `gofmt -l .`, `go vet ./...`, `go test -race ./...`
  - Web UI: `(cd web && npm run lint && npm run type-check && npm test && npm run build && npm run check:bundle)`
  - Build: `scripts/build.sh` (or `scripts/build.sh --backend` when only backend files changed) to ensure `./cloudvault` is rebuilt and up to date.

## Conventions & Safety Rules

- **Never commit real hostnames, IPs, emails, or personal paths**: Use placeholders such as `192.0.2.x`, `example.ts.net`, `user@example.com`, and `test-password`.
- **Test Safety**: Tests and checks must never touch the real system (`~/.config/couldvault-config.json`, Tailscale state dir `cloudvault-tsnet`, running systemd service, sudo, systemctl, ufw, `/etc`, `/usr/local/bin`, or the tray).
- **Service Copy**: The background service runs from `~/.local/lib/cloudvault/cloudvault`. If updating the live service, copy the new build there and restart `cloudvault.service`.
- **Documentation**: Update `CHANGELOG.md` and `README.md` when user-visible behaviour changes.
