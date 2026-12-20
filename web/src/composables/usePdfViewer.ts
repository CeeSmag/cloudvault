import { ref, computed, onMounted, onBeforeUnmount, nextTick, type Ref } from 'vue'
import type { FileItem } from '../types'
import { useFileStore } from '../stores/files'

type PdfJs = typeof import('pdfjs-dist/legacy/build/pdf.mjs')
type ViewerJs = typeof import('pdfjs-dist/legacy/web/pdf_viewer.mjs')
type Viewer = InstanceType<ViewerJs['PDFViewer']>
type EventBus = InstanceType<ViewerJs['EventBus']>
type LoadingTask = ReturnType<PdfJs['getDocument']>
type PdfDoc = Awaited<LoadingTask['promise']>

const MIN_SCALE = 0.25
const MAX_SCALE = 5

function safeGet(k: string): string | null {
  try {
    return localStorage.getItem(k)
  } catch {
    return null
  }
}

function safeSet(k: string, v: string): void {
  try {
    localStorage.setItem(k, v)
  } catch {
    // storage unavailable (private mode): not remembering is fine
  }
}

function assetUrl(path: string): string {
  // Copied next to the app by the Vite build (see vite.config.ts).
  return new URL(`pdfjs/${path}`, document.baseURI).href
}

/**
 * Manages PDF.js viewer loading, navigation, zoom/pinch, text search, password
 * prompts, and deterministic teardown (document destroy + canvas buffer zeroing).
 */
export function usePdfViewer(
  itemSource: () => FileItem,
  refs: {
    containerEl: Ref<HTMLDivElement | null>
    searchInput: Ref<HTMLInputElement | null>
    passwordInput: Ref<HTMLInputElement | null>
  }
) {
  const fileStore = useFileStore()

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
  let pdfDoc: PdfDoc | null = null
  let destroyed = false

  const storageKey = computed(() => `cloudvault_pdf_page:${itemSource().path}`)
  const isMac = typeof navigator !== 'undefined' && /Mac|iPhone|iPad/.test(navigator.platform)

  const matchLabel = computed(() => {
    if (!query.value) return ''
    if (searchState.value === 'pending' && !matchTotal.value) return 'Searching…'
    if (searchState.value === 'notfound' || matchTotal.value === 0) return 'No matches'
    return `${matchCurrent.value} of ${matchTotal.value}`
  })

  async function open() {
    const [lib, worker] = await Promise.all([
      import('pdfjs-dist/legacy/build/pdf.mjs'),
      import('pdfjs-dist/legacy/build/pdf.worker.min.mjs?url')
    ])
    const g = globalThis as unknown as { pdfjsLib?: PdfJs }
    g.pdfjsLib ??= lib
    const viewerLib = await import('pdfjs-dist/legacy/web/pdf_viewer.mjs')
    if (destroyed || !refs.containerEl.value) return
    pdfjs = lib
    pdfjs.GlobalWorkerOptions.workerSrc = worker.default

    eventBus = new viewerLib.EventBus()
    const linkService = new viewerLib.PDFLinkService({
      eventBus,
      externalLinkTarget: 2,
      externalLinkRel: 'noopener noreferrer nofollow'
    })
    const findController = new viewerLib.PDFFindController({ eventBus, linkService })
    viewer = new viewerLib.PDFViewer({
      container: refs.containerEl.value,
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
    eventBus.on(
      'updatefindmatchescount',
      ({ matchesCount }: { matchesCount: { current: number; total: number } }) => {
        matchCurrent.value = matchesCount.current
        matchTotal.value = matchesCount.total
      }
    )
    eventBus.on(
      'updatefindcontrolstate',
      ({ state, matchesCount }: { state: number; matchesCount: { current: number; total: number } }) => {
        searchState.value = state === 1 ? 'notfound' : state === 3 ? 'pending' : 'found'
        if (matchesCount) {
          matchCurrent.value = matchesCount.current
          matchTotal.value = matchesCount.total
        }
      }
    )

    loadingTask = pdfjs.getDocument({
      url: fileStore.getRawUrl(itemSource().path),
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
      passwordError.value = reason === 2 ? 'That password is not correct. Try again.' : ''
      status.value = 'password'
      void nextTick(() => refs.passwordInput.value?.focus())
    }

    try {
      const doc = await loadingTask.promise
      if (destroyed || !viewer) {
        void doc.cleanup()
        return
      }
      pdfDoc = doc
      pagesCount.value = doc.numPages
      viewer.setDocument(doc)
      linkService.setDocument(doc)
      status.value = 'ready'
    } catch (err) {
      if (destroyed) return
      status.value = 'error'
      const name = (err as { name?: string })?.name
      errorText.value =
        name === 'InvalidPDFException'
          ? 'This file is not a valid PDF or it is damaged.'
          : name === 'MissingPDFException' || name === 'ResponseException'
            ? 'The PDF could not be loaded from the server.'
            : 'This PDF could not be displayed.'
    }
  }

  function submitPassword() {
    if (!password.value || !passwordCallback) return
    status.value = 'loading'
    passwordCallback(password.value)
    password.value = ''
  }

  function goToPage(n: number) {
    if (!viewer || !pagesCount.value) return
    viewer.currentPageNumber = Math.min(Math.max(1, Math.round(n)), pagesCount.value)
  }

  function commitPageInput() {
    const n = Number(pageInput.value)
    if (Number.isFinite(n) && n >= 1) goToPage(n)
    else pageInput.value = String(pageNumber.value)
  }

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
    refs.searchInput.value?.focus()
    refs.searchInput.value?.select()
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
      void openSearch()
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

  function releaseCanvases() {
    const root = refs.containerEl.value
    if (!root) return
    for (const c of Array.from(root.querySelectorAll('canvas'))) {
      c.width = 0
      c.height = 0
    }
  }

  onMounted(() => {
    window.addEventListener('keydown', onKeydown)
    void open()
  })

  onBeforeUnmount(() => {
    destroyed = true
    window.removeEventListener('keydown', onKeydown)
    cancelAnimationFrame(pinchFrame)
    viewer?.setDocument(null as never)
    viewer = null
    eventBus = null
    if (pdfDoc) {
      void pdfDoc.cleanup()
      pdfDoc = null
    }
    if (loadingTask) {
      void loadingTask.destroy()
      loadingTask = null
    }
    releaseCanvases()
  })

  return {
    status,
    loadPercent,
    errorText,
    pageNumber,
    pageInput,
    pagesCount,
    scalePercent,
    fitMode,
    searchOpen,
    query,
    caseSensitive,
    matchCurrent,
    matchTotal,
    matchLabel,
    password,
    passwordError,
    submitPassword,
    goToPage,
    commitPageInput,
    zoom,
    setFit,
    rotate,
    onTouchStart,
    onTouchMove,
    onTouchEnd,
    dispatchFind,
    openSearch,
    closeSearch
  }
}
