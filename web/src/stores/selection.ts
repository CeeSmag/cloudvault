import { defineStore } from 'pinia'
import { ref, shallowRef, computed } from 'vue'
import type { FileItem } from '../types'

export type ClipboardOp = 'copy' | 'cut' | null

export interface ClipboardState {
  op: ClipboardOp
  paths: string[]
}

export const useSelectionStore = defineStore('selection', () => {
  // shallowRef + atomic Set replacement guarantees O(1) reactive triggers even
  // when selecting or shift-selecting thousands of items at once.
  const selectedPaths = shallowRef<Set<string>>(new Set())
  const lastSelectedPath = ref<string | null>(null)
  const clipboard = ref<ClipboardState>({ op: null, paths: [] })

  const selectedCount = computed(() => selectedPaths.value.size)

  function toggleSelect(path: string, orderedItems: FileItem[], event?: MouseEvent) {
    if (event?.shiftKey && lastSelectedPath.value) {
      const lastIdx = orderedItems.findIndex((i) => i.path === lastSelectedPath.value)
      const currentIdx = orderedItems.findIndex((i) => i.path === path)
      if (lastIdx !== -1 && currentIdx !== -1) {
        const start = Math.min(lastIdx, currentIdx)
        const end = Math.max(lastIdx, currentIdx)
        const next = new Set(selectedPaths.value)
        for (let i = start; i <= end; i++) {
          next.add(orderedItems[i].path)
        }
        selectedPaths.value = next
        lastSelectedPath.value = path
        return
      }
    }

    const next = new Set(selectedPaths.value)
    if (next.has(path)) {
      next.delete(path)
    } else {
      next.add(path)
      lastSelectedPath.value = path
    }
    selectedPaths.value = next
  }

  function selectSingle(path: string) {
    selectedPaths.value = new Set([path])
    lastSelectedPath.value = path
  }

  function selectAll(orderedItems: FileItem[]) {
    if (orderedItems.length > 0 && selectedPaths.value.size === orderedItems.length) {
      selectedPaths.value = new Set()
    } else {
      const next = new Set<string>()
      for (const item of orderedItems) {
        next.add(item.path)
      }
      selectedPaths.value = next
    }
  }

  function clearSelection() {
    if (selectedPaths.value.size > 0) {
      selectedPaths.value = new Set()
    }
    lastSelectedPath.value = null
  }

  function removeSelected(path: string) {
    if (!selectedPaths.value.has(path)) return
    const next = new Set(selectedPaths.value)
    next.delete(path)
    selectedPaths.value = next
  }

  function setClipboard(op: Exclude<ClipboardOp, null>, paths: string[]) {
    if (paths.length === 0) return
    clipboard.value = { op, paths: [...paths] }
  }

  function copySelected() {
    setClipboard('copy', Array.from(selectedPaths.value))
  }

  function cutSelected() {
    setClipboard('cut', Array.from(selectedPaths.value))
  }

  function retainClipboardPaths(keep: Set<string>) {
    clipboard.value = {
      op: clipboard.value.op,
      paths: clipboard.value.paths.filter((p) => keep.has(p))
    }
  }

  function clearClipboard() {
    clipboard.value = { op: null, paths: [] }
  }

  return {
    selectedPaths,
    lastSelectedPath,
    selectedCount,
    clipboard,
    toggleSelect,
    selectSingle,
    selectAll,
    clearSelection,
    removeSelected,
    setClipboard,
    copySelected,
    cutSelected,
    retainClipboardPaths,
    clearClipboard
  }
})
