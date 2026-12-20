import { defineStore, storeToRefs } from 'pinia'
import { ref, shallowRef, computed } from 'vue'
import { api } from '../api/client'
import type { FileItem, FileProperties, ViewMode, SortKey, SortOrder } from '../types'
import { getFileCategory, errorMessage } from '@/utils'
import { router } from '../router'
import { useSelectionStore } from './selection'
import { useSystemStore } from './system'

// Pre-compiled collator avoids re-constructing Intl.Collator on every sort comparison.
const nameCollator = new Intl.Collator(undefined, { numeric: true, sensitivity: 'base' })

/** Canonical folder path: leading slash, no duplicate or trailing slashes. */
export function normalizePath(p: unknown): string {
  if (typeof p !== 'string' || p === '') return '/'
  let s = ('/' + p).replace(/\/+/g, '/')
  if (s.length > 1 && s.endsWith('/')) s = s.slice(0, -1)
  return s
}

function toTimestamp(value: string | number): number {
  if (typeof value === 'number') return value || 0
  return new Date(value).getTime() || 0
}

export const useFileStore = defineStore('files', () => {
  const selection = useSelectionStore()
  const { selectedPaths, selectedCount, clipboard } = storeToRefs(selection)

  const currentPath = ref<string>('/')
  // shallowRef avoids deeply proxying thousands of immutable FileItem records.
  const rawItems = shallowRef<FileItem[]>([])
  const searchQuery = ref<string>('')
  const isLoading = ref<boolean>(false)
  const error = ref<string | null>(null)
  const isServerSearching = ref<boolean>(false)

  // View preferences
  const viewMode = ref<ViewMode>((localStorage.getItem('cloudvault_view_mode') as ViewMode) || 'list')
  const sortKey = ref<SortKey>((localStorage.getItem('cloudvault_sort_key') as SortKey) || 'name')
  const sortOrder = ref<SortOrder>((localStorage.getItem('cloudvault_sort_order') as SortOrder) || 'asc')

  // Preview state
  const previewItem = ref<FileItem | null>(null)

  // Active navigation breadcrumbs
  const breadcrumbs = computed(() => {
    const parts = currentPath.value.split('/').filter(Boolean)
    const crumbs = [{ name: 'Home', path: '/' }]
    let cumulative = ''
    for (const part of parts) {
      cumulative += '/' + part
      crumbs.push({ name: part, path: cumulative })
    }
    return crumbs
  })

  // Filtered and Sorted items
  const sortedItems = computed(() => {
    let list = [...rawItems.value]

    // Client-side quick filter if searching locally
    if (searchQuery.value.trim() && !isServerSearching.value) {
      const q = searchQuery.value.toLowerCase()
      list = list.filter((item) => item.name.toLowerCase().includes(q))
    }

    const key = sortKey.value
    const dir = sortOrder.value === 'asc' ? 1 : -1

    list.sort((a, b) => {
      // Folders always on top
      if (a.is_dir !== b.is_dir) return a.is_dir ? -1 : 1

      let comp = 0
      if (key === 'name') {
        comp = nameCollator.compare(a.name, b.name)
      } else if (key === 'size') {
        comp = (a.size || 0) - (b.size || 0)
      } else if (key === 'created_at') {
        comp = toTimestamp(a.created_at) - toTimestamp(b.created_at)
      } else if (key === 'modified_at') {
        comp = toTimestamp(a.modified_at) - toTimestamp(b.modified_at)
      } else if (key === 'type') {
        comp = nameCollator.compare(getFileCategory(a), getFileCategory(b))
      }

      return comp * dir
    })

    return list
  })

  const isAllSelected = computed(
    () => sortedItems.value.length > 0 && selectedPaths.value.size === sortedItems.value.length
  )

  const selectedItems = computed(() => {
    const selected = selectedPaths.value
    return sortedItems.value.filter((i) => selected.has(i.path))
  })

  const selectedTotalBytes = computed(() => {
    return selectedItems.value.reduce((acc, curr) => acc + (curr.size || 0), 0)
  })

  // Actions
  let loadSeq = 0
  let activeController: AbortController | null = null

  function beginRequest(): { seq: number; controller: AbortController } {
    activeController?.abort()
    const controller = new AbortController()
    activeController = controller
    return { seq: ++loadSeq, controller }
  }

  /**
   * Load a folder's contents. Cancels any superseded request via AbortController
   * and guards with loadSeq so rapid navigation never renders stale results.
   */
  async function fetchDir(path: string = '/') {
    path = normalizePath(path)
    const { seq, controller } = beginRequest()
    isLoading.value = true
    error.value = null
    selection.clearSelection()
    if (path !== currentPath.value) {
      searchQuery.value = ''
      isServerSearching.value = false
    }
    currentPath.value = path

    try {
      const items = await api.listFiles(path, true, controller.signal)
      if (seq !== loadSeq) return
      rawItems.value = items
    } catch (err) {
      if (seq !== loadSeq || api.isAbortError(err)) return
      error.value = errorMessage(err, 'This folder could not be loaded.')
      rawItems.value = []
    } finally {
      if (seq === loadSeq) {
        isLoading.value = false
        if (activeController === controller) activeController = null
      }
    }
  }

  /**
   * Navigate to a folder. The folder lives in the URL (#/?path=/a/b) so
   * refresh, Back/Forward and shared links work; ExplorerView loads the
   * folder whenever that query changes.
   */
  async function loadPath(path: string = '/') {
    path = normalizePath(path)
    const route = router.currentRoute.value
    if (route.name === 'explorer' && normalizePath(route.query.path) !== path) {
      await router.push({ name: 'explorer', query: path === '/' ? {} : { path } })
      return
    }
    await fetchDir(path)
  }

  /** Reload the open folder (and the storage summary) after a change. */
  async function refresh() {
    void useSystemStore().fetchStats()
    await fetchDir(currentPath.value)
  }

  /**
   * Search the open folder and its subfolders on the server. Cancels prior
   * in-flight searches so typing quickly never applies a stale result.
   */
  async function performServerSearch(query: string) {
    if (!query.trim()) {
      isServerSearching.value = false
      return fetchDir(currentPath.value)
    }
    const { seq, controller } = beginRequest()
    isLoading.value = true
    isServerSearching.value = true
    error.value = null
    try {
      const items = await api.searchFiles(query, currentPath.value, controller.signal)
      if (seq !== loadSeq) return
      rawItems.value = items
    } catch (err) {
      if (seq !== loadSeq || api.isAbortError(err)) return
      error.value = errorMessage(err, 'Search failed')
    } finally {
      if (seq === loadSeq) {
        isLoading.value = false
        if (activeController === controller) activeController = null
      }
    }
  }

  function setViewMode(mode: ViewMode) {
    viewMode.value = mode
    localStorage.setItem('cloudvault_view_mode', mode)
  }

  function toggleSort(key: SortKey) {
    if (sortKey.value === key) {
      sortOrder.value = sortOrder.value === 'asc' ? 'desc' : 'asc'
    } else {
      sortKey.value = key
      sortOrder.value = key === 'created_at' || key === 'modified_at' || key === 'size' ? 'desc' : 'asc'
    }
    localStorage.setItem('cloudvault_sort_key', sortKey.value)
    localStorage.setItem('cloudvault_sort_order', sortOrder.value)
  }

  function setSort(key: SortKey, order: SortOrder) {
    sortKey.value = key
    sortOrder.value = order
    localStorage.setItem('cloudvault_sort_key', sortKey.value)
    localStorage.setItem('cloudvault_sort_order', sortOrder.value)
  }

  function toggleSelect(path: string, event?: MouseEvent) {
    selection.toggleSelect(path, sortedItems.value, event)
  }

  function selectSingle(path: string) {
    selection.selectSingle(path)
  }

  function selectAll() {
    selection.selectAll(sortedItems.value)
  }

  function clearSelection() {
    selection.clearSelection()
  }

  // Domain mutations routed through store so components never import api/client
  async function createFolder(name: string, parentPath: string = currentPath.value) {
    const res = await api.createFolder(parentPath, name)
    await refresh()
    return res
  }

  async function createFile(name: string, parentPath: string = currentPath.value) {
    const res = await api.createFile(parentPath, name)
    await refresh()
    return res
  }

  async function renameItem(item: FileItem, newName: string) {
    const res = item.etag
      ? await api.renameItem(item.path, newName, item.etag)
      : await api.renameItem(item.path, newName)
    await refresh()
    return res
  }

  async function getProperties(path: string, signal?: AbortSignal): Promise<FileProperties> {
    return signal ? api.getProperties(path, signal) : api.getProperties(path)
  }

  async function getContent(path: string, signal?: AbortSignal): Promise<{ content: string }> {
    return signal ? api.getContent(path, signal) : api.getContent(path)
  }

  async function saveContent(path: string, content: string, ifMatch?: string): Promise<{ success: boolean }> {
    return ifMatch ? api.saveContent(path, content, ifMatch) : api.saveContent(path, content)
  }

  // URL builders (store boundary for media/preview components)
  function getRawUrl(path: string): string {
    return api.getRawUrl(path)
  }

  function getThumbnailUrl(path: string): string {
    return api.getThumbnailUrl(path)
  }

  function getDownloadUrl(path: string): string {
    return api.getDownloadUrl(path)
  }

  function getVideoSubtitleUrl(path: string, trackIndex: number): string {
    return api.getVideoSubtitleUrl(path, trackIndex)
  }

  // Single-item clipboard & file operations
  function copyItem(item: FileItem) {
    selection.setClipboard('copy', [item.path])
  }

  function cutItem(item: FileItem) {
    selection.setClipboard('cut', [item.path])
  }

  function downloadItem(item: FileItem) {
    if (!item.is_dir) {
      triggerDownload(api.getDownloadUrl(item.path), item.name)
    } else {
      triggerDownload(api.getArchiveDownloadUrl([item.path]))
    }
  }

  async function deleteItem(path: string, ifMatch?: string) {
    await (ifMatch ? api.moveToTrash(path, ifMatch) : api.moveToTrash(path))
    selection.removeSelected(path)
    await refresh()
  }

  // Clipboard operations
  function copySelected() {
    selection.copySelected()
  }

  function cutSelected() {
    selection.cutSelected()
  }

  function clearClipboard() {
    selection.clearClipboard()
  }

  async function pasteClipboard(destPath: string = currentPath.value, overwrite?: boolean) {
    if (!clipboard.value.op || clipboard.value.paths.length === 0) return
    const { op, paths } = clipboard.value
    if (op === 'copy') {
      await api.copyItems(paths, destPath)
    } else if (op === 'cut') {
      const res =
        overwrite !== undefined
          ? await api.moveItems(paths, destPath, overwrite)
          : await api.moveItems(paths, destPath)
      if (res.failed && res.failed.length > 0) {
        const failedPaths = new Set(res.failed.map((f) => f.path))
        selection.retainClipboardPaths(failedPaths)
        if (res.failed.length === paths.length) {
          const err = Object.assign(
            new Error(res.failed[0].error || 'Destination item already exists'),
            { code: res.failed[0].code }
          )
          throw err
        }
      } else {
        selection.clearClipboard()
      }
    }
    await refresh()
  }

  /**
   * Move the whole selection to the trash via a single batch API call.
   * Returns how many moved and which paths failed.
   */
  async function deleteSelected(): Promise<{ moved: number; failed: { path: string; message: string }[] }> {
    const paths = Array.from(selectedPaths.value)
    if (paths.length === 0) return { moved: 0, failed: [] }
    const result = await api.batchMoveToTrash(paths)
    clearSelection()
    await refresh()
    return result
  }

  function triggerDownload(href: string, filename?: string) {
    const a = document.createElement('a')
    a.href = href
    if (filename) a.download = filename
    document.body.appendChild(a)
    a.click()
    document.body.removeChild(a)
  }

  /**
   * Download the selected files as separate files (no zip). Folders are only
   * downloadable as a zip, so they are left out here (use downloadSelected).
   * Downloads are spaced out so browsers accept several in a row.
   */
  function downloadSelectedFiles(): { files: number; skippedFolders: number } {
    const selected = sortedItems.value.filter((i) => selectedPaths.value.has(i.path))
    const files = selected.filter((i) => !i.is_dir)
    files.forEach((item, idx) => {
      const start = () => triggerDownload(api.getDownloadUrl(item.path), item.name)
      if (idx === 0) start()
      else setTimeout(start, idx * 400)
    })
    return { files: files.length, skippedFolders: selected.length - files.length }
  }

  /** Download the selection as one zip archive (always a zip, even for one file). */
  function downloadSelected() {
    const paths = Array.from(selectedPaths.value)
    if (paths.length === 0) return
    triggerDownload(api.getArchiveDownloadUrl(paths))
  }

  function openPreview(item: FileItem) {
    previewItem.value = item
  }

  function closePreview() {
    previewItem.value = null
  }

  function reset() {
    activeController?.abort()
    activeController = null
    loadSeq++
    rawItems.value = []
    currentPath.value = '/'
    searchQuery.value = ''
    isServerSearching.value = false
    isLoading.value = false
    error.value = null
    previewItem.value = null
  }

  return {
    currentPath,
    rawItems,
    sortedItems,
    selectedPaths,
    selectedItems,
    selectedCount,
    isAllSelected,
    selectedTotalBytes,
    searchQuery,
    isLoading,
    error,
    viewMode,
    sortKey,
    sortOrder,
    clipboard,
    previewItem,
    breadcrumbs,
    loadPath,
    fetchDir,
    refresh,
    performServerSearch,
    setViewMode,
    toggleSort,
    setSort,
    toggleSelect,
    selectSingle,
    selectAll,
    clearSelection,
    createFolder,
    createFile,
    renameItem,
    getProperties,
    getContent,
    saveContent,
    getRawUrl,
    getThumbnailUrl,
    getDownloadUrl,
    getVideoSubtitleUrl,
    copyItem,
    cutItem,
    downloadItem,
    deleteItem,
    copySelected,
    cutSelected,
    clearClipboard,
    pasteClipboard,
    deleteSelected,
    downloadSelected,
    downloadSelectedFiles,
    openPreview,
    closePreview,
    reset
  }
})
