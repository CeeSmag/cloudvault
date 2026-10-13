import { defineStore } from 'pinia'
import { ref } from 'vue'

type ToastKind = 'success' | 'error' | 'info'

interface Toast {
  id: number
  kind: ToastKind
  message: string
}

/**
 * App-wide notifications. Every user action ends in visible feedback:
 * success confirmations auto-dismiss quickly, errors stay longer and are
 * announced to screen readers immediately.
 */
export const useToastStore = defineStore('toast', () => {
  const toasts = ref<Toast[]>([])
  let nextId = 1

  function dismiss(id: number) {
    toasts.value = toasts.value.filter((t) => t.id !== id)
  }

  function push(kind: ToastKind, message: string, timeoutMs = kind === 'error' ? 8000 : 3500) {
    const id = nextId++
    toasts.value = [...toasts.value.slice(-3), { id, kind, message }]
    if (timeoutMs > 0) setTimeout(() => dismiss(id), timeoutMs)
    return id
  }

  return {
    toasts,
    dismiss,
    push,
    success: (message: string) => push('success', message),
    error: (message: string) => push('error', message),
    info: (message: string) => push('info', message)
  }
})
