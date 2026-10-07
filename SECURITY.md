# Security Policy

## Reporting a vulnerability
Please report vulnerabilities privately through GitHub's
**Security → Report a vulnerability** (private vulnerability reporting) on this
repository. Do not open a public issue. You can expect an acknowledgement
within a week.

## Supported versions
Only the latest commit on the default branch is supported.

## Security model
- One master password protects the web UI and API. Sessions are HMAC-SHA256
  signed, `HttpOnly`, `SameSite=Lax` cookies (`Secure` over HTTPS); failed
  logins are rate limited per client.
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
- Cross-origin requests are not allowed (no CORS headers are emitted).
