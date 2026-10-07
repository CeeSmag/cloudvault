## What and why

## How it was tested
- [ ] `go vet ./... && go test -race ./...` (backend)
- [ ] `npm run lint && npm run type-check && npm test && npm run build` (frontend)
- [ ] `scripts/smoke-test.sh`

## Checklist
- [ ] No secrets, real hostnames, IPs or personal paths added
- [ ] API responses expose no host paths, OS details or raw errors
- [ ] Docs / CHANGELOG updated where behaviour changed
