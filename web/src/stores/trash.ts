import { defineStore } from 'pinia'
import { ref, shallowRef } from 'vue'
import { api } from '../api/client'
import type { TrashItem, RestoreTrashResponse } from '../types'
import { errorMessage } from '@/format'
import { useSystemStore } from './system'

export const useTrashStore = defineStore('trash', () => {
  const items = shallowRef<TrashItem[]>([])
  const isLoading = ref<boolean>(false)
  const error = ref<string | null>(null)
  const pendingIds = shallowRef<Set<string>>(new Set())

  let loadSeq = 0
  let activeController: AbortController | null = null

  function markPending(id: string, busy: boolean) {
    const next = new Set(pendingIds.value)
    if (busy) next.add(id)
    else next.delete(id)
    pendingIds.value = next
  }

  async function loadTrash(): Promise<void> {
    activeController?.abort()
    const controller = new AbortController()
    activeController = controller
    const seq = ++loadSeq

    isLoading.value = true
    error.value = null
    try {
      const list = await api.listTrash(controller.signal)
      if (seq !== loadSeq) return
      items.value = list
    } catch (err) {
      if (seq !== loadSeq || api.isAbortError(err)) return
      error.value = errorMessage(err, 'Failed to load trash bin.')
    } finally {
      if (seq === loadSeq) {
        isLoading.value = false
        if (activeController === controller) activeController = null
      }
    }
  }

  async function restoreItem(item: TrashItem): Promise<RestoreTrashResponse> {
    markPending(item.id, true)
    try {
      const res = await api.restoreTrash(item.id)
      items.value = items.value.filter((t) => t.id !== item.id)
      void useSystemStore().fetchStats()
      return res
    } finally {
      markPending(item.id, false)
    }
  }

  async function deletePermanently(item: TrashItem): Promise<void> {
    markPending(item.id, true)
    try {
      await api.deleteTrashPermanently(item.id)
      items.value = items.value.filter((t) => t.id !== item.id)
      void useSystemStore().fetchStats()
    } finally {
      markPending(item.id, false)
    }
  }

  async function emptyTrash(): Promise<number> {
    const count = items.value.length
    await api.emptyTrash()
    items.value = []
    void useSystemStore().fetchStats()
    return count
  }

  function reset() {
    activeController?.abort()
    activeController = null
    loadSeq++
    items.value = []
    isLoading.value = false
    error.value = null
    pendingIds.value = new Set()
  }

  return {
    items,
    isLoading,
    error,
    pendingIds,
    loadTrash,
    restoreItem,
    deletePermanently,
    emptyTrash,
    reset
  }
})
