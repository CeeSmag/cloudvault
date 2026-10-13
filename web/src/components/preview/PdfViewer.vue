<script setup lang="ts">
/**
 * In-app PDF reader built on PDF.js (Mozilla). Mobile browsers cannot show
 * multi-page PDFs in an <iframe> (iOS renders only page 1, Android offers a
 * download), so pages are rendered here instead: continuous scrolling, page
 * navigation, search with highlights, zoom (buttons, fit modes, pinch),
 * rotation, selectable text, links, password-protected files, and the last
 * page read is remembered per file.
 */
import { ref, computed, onMounted, onBeforeUnmount, nextTick } from 'vue'
import 'pdfjs-dist/legacy/web/pdf_viewer.css'
import { api } from '../../api/client'
import type { FileItem } from '../../types'
import {
  X,
  Download,
  Search,
  ChevronUp,
  ChevronDown,
  ChevronLeft,
  ChevronRight,
  ZoomIn,
  ZoomOut,
  RotateCw,
  Maximize2,
  Columns2,
  Loader2,
  AlertTriangle,
  Lock
} from 'lucide-vue-next'

type PdfJs = typeof import('pdfjs-dist/legacy/build/pdf.mjs')
type ViewerJs = typeof import('pdfjs-dist/legacy/web/pdf_viewer.mjs')
type Viewer = InstanceType<ViewerJs['PDFViewer']>
type EventBus = InstanceType<ViewerJs['EventBus']>
type LoadingTask = ReturnType<PdfJs['getDocument']>

const props = defineProps<{ item: FileItem }>()
const emit = defineEmits<{ (e: 'close'): void }>()

const containerEl = ref<HTMLDivElement | null>(null)
const searchInput = ref<HTMLInputElement | null>(null)
const passwordInput = ref<HTMLInputElement | null>(null)

const status = ref<'loading' | 'ready' | 'password' | 'error'>('loading')
const loadPercent = ref(0)
const errorText = ref('')
const pageNumber = ref(1)
const pageInput = ref('1')
const pagesCount = ref(0)
const scalePercent = ref(100)
const fitMode = ref<'page-width' | 'page-fit' | null>('page-width')

const searchOpen = ref(false)
const query = ref('')
const caseSensitive = ref(false)
const matchCurrent = ref(0)
const matchTotal = ref(0)
const searchState = ref<'idle' | 'pending' | 'notfound' | 'found'>('idle')

const password = ref('')
const passwordError = ref('')
let passwordCallback: ((pw: string) => void) | null = null

let pdfjs: PdfJs | null = null
let viewer: Viewer | null = null
let eventBus: EventBus | null = null
let loadingTask: LoadingTask | null = null
let destroyed = false

const storageKey = computed(() => `cloudvault_pdf_page:${props.item.path}`)
const isMac = typeof navigator !== 'undefined' && /Mac|iPhone|iPad/.test(navigator.platform)

function assetUrl(path: string) {
  // Copied next to the app by the Vite build (see vite.config.ts).
  return new URL(`pdfjs/${path}`, document.baseURI).href
}

async function open() {
  // The viewer module reads the core library from globalThis.pdfjsLib when it
  // is evaluated, so the core must be loaded (and exposed) first.
  const [lib, worker] = await Promise.all([
    import('pdfjs-dist/legacy/build/pdf.mjs'),
    import('pdfjs-dist/legacy/build/pdf.worker.min.mjs?url')
  ])
  const g = globalThis as unknown as { pdfjsLib?: PdfJs }
  g.pdfjsLib ??= lib
  const viewerLib = await import('pdfjs-dist/legacy/web/pdf_viewer.mjs')
  if (destroyed || !containerEl.value) return
  pdfjs = lib
  pdfjs.GlobalWorkerOptions.workerSrc = worker.default

  eventBus = new viewerLib.EventBus()
  const linkService = new viewerLib.PDFLinkService({ eventBus, externalLinkTarget: 2 /* _blank */, externalLinkRel: 'noopener noreferrer nofollow' })
  const findController = new viewerLib.PDFFindController({ eventBus, linkService })
  viewer = new viewerLib.PDFViewer({
    container: containerEl.value,
    eventBus,
    linkService,
    findController,
    removePageBorders: false,
    textLayerMode: 1
  })
  linkService.setViewer(viewer)

  eventBus.on('pagesinit', () => {
    if (!viewer) return
    viewer.currentScaleValue = 'page-width'
    const saved = Number(safeGet(storageKey.value))
    if (saved > 1 && saved <= viewer.pagesCount) viewer.currentPageNumber = saved
  })
  eventBus.on('pagechanging', ({ pageNumber: n }: { pageNumber: number }) => {
    pageNumber.value = n
    pageInput.value = String(n)
    safeSet(storageKey.value, String(n))
  })
  eventBus.on('scalechanging', ({ scale, presetValue }: { scale: number; presetValue?: string }) => {
    scalePercent.value = Math.round(scale * 100)
    fitMode.value = presetValue === 'page-width' || presetValue === 'page-fit' ? presetValue : null
  })
  eventBus.on('updatefindmatchescount', ({ matchesCount }: { matchesCount: { current: number; total: number } }) => {
    matchCurrent.value = matchesCount.current
    matchTotal.value = matchesCount.total
  })
  eventBus.on('updatefindcontrolstate', ({ state, matchesCount }: { state: number; matchesCount: { current: number; total: number } }) => {
    // FindState: 0 FOUND, 1 NOT_FOUND, 2 WRAPPED, 3 PENDING
    searchState.value = state === 1 ? 'notfound' : state === 3 ? 'pending' : 'found'
    if (matchesCount) {
      matchCurrent.value = matchesCount.current
      matchTotal.value = matchesCount.total
    }
  })

  loadingTask = pdfjs.getDocument({
    url: api.getRawUrl(props.item.path),
    cMapUrl: assetUrl('cmaps/'),
    cMapPacked: true,
    standardFontDataUrl: assetUrl('standard_fonts/'),
    wasmUrl: assetUrl('wasm/'),
    iccUrl: assetUrl('iccs/'),
    enableXfa: false,
    isOffscreenCanvasSupported: true
  })
  loadingTask.onProgress = ({ loaded, total }: { loaded: number; total: number }) => {
    if (total) loadPercent.value = Math.min(100, Math.round((loaded / total) * 100))
  }
  loadingTask.onPassword = (cb: (pw: string) => void, reason: number) => {
    passwordCallback = cb
    passwordError.value = reason === 2 /* INCORRECT_PASSWORD */ ? 'That password is not correct. Try again.' : ''
    status.value = 'password'
    nextTick(() => passwordInput.value?.focus())
  }

  try {
    const doc = await loadingTask.promise
    if (destroyed || !viewer) return
    pagesCount.value = doc.numPages
    viewer.setDocument(doc)
    linkService.setDocument(doc)
    status.value = 'ready'
  } catch (err) {
    if (destroyed) return
    status.value = 'error'
    const name = (err as { name?: string })?.name
    errorText.value = name === 'InvalidPDFException'
      ? 'This file is not a valid PDF or it is damaged.'
      : name === 'MissingPDFException' || name === 'ResponseException'
        ? 'The PDF could not be loaded from the server.'
        : 'This PDF could not be displayed.'
  }
}

function safeGet(k: string) {
  try {
    return localStorage.getItem(k)
  } catch {
    return null
  }
}
function safeSet(k: string, v: string) {
  try {
    localStorage.setItem(k, v)
  } catch {
    // storage unavailable (private mode): not remembering is fine
  }
}

function submitPassword() {
  if (!password.value || !passwordCallback) return
  status.value = 'loading'
  passwordCallback(password.value)
  password.value = ''
}

// --- Navigation ----------------------------------------------------------
function goToPage(n: number) {
  if (!viewer || !pagesCount.value) return
  viewer.currentPageNumber = Math.min(Math.max(1, Math.round(n)), pagesCount.value)
}
function commitPageInput() {
  const n = Number(pageInput.value)
  if (Number.isFinite(n) && n >= 1) goToPage(n)
  else pageInput.value = String(pageNumber.value)
}

// --- Zoom ----------------------------------------------------------------
const MIN_SCALE = 0.25
const MAX_SCALE = 5
function setScale(s: number) {
  if (viewer) viewer.currentScale = Math.min(MAX_SCALE, Math.max(MIN_SCALE, s))
}
function zoom(step: 1 | -1) {
  if (!viewer) return
  setScale(viewer.currentScale * (step > 0 ? 1.2 : 1 / 1.2))
}
function setFit(mode: 'page-width' | 'page-fit') {
  if (viewer) viewer.currentScaleValue = mode
}
function rotate() {
  if (viewer) viewer.pagesRotation = (viewer.pagesRotation + 90) % 360
}

// Two-finger pinch zoom on touch screens.
let pinchStartDist = 0
let pinchStartScale = 1
let pinchFrame = 0
function touchDist(e: TouchEvent) {
  const [a, b] = [e.touches[0], e.touches[1]]
  return Math.hypot(a.clientX - b.clientX, a.clientY - b.clientY)
}
function onTouchStart(e: TouchEvent) {
  if (e.touches.length === 2 && viewer) {
    pinchStartDist = touchDist(e)
    pinchStartScale = viewer.currentScale
  }
}
function onTouchMove(e: TouchEvent) {
  if (e.touches.length !== 2 || !pinchStartDist) return
  e.preventDefault()
  const ratio = touchDist(e) / pinchStartDist
  cancelAnimationFrame(pinchFrame)
  pinchFrame = requestAnimationFrame(() => setScale(pinchStartScale * ratio))
}
function onTouchEnd(e: TouchEvent) {
  if (e.touches.length < 2) pinchStartDist = 0
}

// --- Search --------------------------------------------------------------
function dispatchFind(type: '' | 'again' | 'casesensitivitychange', findPrevious = false) {
  if (!eventBus) return
  if (!query.value) {
    matchCurrent.value = 0
    matchTotal.value = 0
    searchState.value = 'idle'
    eventBus.dispatch('findbarclose', { source: null })
    return
  }
  eventBus.dispatch('find', {
    source: null,
    type,
    query: query.value,
    caseSensitive: caseSensitive.value,
    entireWord: false,
    highlightAll: true,
    findPrevious,
    matchDiacritics: false
  })
}
async function openSearch() {
  searchOpen.value = true
  await nextTick()
  searchInput.value?.focus()
  searchInput.value?.select()
}
function closeSearch() {
  searchOpen.value = false
  query.value = ''
  dispatchFind('')
}

function onKeydown(e: KeyboardEvent) {
  const mod = isMac ? e.metaKey : e.ctrlKey
  if (mod && e.key.toLowerCase() === 'f') {
    e.preventDefault()
    openSearch()
    return
  }
  const t = e.target as HTMLElement | null
  if (t && (t.tagName === 'INPUT' || t.tagName === 'TEXTAREA')) return
  if (mod && (e.key === '=' || e.key === '+')) {
    e.preventDefault()
    zoom(1)
  } else if (mod && e.key === '-') {
    e.preventDefault()
    zoom(-1)
  }
}

onMounted(() => {
  window.addEventListener('keydown', onKeydown)
  open()
})

onBeforeUnmount(() => {
  destroyed = true
  window.removeEventListener('keydown', onKeydown)
  cancelAnimationFrame(pinchFrame)
  viewer?.setDocument(null as never)
  void loadingTask?.destroy()
})

const matchLabel = computed(() => {
  if (!query.value) return ''
  if (searchState.value === 'pending' && !matchTotal.value) return 'Searching…'
  if (searchState.value === 'notfound' || matchTotal.value === 0) return 'No matches'
  return `${matchCurrent.value} of ${matchTotal.value}`
})
</script>

<template>
  <div class="fixed inset-0 z-50 flex flex-col bg-vault-950 select-none">
    <!-- Top bar -->
    <header class="shrink-0 border-b border-vault-800 bg-vault-900/95 pt-[env(safe-area-inset-top)]">
      <div class="h-14 px-2 sm:px-4 flex items-center gap-1 sm:gap-2">
        <h2 class="flex-1 min-w-0 text-sm font-semibold text-white truncate px-2" :title="item.name">{{ item.name }}</h2>
        <button type="button" class="pdf-btn" :aria-pressed="searchOpen" aria-label="Search in document" title="Search (Ctrl+F)" @click="searchOpen ? closeSearch() : openSearch()">
          <Search :size="19" aria-hidden="true" />
        </button>
        <a :href="api.getRawUrl(item.path)" :download="item.name" class="pdf-btn" aria-label="Download PDF" title="Download">
          <Download :size="19" aria-hidden="true" />
        </a>
        <button type="button" class="pdf-btn" aria-label="Close PDF" title="Close (Esc)" @click="emit('close')">
          <X :size="21" aria-hidden="true" />
        </button>
      </div>

      <!-- Search bar -->
      <div v-if="searchOpen" class="px-2 sm:px-4 pb-2 flex items-center gap-1.5" role="search">
        <input
          ref="searchInput"
          v-model="query"
          type="search"
          enterkeyhint="search"
          aria-label="Search text in this PDF"
          placeholder="Search in document"
          class="flex-1 min-w-0 h-11 sm:h-9 bg-vault-950 border border-vault-700 rounded-xl px-3 text-base sm:text-sm text-slate-100 placeholder-slate-500 focus:outline-hidden focus:border-primary-500"
          @input="dispatchFind('')"
          @keydown.enter.prevent="dispatchFind('again', $event.shiftKey)"
          @keydown.esc.stop.prevent="closeSearch"
        />
        <span class="text-xs text-slate-400 w-20 text-center shrink-0" aria-live="polite">{{ matchLabel }}</span>
        <button type="button" class="pdf-btn" aria-label="Previous match" :disabled="!matchTotal" @click="dispatchFind('again', true)">
          <ChevronUp :size="19" aria-hidden="true" />
        </button>
        <button type="button" class="pdf-btn" aria-label="Next match" :disabled="!matchTotal" @click="dispatchFind('again')">
          <ChevronDown :size="19" aria-hidden="true" />
        </button>
        <button
          type="button"
          class="pdf-btn text-xs font-semibold"
          :class="caseSensitive ? 'bg-primary-600! text-white!' : ''"
          :aria-pressed="caseSensitive"
          aria-label="Match case"
          title="Match case"
          @click="caseSensitive = !caseSensitive; dispatchFind('casesensitivitychange')"
        >Aa</button>
      </div>
    </header>

    <!-- Pages -->
    <div class="relative flex-1 min-h-0">
      <div
        ref="containerEl"
        class="pdf-scroll absolute inset-0 overflow-auto select-text"
        tabindex="0"
        aria-label="PDF pages"
        @touchstart.passive="onTouchStart"
        @touchmove="onTouchMove"
        @touchend.passive="onTouchEnd"
      >
        <div class="pdfViewer"></div>
      </div>

      <!-- Loading -->
      <div v-if="status === 'loading'" class="absolute inset-0 flex flex-col items-center justify-center gap-3 text-slate-300" role="status">
        <Loader2 :size="28" class="animate-spin text-primary-400" aria-hidden="true" />
        <p class="text-sm">Opening PDF… <span v-if="loadPercent">{{ loadPercent }}%</span></p>
      </div>

      <!-- Password -->
      <form v-if="status === 'password'" class="absolute inset-0 flex items-center justify-center p-4" @submit.prevent="submitPassword">
        <div class="w-full max-w-sm bg-vault-900 border border-vault-700 rounded-2xl p-6 space-y-4">
          <div class="flex items-center gap-2.5 text-slate-100 font-semibold">
            <Lock :size="20" class="text-primary-400" aria-hidden="true" /> This PDF is password protected
          </div>
          <label for="pdf-password" class="block text-sm text-slate-300">Password</label>
          <input
            id="pdf-password"
            ref="passwordInput"
            v-model="password"
            type="password"
            autocomplete="off"
            :aria-invalid="!!passwordError"
            class="w-full h-11 bg-vault-950 border border-vault-700 rounded-xl px-3 text-base text-slate-100 focus:outline-hidden focus:border-primary-500"
          />
          <p v-if="passwordError" role="alert" class="text-sm text-rose-400">{{ passwordError }}</p>
          <button type="submit" :disabled="!password" class="w-full min-h-11 rounded-xl bg-primary-600 hover:bg-primary-500 text-white font-medium disabled:opacity-60">Open</button>
        </div>
      </form>

      <!-- Error -->
      <div v-if="status === 'error'" class="absolute inset-0 flex flex-col items-center justify-center gap-3 p-6 text-center" role="alert">
        <AlertTriangle :size="28" class="text-rose-400" aria-hidden="true" />
        <p class="text-sm text-slate-200">{{ errorText }}</p>
        <a :href="api.getRawUrl(item.path)" :download="item.name" class="min-h-11 inline-flex items-center gap-2 px-4 rounded-xl bg-primary-600 hover:bg-primary-500 text-white text-sm font-medium">
          <Download :size="16" aria-hidden="true" /> Download instead
        </a>
      </div>
    </div>

    <!-- Bottom toolbar: pages + zoom (thumb-reachable on phones) -->
    <footer
      v-if="status === 'ready'"
      class="shrink-0 border-t border-vault-800 bg-vault-900/95 px-2 sm:px-4 py-1.5 pb-[max(0.375rem,env(safe-area-inset-bottom))] flex items-center justify-between gap-1 sm:gap-3"
    >
      <div class="flex items-center gap-1">
        <button type="button" class="pdf-btn" aria-label="Previous page" :disabled="pageNumber <= 1" @click="goToPage(pageNumber - 1)">
          <ChevronLeft :size="20" aria-hidden="true" />
        </button>
        <form class="flex items-center gap-1.5 text-sm text-slate-300" @submit.prevent="commitPageInput">
          <input
            v-model="pageInput"
            inputmode="numeric"
            aria-label="Page number"
            class="w-11 h-10 sm:h-8 text-center bg-vault-950 border border-vault-700 rounded-lg text-slate-100 focus:outline-hidden focus:border-primary-500"
            @blur="commitPageInput"
            @focus="($event.target as HTMLInputElement).select()"
          />
          <span class="whitespace-nowrap">/ {{ pagesCount }}</span>
        </form>
        <button type="button" class="pdf-btn" aria-label="Next page" :disabled="pageNumber >= pagesCount" @click="goToPage(pageNumber + 1)">
          <ChevronRight :size="20" aria-hidden="true" />
        </button>
      </div>

      <div class="flex items-center gap-0.5 sm:gap-1">
        <button type="button" class="pdf-btn" aria-label="Zoom out" @click="zoom(-1)"><ZoomOut :size="19" aria-hidden="true" /></button>
        <span class="hidden sm:inline text-xs text-slate-400 w-11 text-center" aria-live="polite">{{ scalePercent }}%</span>
        <button type="button" class="pdf-btn" aria-label="Zoom in" @click="zoom(1)"><ZoomIn :size="19" aria-hidden="true" /></button>
        <button
          type="button"
          class="pdf-btn"
          :aria-label="fitMode === 'page-width' ? 'Fit whole page' : 'Fit to width'"
          :title="fitMode === 'page-width' ? 'Fit whole page' : 'Fit width'"
          @click="setFit(fitMode === 'page-width' ? 'page-fit' : 'page-width')"
        >
          <Maximize2 v-if="fitMode === 'page-width'" :size="18" aria-hidden="true" />
          <Columns2 v-else :size="19" aria-hidden="true" />
        </button>
        <button type="button" class="pdf-btn" aria-label="Rotate pages" title="Rotate" @click="rotate">
          <RotateCw :size="18" aria-hidden="true" />
        </button>
      </div>
    </footer>
  </div>
</template>

<style scoped>
.pdf-btn {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  min-width: 2.5rem;
  height: 2.75rem;
  border-radius: 0.75rem;
  color: var(--color-slate-300);
  transition: background-color 0.15s, color 0.15s;
}
.pdf-btn:hover:not(:disabled) {
  background: var(--color-vault-800);
  color: #fff;
}
.pdf-btn:disabled {
  opacity: 0.4;
}
@media (min-width: 640px) {
  .pdf-btn {
    min-width: 2.25rem;
    height: 2.25rem;
  }
}
/* PDF.js page chrome on the dark theme */
.pdf-scroll :deep(.pdfViewer) {
  padding: 0.75rem 0 1.5rem;
}
.pdf-scroll :deep(.pdfViewer .page) {
  margin: 0 auto 0.75rem;
  border: 0;
  box-shadow: 0 4px 24px rgb(0 0 0 / 0.45);
}
.pdf-scroll {
  touch-action: pan-x pan-y;
}
</style>
