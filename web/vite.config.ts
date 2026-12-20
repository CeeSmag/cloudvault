import { defineConfig, type Plugin } from 'vite'
import vue from '@vitejs/plugin-vue'
import { fileURLToPath, URL } from 'node:url'
import { cpSync, createReadStream, existsSync, statSync } from 'node:fs'
import { join, normalize, resolve, sep } from 'node:path'

// PDF.js loads these at runtime (character maps for CJK text, standard
// fonts, WebAssembly image decoders for scanned PDFs, ICC colour profiles).
// They are served from /pdfjs/* next to the app; nothing comes from a CDN.
const PDFJS_DIR = fileURLToPath(new URL('./node_modules/pdfjs-dist', import.meta.url))
const PDFJS_ASSETS = ['cmaps', 'standard_fonts', 'wasm', 'iccs']

function pdfjsAssets(): Plugin {
  let outDir = ''
  return {
    name: 'cloudvault-pdfjs-assets',
    configResolved(cfg) {
      outDir = resolve(cfg.root, cfg.build.outDir)
    },
    configureServer(server) {
      server.middlewares.use('/pdfjs', (req, res, next) => {
        let decoded: string
        try {
          decoded = decodeURIComponent((req.url || '').split('?')[0])
        } catch {
          return next()
        }
        const rel = normalize(decoded).replace(/^([/\\])+/, '')
        const top = rel.split(/[/\\]/)[0]
        const file = join(PDFJS_DIR, rel)
        if (!PDFJS_ASSETS.includes(top) || !file.startsWith(PDFJS_DIR + sep) || !existsSync(file) || !statSync(file).isFile()) return next()
        if (file.endsWith('.wasm')) res.setHeader('Content-Type', 'application/wasm')
        createReadStream(file).pipe(res)
      })
    },
    closeBundle() {
      for (const dir of PDFJS_ASSETS) {
        cpSync(join(PDFJS_DIR, dir), join(outDir, 'pdfjs', dir), { recursive: true })
      }
    }
  }
}

export default defineConfig({
  plugins: [vue(), pdfjsAssets()],
  base: './',
  // Only variables with this prefix may ever reach the browser bundle.
  envPrefix: 'VITE_PUBLIC_',
  resolve: {
    alias: {
      '@': fileURLToPath(new URL('./src', import.meta.url))
    }
  },
  server: {
    port: 5173,
    proxy: {
      '/api': {
        target: 'http://127.0.0.1:8080',
        changeOrigin: true
      },
      '/files': {
        target: 'http://127.0.0.1:8080',
        changeOrigin: true
      }
    }
  },
  build: {
    outDir: '../cmd/cloudvault/ui/dist',
    emptyOutDir: true,
    // Never ship source maps: they would expose the original sources.
    sourcemap: false,
    // PDF.js chunks are large but only load when a PDF is opened.
    chunkSizeWarningLimit: 1500
  }
})
