import { defineStore } from 'pinia'
import { ref, computed } from 'vue'
import type { FileItem } from '../types'

export type ClipboardOp = 'copy' | 'cut' | null

export interface ClipboardState {
  op: ClipboardOp
  paths: string[]
}

export const useSelectionStore = defineStore('selection', () => {
  const selectedPaths = ref<Set<string>>(new Set())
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
        for (let i = start; i <= end; i++) {
          selectedPaths.value.add(orderedItems[i].path)
        }
        lastSelectedPath.value = path
        return
      }
    }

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

  function selectAll(orderedItems: FileItem[]) {
    if (orderedItems.length > 0 && selectedPaths.value.size === orderedItems.length) {
      selectedPaths.value.clear()
    } else {
      orderedItems.forEach((item) => selectedPaths.value.add(item.path))
    }
  }

  function clearSelection() {
    selectedPaths.value.clear()
    lastSelectedPath.value = null
  }

  function removeSelected(path: string) {
    selectedPaths.value.delete(path)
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
    clipboard.value.paths = clipboard.value.paths.filter((p) => keep.has(p))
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
