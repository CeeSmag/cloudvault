// Fails the build if the production bundle could reveal anything about the
// server (host paths, internal addresses, tailnet names, secrets, env values
// or source maps) OR exceeds bundle size budgets. Run after `npm run build`.
import { mkdirSync, readdirSync, readFileSync, statSync, writeFileSync } from 'node:fs'
import { join, relative } from 'node:path'
import { fileURLToPath } from 'node:url'
import { gzipSync } from 'node:zlib'

const dist = fileURLToPath(new URL('../../cmd/cloudvault/ui/dist', import.meta.url))
const coverageDir = fileURLToPath(new URL('../../coverage', import.meta.url))

// Size budgets (override via env if legitimately adding heavy client assets)
const MAX_ENTRY_JS_GZIP_KB = Number(process.env.CLOUDVAULT_BUDGET_ENTRY_JS_GZIP_KB || 250)
const MAX_ENTRY_CSS_GZIP_KB = Number(process.env.CLOUDVAULT_BUDGET_ENTRY_CSS_GZIP_KB || 30)
const MAX_TOTAL_CSS_GZIP_KB = Number(process.env.CLOUDVAULT_BUDGET_CSS_GZIP_KB || 80)
const MAX_TOTAL_DIST_MB = Number(process.env.CLOUDVAULT_BUDGET_TOTAL_DIST_MB || 25)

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
  ['server-only identifier', (_, s) => /masterPassword|master_password|session\.key|couldvault-config/.test(s)]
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

let totalRawBytes = 0
let entryCssGzipBytes = 0
let totalCssGzipBytes = 0
let entryJsGzipBytes = 0
let entryJsName = ''

for (const file of files) {
  const rel = relative(dist, file)
  const buf = readFileSync(file)
  totalRawBytes += buf.length

  if (/^assets\/index-[^/]+\.js$/.test(rel)) {
    const gz = gzipSync(buf).length
    if (gz > entryJsGzipBytes) {
      entryJsGzipBytes = gz
      entryJsName = rel
    }
  }
  if (/^assets\/index-[^/]+\.css$/.test(rel)) {
    entryCssGzipBytes += gzipSync(buf).length
  }
  if (rel.endsWith('.css')) {
    totalCssGzipBytes += gzipSync(buf).length
  }

  const text = /\.(js|css|html|json|txt|svg)$/.test(file) ? buf.toString('utf8') : ''
  for (const [name, test] of rules) {
    if (test(file, text)) {
      console.error(`LEAK  ${rel}: ${name}`)
      failures++
    }
  }
}

const entryJsGzipKB = Number((entryJsGzipBytes / 1024).toFixed(1))
const entryCssGzipKB = Number((entryCssGzipBytes / 1024).toFixed(1))
const totalCssGzipKB = Number((totalCssGzipBytes / 1024).toFixed(1))
const totalDistMB = Number((totalRawBytes / (1024 * 1024)).toFixed(2))

if (entryJsGzipKB > MAX_ENTRY_JS_GZIP_KB) {
  console.error(`BUDGET  ${entryJsName}: ${entryJsGzipKB} KB gzip > ${MAX_ENTRY_JS_GZIP_KB} KB budget`)
  failures++
}
if (entryCssGzipKB > MAX_ENTRY_CSS_GZIP_KB) {
  console.error(`BUDGET  entry CSS: ${entryCssGzipKB} KB gzip > ${MAX_ENTRY_CSS_GZIP_KB} KB budget`)
  failures++
}
if (totalCssGzipKB > MAX_TOTAL_CSS_GZIP_KB) {
  console.error(`BUDGET  CSS total: ${totalCssGzipKB} KB gzip > ${MAX_TOTAL_CSS_GZIP_KB} KB budget`)
  failures++
}
if (totalDistMB > MAX_TOTAL_DIST_MB) {
  console.error(`BUDGET  dist total: ${totalDistMB} MB > ${MAX_TOTAL_DIST_MB} MB budget`)
  failures++
}

mkdirSync(coverageDir, { recursive: true })
writeFileSync(
  join(coverageDir, 'bundle-stats.json'),
  JSON.stringify(
    {
      file_count: files.length,
      total_raw_bytes: totalRawBytes,
      total_dist_mb: totalDistMB,
      entry_js_file: entryJsName,
      entry_js_gzip_kb: entryJsGzipKB,
      entry_css_gzip_kb: entryCssGzipKB,
      css_gzip_kb: totalCssGzipKB,
      budgets: {
        entry_js_gzip_kb: MAX_ENTRY_JS_GZIP_KB,
        entry_css_gzip_kb: MAX_ENTRY_CSS_GZIP_KB,
        css_gzip_kb: MAX_TOTAL_CSS_GZIP_KB,
        total_dist_mb: MAX_TOTAL_DIST_MB
      }
    },
    null,
    2
  ) + '\n'
)

if (failures) {
  console.error(`\n${failures} bundle check failure(s).`)
  process.exit(1)
}
console.log(
  `Bundle check passed: ${files.length} files, ${totalDistMB} MB total, entry JS ${entryJsGzipKB} KB gzip, entry CSS ${entryCssGzipKB} KB gzip (total CSS ${totalCssGzipKB} KB gzip).`
)
