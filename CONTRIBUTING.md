# Contributing to CloudVault

## Layout
| Path | What lives there |
|---|---|
| `cmd/cloudvault/` | Main application entrypoint and embedded UI distribution assets |
| `internal/` | Domain packages: api, auth, config, diag, storage, system, tailscale, tray, tui, webdav |
| `web/` | Vue 3 + TypeScript + Vite + Tailwind single-page app |
| `scripts/` | `build.sh`, `version.sh`, `smoke-test.sh`, `status.sh` |
| `docs/` | Architecture and client API documentation (`client-api.md`, `design-tokens.md`) |

## Setup
- Go (version in `go.mod`) and Node.js 20+.
- `cd web && npm ci`

## Everyday commands
```bash
scripts/build.sh                                   # UI + binary -> ./cloudvault
go vet ./... && go test -race ./...
(cd web && npm run lint && npm run type-check && npm test && npm run build)
scripts/smoke-test.sh                              # end-to-end against ./cloudvault
```
Run the app against a throwaway home directory while developing so your real
configuration and Tailscale identity are never touched:
```bash
HOME=$(mktemp -d) ./cloudvault --no-install --password test-password --addr 127.0.0.1:8080
```

## Rules
- **Architecture & Coding Standards**: Follow [RULES.md](RULES.md) for Go standard layout (`cmd/` and `internal/`), domain-driven organization (no generic `utils`), `%w` error wrapping, and concurrency standards.
- On every implementation, you need to commit, build, and update bin (`scripts/build.sh` to update `./cloudvault`).
- Commit directly on `main`. There are no feature branches, no merges and no force-pushes ([RULES.md](RULES.md) section 8); keep history a straight line.
- Versions are `YYYY.M.D.N` (UTC date and the commit's number that day) and are derived from git by `scripts/version.sh`; never edit one. Commit first, then build, so the binary carries that commit's version ([RULES.md](RULES.md) section 7).
- Never commit secrets, real hostnames, IP addresses or personal paths. Use
  placeholders such as `192.0.2.x`, `example.ts.net` and `test-password`.
- The browser must never learn anything about the host: no absolute paths,
  OS details or raw error messages in API responses (see `SECURITY.md`).
- Keep commits small, one concern each, with a descriptive message.
- Add or update tests with every behaviour change; CI must stay green.
