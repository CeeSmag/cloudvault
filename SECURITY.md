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
- Logging out ends the session on the server, also after a restart. What is noted for it is a
  SHA-256 fingerprint and when the session expires; nobody can log in with that. If the note cannot be
  written or read, the log says so, and sessions that were ended may count again until they expire, at
  most 7 days after the login. A new password ends every session.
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
- The web app is downloaded over https from the releases of `cloudvault-web`. Its version, size and SHA-256
  fingerprint are written into CloudVault: no other file is installed, whoever offers it.
- A new version is installed only when its list is signed with a key that the running version knows, is
  newer than that, and the program has the fingerprint in the list. Before it replaces anything it has to
  run, and the version before is kept until the new one answers.
- Cross-origin requests are not allowed (no CORS headers are emitted).
