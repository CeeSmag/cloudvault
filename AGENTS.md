# AGENTS.md

This file provides guidance for AI coding agents working in this repository.

> [!IMPORTANT]
> **Mandatory Architecture & Coding Rules**: All AI coding agents **MUST ALWAYS** follow the Go project structure, coding standards, and architecture rules codified in [RULES.md](RULES.md).
> - **Standard Layout**: Application entrypoint in `cmd/cloudvault/`, all private domain logic in `internal/`. Entrypoints remain thin; no business logic in `cmd/`.
> - **No Generic Packages**: Strictly forbidden to create or use generic packages such as `utils`, `helpers`, `common`, `shared`, `misc`, or `base`. Organize strictly by domain (e.g. `internal/storage`, `internal/auth`, `internal/api`).
> - **Proper Error Wrapping**: Always wrap errors with contextual action information using `%w` (`fmt.Errorf("failed to <action>: %w", err)`) to preserve error inspection chains (`errors.Is`, `errors.As`). Never discard errors.
> - **Race Detection & Concurrency**: Always verify with `go test -race ./...`. Never introduce unsynchronized mutable globals.
> - **Test Isolation & Safety**: Never touch host configuration or services (`~/.config/couldvault-config.json`, systemd, Tailscale, ufw). Always isolate via `t.TempDir()`.

See [RULES.md](RULES.md) for complete specifications, and [CLAUDE.md](CLAUDE.md) for architecture, commands, and test safety rules.

## Mandatory Implementation Workflow

- **On every implementation, you need to commit, build, and update bin** (`scripts/build.sh` to update `./cloudvault`).
- **Versions are automatic** (`YYYY.M.D.N`: UTC date + the commit's number that day). Never type or edit a version. Commit first, then run `scripts/build.sh`, so the build carries that commit's version (RULES.md section 7).
- **Work only on `main`**: no branches, no worktrees, no merges, no rewriting pushed history. Never spawn agents with worktree isolation. If a branch exists, do not merge it (RULES.md section 8).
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
