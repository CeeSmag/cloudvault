import { ref } from 'vue'
import { collectDropped, type UploadSource } from '../utils/uploadSources'

export interface DropPayload {
  sources: UploadSource[]
  emptyDirs: string[]
}

/** True for a drag that carries files (not selected text or a link). */
export function hasDraggedFiles(e: DragEvent): boolean {
  const types = e.dataTransfer?.types
  return !!types && Array.from(types).includes('Files')
}

/**
 * Tracks nested dragenter/dragleave events across child elements so the drop
 * overlay stays stable until the drag leaves the window, and extracts files
 * and folders on drop.
 */
export function useFileDropZone(onDrop: (payload: DropPayload) => void) {
  const isDragging = ref(false)
  let dragDepth = 0

  function handleDragEnter(e: DragEvent) {
    if (!hasDraggedFiles(e)) return
    dragDepth++
    isDragging.value = true
  }

  function handleDragOver(e: DragEvent) {
    if (!hasDraggedFiles(e)) return
    e.preventDefault()
    isDragging.value = true
  }

  function handleDragLeave(e: DragEvent) {
    if (!hasDraggedFiles(e)) return
    dragDepth = Math.max(0, dragDepth - 1)
    if (dragDepth === 0) isDragging.value = false
  }

  async function handleDrop(e: DragEvent) {
    e.preventDefault()
    dragDepth = 0
    isDragging.value = false
    if (!e.dataTransfer) return
    const payload = await collectDropped(e.dataTransfer)
    if (payload.sources.length || payload.emptyDirs.length) {
      onDrop(payload)
    }
  }

  return {
    isDragging,
    handleDragEnter,
    handleDragOver,
    handleDragLeave,
    handleDrop
  }
}
