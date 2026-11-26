import { onMounted, onUnmounted } from 'vue'

export interface ExplorerShortcutHandlers {
  onEscape: () => void
  onSelectAll: () => void
}

/**
 * Registers global keyboard shortcuts for the file explorer (Escape to clear,
 * Ctrl/Cmd+A to select all outside text inputs) and cleans them up on unmount.
 */
export function useExplorerShortcuts(handlers: ExplorerShortcutHandlers) {
  function handleKeydown(e: KeyboardEvent) {
    if (e.key === 'Escape') {
      handlers.onEscape()
    }
    const targetTag = (e.target as HTMLElement | null)?.tagName
    if ((e.ctrlKey || e.metaKey) && e.key === 'a' && targetTag !== 'INPUT' && targetTag !== 'TEXTAREA') {
      e.preventDefault()
      handlers.onSelectAll()
    }
  }

  onMounted(() => {
    window.addEventListener('keydown', handleKeydown)
  })

  onUnmounted(() => {
    window.removeEventListener('keydown', handleKeydown)
  })

  return { handleKeydown }
}
