import { defineStore } from 'pinia'
import { ref } from 'vue'
import { api } from '../api/client'
import type { StorageStats } from '../types'

export const useSystemStore = defineStore('system', () => {
  const stats = ref<StorageStats | null>(null)
  const isLoading = ref<boolean>(false)

  async function fetchStats() {
    try {
      stats.value = await api.getStats()
    } catch {
      // Ignore background error
    }
  }

  async function init() {
    await fetchStats()
  }

  return {
    stats,
    isLoading,
    fetchStats,
    init
  }
})

