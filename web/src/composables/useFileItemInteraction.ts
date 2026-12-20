import type { FileItem } from '../types'
import { useFileStore } from '../stores/files'
import { useLayoutStore } from '../stores/layout'
import { isPreviewable } from '../utils'
import { createActivator, createDoubleTapDetector } from '../utils/tap'

export interface FileItemCallbacks {
  onNavigate: (item: FileItem) => void
  onPreview: (item: FileItem) => void
}

/**
 * Shared interaction logic for FileListItem and FileGridCard:
 * - Single tap/click selects when multi-select mode is active or desktop modifier key is held
 * - Double tap (mobile) or double click (desktop) opens folders, previews media, or downloads files
 * - Deduplicates rapid synthetic events from one gesture via createActivator
 */
export function useFileItemInteraction(itemSource: () => FileItem, callbacks: FileItemCallbacks) {
  const fileStore = useFileStore()
  const layoutStore = useLayoutStore()
  const isDoubleActivation = createDoubleTapDetector()

  const handleOpen = createActivator(() => {
    const item = itemSource()
    if (item.is_dir) {
      callbacks.onNavigate(item)
    } else if (isPreviewable(item)) {
      callbacks.onPreview(item)
    } else {
      fileStore.downloadItem(item)
    }
  })

  function handleItemClick(e: MouseEvent) {
    if ((e.target as HTMLElement).closest('.stop-propagation')) return
    const item = itemSource()

    if (fileStore.selectedCount > 0) {
      fileStore.toggleSelect(item.path, e)
      return
    }

    if (isDoubleActivation(e)) {
      handleOpen(e.timeStamp)
      return
    }

    if (!layoutStore.isMobile && (e.ctrlKey || e.metaKey || e.shiftKey)) {
      fileStore.toggleSelect(item.path, e)
    }
  }

  function handleDoubleClick(e: MouseEvent) {
    if (fileStore.selectedCount === 0) {
      handleOpen(e.timeStamp)
    }
  }

  return {
    fileStore,
    handleOpen,
    handleItemClick,
    handleDoubleClick
  }
}
