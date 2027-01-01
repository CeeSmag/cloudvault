# Security Policy

## Reporting a vulnerability
Please report vulnerabilities privately through GitHub's
**Security → Report a vulnerability** (private vulnerability reporting) on this
repository, also for the web app (`cloudvault-web`). Do not open a public issue.
You can expect an acknowledgement within a week.

## Supported versions
Only the latest commit on the default branch is supported.

## Security model
- One master password protects the web app and the API. Sessions are HMAC-SHA256
  signed, `HttpOnly`, `SameSite=Lax` cookies (`Secure` over HTTPS); failed
  logins are rate limited per client.
- Logging out revokes the session on the server, also after a restart. The list of revoked sessions holds
  only a SHA-256 hash and the expiry time of each, which cannot be used to log in. If the list cannot be
  written or read, this is logged, and revoked sessions may be valid again until they expire, at most
  7 days after the login. A new master password revokes all sessions.
- Every `/api/fs/*` and `/files/*` endpoint requires authentication. All file
  paths are resolved inside the storage root; `..`, NUL bytes and symlinks
  that escape the root are rejected.
- `/api/system/*` (diagnostics, logs, debug toggle, Tailscale control) is only
  served to authenticated requests that come directly from the local machine
  (used by the terminal dashboard); proxied or remote requests get `404`.
- Errors returned to clients are generic and carry a request ID; details are
  logged on the server only.
- Responses carry a strict Content-Security-Policy (own scripts only, no JavaScript eval;
  WebAssembly compilation is allowed for the PDF reader's bundled decoders) and related headers; no
  server-identifying headers, directory listings or source maps are served.
- The web app is downloaded over HTTPS from the releases of `cloudvault-web`. Its version, size and SHA-256
  checksum are compiled into CloudVault: no other file is installed, whatever its source.
- An update is installed only if its release manifest is signed with a key that the running version trusts,
  its version is newer, and the SHA-256 checksum of the binary matches the manifest. Before it replaces the
  installed binary it has to run on the host, and the previous version is kept until the new one passes the
  health check.
- Cross-origin requests are not allowed (no CORS headers are emitted).
