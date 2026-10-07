import { defineStore } from 'pinia'
import { ref, computed } from 'vue'
import { api } from '../api/client'
import type { FileItem, ViewMode, SortKey, SortOrder } from '../types'
import { getFileCategory } from '../utils'
import { errorMessage } from '@/utils'

export const useFileStore = defineStore('files', () => {
  const currentPath = ref<string>('/')
  const rawItems = ref<FileItem[]>([])
  const selectedPaths = ref<Set<string>>(new Set())
  const lastSelectedPath = ref<string | null>(null)
  const searchQuery = ref<string>('')
  const isLoading = ref<boolean>(false)
  const error = ref<string | null>(null)

  // View preferences
  const viewMode = ref<ViewMode>((localStorage.getItem('cloudvault_view_mode') as ViewMode) || 'list')
  const sortKey = ref<SortKey>((localStorage.getItem('cloudvault_sort_key') as SortKey) || 'name')
  const sortOrder = ref<SortOrder>((localStorage.getItem('cloudvault_sort_order') as SortOrder) || 'asc')

  // Clipboard
  const clipboard = ref<{ op: 'copy' | 'cut' | null; paths: string[] }>({
    op: null,
    paths: []
  })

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

    list.sort((a, b) => {
      // Folders always on top
      if (a.is_dir && !b.is_dir) return -1
      if (!a.is_dir && b.is_dir) return 1

      let comp = 0
      if (sortKey.value === 'name') {
        comp = a.name.localeCompare(b.name, undefined, { numeric: true, sensitivity: 'base' })
      } else if (sortKey.value === 'size') {
        comp = (a.size || 0) - (b.size || 0)
      } else if (sortKey.value === 'created_at') {
        const timeA = typeof a.created_at === 'number' ? a.created_at : new Date(a.created_at).getTime()
        const timeB = typeof b.created_at === 'number' ? b.created_at : new Date(b.created_at).getTime()
        comp = (timeA || 0) - (timeB || 0)
      } else if (sortKey.value === 'modified_at') {
        const timeA = typeof a.modified_at === 'number' ? a.modified_at : new Date(a.modified_at).getTime()
        const timeB = typeof b.modified_at === 'number' ? b.modified_at : new Date(b.modified_at).getTime()
        comp = (timeA || 0) - (timeB || 0)
      } else if (sortKey.value === 'type') {
        const catA = getFileCategory(a)
        const catB = getFileCategory(b)
        comp = catA.localeCompare(catB)
      }

      return sortOrder.value === 'asc' ? comp : -comp
    })

    return list
  })

  const selectedCount = computed(() => selectedPaths.value.size)
  const isAllSelected = computed(
    () => sortedItems.value.length > 0 && selectedPaths.value.size === sortedItems.value.length
  )

  const selectedItems = computed(() => {
    return sortedItems.value.filter((i) => selectedPaths.value.has(i.path))
  })

  const selectedTotalBytes = computed(() => {
    return selectedItems.value.reduce((acc, curr) => acc + (curr.size || 0), 0)
  })

  const isServerSearching = ref<boolean>(false)

  // Actions
  async function loadPath(path: string = '/') {
    isLoading.value = true
    error.value = null
    selectedPaths.value.clear()
    lastSelectedPath.value = null

    // Ensure path has leading slash
    if (!path.startsWith('/')) path = '/' + path
    currentPath.value = path

    try {
      rawItems.value = await api.listFiles(path)
    } catch (err) {
      error.value = errorMessage(err, 'Failed to load directory')
      rawItems.value = []
    } finally {
      isLoading.value = false
    }
  }

  async function refresh() {
    await loadPath(currentPath.value)
  }

  async function performServerSearch(query: string) {
    if (!query.trim()) {
      isServerSearching.value = false
      return refresh()
    }
    isLoading.value = true
    isServerSearching.value = true
    error.value = null
    try {
      rawItems.value = await api.searchFiles(query, currentPath.value)
    } catch (err) {
      error.value = errorMessage(err, 'Search failed')
    } finally {
      isLoading.value = false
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
      sortOrder.value = (key === 'created_at' || key === 'modified_at' || key === 'size') ? 'desc' : 'asc'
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
    if (event?.shiftKey && lastSelectedPath.value) {
      // Range selection
      const items = sortedItems.value
      const lastIdx = items.findIndex((i) => i.path === lastSelectedPath.value)
      const currentIdx = items.findIndex((i) => i.path === path)

      if (lastIdx !== -1 && currentIdx !== -1) {
        const start = Math.min(lastIdx, currentIdx)
        const end = Math.max(lastIdx, currentIdx)
        for (let i = start; i <= end; i++) {
          selectedPaths.value.add(items[i].path)
        }
        return
      }
    }

    if (event?.ctrlKey || event?.metaKey) {
      // Toggle single
      if (selectedPaths.value.has(path)) {
        selectedPaths.value.delete(path)
      } else {
        selectedPaths.value.add(path)
        lastSelectedPath.value = path
      }
      return
    }

    // Normal click toggle
    if (selectedPaths.value.has(path)) {
      selectedPaths.value.delete(path)
    } else {
      selectedPaths.value.add(path)
      lastSelectedPath.value = path
    }
  }

  function selectSingle(path: string) {
    selectedPaths.value.clear()
    selectedPaths.value.add(path)
    lastSelectedPath.value = path
  }

  function selectAll() {
    if (isAllSelected.value) {
      selectedPaths.value.clear()
    } else {
      sortedItems.value.forEach((item) => selectedPaths.value.add(item.path))
    }
  }

  function clearSelection() {
    selectedPaths.value.clear()
    lastSelectedPath.value = null
  }

  // Single-item clipboard & file operations (used by context menu without requiring item selection)
  function copyItem(item: FileItem) {
    clipboard.value = {
      op: 'copy',
      paths: [item.path]
    }
  }

  function cutItem(item: FileItem) {
    clipboard.value = {
      op: 'cut',
      paths: [item.path]
    }
  }

  function downloadItem(item: FileItem) {
    if (!item.is_dir) {
      const a = document.createElement('a')
      a.href = api.getDownloadUrl(item.path)
      a.download = item.name
      document.body.appendChild(a)
      a.click()
      document.body.removeChild(a)
    } else {
      const archiveUrl = api.getArchiveDownloadUrl([item.path])
      const a = document.createElement('a')
      a.href = archiveUrl
      document.body.appendChild(a)
      a.click()
      document.body.removeChild(a)
    }
  }

  async function deleteItem(path: string) {
    await api.moveToTrash(path)
    selectedPaths.value.delete(path)
    await refresh()
  }

  // Clipboard operations
  function copySelected() {
    if (selectedPaths.value.size === 0) return
    clipboard.value = {
      op: 'copy',
      paths: Array.from(selectedPaths.value)
    }
  }

  function cutSelected() {
    if (selectedPaths.value.size === 0) return
    clipboard.value = {
      op: 'cut',
      paths: Array.from(selectedPaths.value)
    }
  }

  function clearClipboard() {
    clipboard.value = { op: null, paths: [] }
  }

  async function pasteClipboard(destPath: string = currentPath.value) {
    if (!clipboard.value.op || clipboard.value.paths.length === 0) return
    const { op, paths } = clipboard.value
    if (op === 'copy') {
      await api.copyItems(paths, destPath)
    } else if (op === 'cut') {
      await api.moveItems(paths, destPath)
      clipboard.value = { op: null, paths: [] }
    }
    await refresh()
  }

  async function deleteSelected() {
    const paths = Array.from(selectedPaths.value)
    if (paths.length === 0) return
    await api.batchMoveToTrash(paths)
    clearSelection()
    await refresh()
  }

  function downloadSelected() {
    const paths = Array.from(selectedPaths.value)
    if (paths.length === 0) return

    if (paths.length === 1) {
      const item = rawItems.value.find((i) => i.path === paths[0])
      if (item && !item.is_dir) {
        // Direct single file download
        const a = document.createElement('a')
        a.href = api.getDownloadUrl(item.path)
        a.download = item.name
        document.body.appendChild(a)
        a.click()
        document.body.removeChild(a)
        return
      }
    }

    // Multiple files or folder download -> On-the-fly streaming zip archive!
    const archiveUrl = api.getArchiveDownloadUrl(paths)
    const a = document.createElement('a')
    a.href = archiveUrl
    document.body.appendChild(a)
    a.click()
    document.body.removeChild(a)
  }

  function openPreview(item: FileItem) {
    previewItem.value = item
  }

  function closePreview() {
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
    refresh,
    performServerSearch,
    setViewMode,
    toggleSort,
    setSort,
    toggleSelect,
    selectSingle,
    selectAll,
    clearSelection,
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
    openPreview,
    closePreview
  }
})
