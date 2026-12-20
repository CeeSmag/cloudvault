import { ref, computed, watch, onMounted, onBeforeUnmount, type Ref } from 'vue'

export interface VirtualWindowOptions {
  /** Minimum item count before windowing activates (below this, renders all rows). */
  threshold?: number
  /** Estimated height of one row in pixels. */
  rowHeight?: number
  /** Number of items per visual row (1 for lists/tables, >1 for grid layouts). */
  columns?: Ref<number> | number
  /** Extra rows to render above and below the viewport. */
  overscan?: number
}

/**
 * Lightweight zero-dependency scroll windowing for large tables, lists, and grids.
 * Keeps DOM size constant when viewing thousands of rows while leaving small lists untouched.
 */
export function useVirtualWindow<T>(
  itemsSource: () => readonly T[],
  containerRef: Ref<HTMLElement | null>,
  options: VirtualWindowOptions = {}
) {
  const threshold = options.threshold ?? 150
  const rowHeight = options.rowHeight ?? 48
  const overscan = options.overscan ?? 8

  const scrollTop = ref(0)
  const viewportHeight = ref(800)
  let rafId = 0

  const cols = computed(() => {
    const c = typeof options.columns === 'number' ? options.columns : (options.columns?.value ?? 1)
    return Math.max(1, c)
  })

  function measure() {
    const el = containerRef.value
    if (!el) return
    scrollTop.value = el.scrollTop
    if (el.clientHeight > 0) {
      viewportHeight.value = el.clientHeight
    }
  }

  function onScroll() {
    if (rafId) return
    rafId = requestAnimationFrame(() => {
      rafId = 0
      measure()
    })
  }

  const isVirtualized = computed(() => itemsSource().length > threshold)

  const range = computed(() => {
    const items = itemsSource()
    const total = items.length
    if (!isVirtualized.value || total === 0) {
      return { start: 0, end: total, topPadding: 0, bottomPadding: 0 }
    }

    const perRow = cols.value
    const totalRows = Math.ceil(total / perRow)
    const startRow = Math.max(0, Math.floor(scrollTop.value / rowHeight) - overscan)
    const visibleRows = Math.ceil(viewportHeight.value / rowHeight) + overscan * 2
    const endRow = Math.min(totalRows, startRow + visibleRows)

    const start = startRow * perRow
    const end = Math.min(total, endRow * perRow)
    return {
      start,
      end,
      topPadding: startRow * rowHeight,
      bottomPadding: Math.max(0, (totalRows - endRow) * rowHeight)
    }
  })

  const visibleItems = computed(() => {
    const items = itemsSource()
    if (!isVirtualized.value) return items
    return items.slice(range.value.start, range.value.end)
  })

  const startIndex = computed(() => range.value.start)
  const topPadding = computed(() => range.value.topPadding)
  const bottomPadding = computed(() => range.value.bottomPadding)

  let boundEl: HTMLElement | null = null
  function bind(el: HTMLElement | null) {
    if (boundEl) {
      boundEl.removeEventListener('scroll', onScroll)
      boundEl = null
    }
    if (el) {
      boundEl = el
      el.addEventListener('scroll', onScroll, { passive: true })
      measure()
    }
  }

  watch(containerRef, (el) => bind(el))

  onMounted(() => {
    bind(containerRef.value)
  })

  onBeforeUnmount(() => {
    if (rafId) cancelAnimationFrame(rafId)
    bind(null)
  })

  return {
    isVirtualized,
    visibleItems,
    startIndex,
    topPadding,
    bottomPadding
  }
}
