// Fails the build if the production bundle could reveal anything about the
// server: host paths, internal addresses, tailnet names, secrets, env values
// or source maps. Run after `npm run build` (CI does).
import { readdirSync, readFileSync, statSync } from 'node:fs'
import { join, relative } from 'node:path'
import { fileURLToPath } from 'node:url'

const dist = fileURLToPath(new URL('../../cmd/cloudvault/ui/dist', import.meta.url))

const rules = [
  ['source map file', (f) => f.endsWith('.map')],
  ['sourceMappingURL comment', (_, s) => /sourceMappingURL=/.test(s)],
  // "/home/web_user" is Emscripten's built-in virtual-filesystem home in the
  // PDF.js image decoders - a fixed constant, not a path on this server.
  ['absolute home/root path', (_, s) => /(?<![\w.])\/(home|Users|root)\/(?!web_user\b)[\w.-]+/.test(s)],
  ['private IPv4 address', (_, s) => /\b(10\.\d{1,3}|192\.168|172\.(1[6-9]|2\d|3[01])|100\.(6[4-9]|[7-9]\d|1[01]\d|12[0-7]))\.\d{1,3}\.\d{1,3}\b/.test(s)],
  ['tailnet hostname', (_, s) => /[\w-]+\.[\w-]+\.ts\.net\b/.test(s)],
  ['Tailscale auth key', (_, s) => /tskey-(auth|api|client)-[A-Za-z0-9]{6,}/.test(s)],
  ['private key', (_, s) => /-----BEGIN [A-Z ]*PRIVATE KEY-----/.test(s)],
  ['process.env reference', (_, s) => /process\.env\.[A-Z_]+/.test(s)],
  ['server-only identifier', (_, s) => /masterPassword|master_password|session\.key|couldvault-config/.test(s)],
]

function walk(dir) {
  return readdirSync(dir).flatMap((n) => {
    const p = join(dir, n)
    return statSync(p).isDirectory() ? walk(p) : [p]
  })
}

let failures = 0
let files
try {
  files = walk(dist)
} catch {
  console.error(`No bundle at ${dist}; run "npm run build" first.`)
  process.exit(1)
}
for (const file of files) {
  const text = /\.(js|css|html|json|txt|svg)$/.test(file) ? readFileSync(file, 'utf8') : ''
  for (const [name, test] of rules) {
    if (test(file, text)) {
      console.error(`LEAK  ${relative(dist, file)}: ${name}`)
      failures++
    }
  }
}
if (failures) {
  console.error(`\n${failures} potential leak(s) in the client bundle.`)
  process.exit(1)
}
console.log(`Bundle check passed: ${files.length} files, no server details, secrets or source maps.`)
