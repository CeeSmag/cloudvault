import { defineStore } from 'pinia'
import { ref } from 'vue'
import { api } from '../api/client'
import type { StorageStats, SystemTrayStatus } from '../types'

export const useSystemStore = defineStore('system', () => {
  const stats = ref<StorageStats | null>(null)
  const tray = ref<SystemTrayStatus | null>(null)
  const isLoading = ref<boolean>(false)

  async function fetchStats() {
    try {
      stats.value = await api.getStats()
    } catch {
      // Ignore background error
    }
  }

  async function fetchTrayStatus() {
    try {
      tray.value = await api.getTrayStatus()
    } catch {
      // Ignore background error
    }
  }

  async function toggleTray() {
    if (!tray.value) return
    const newState = !tray.value.tray_enabled
    isLoading.value = true
    try {
      tray.value = await api.setTrayEnabled(newState)
    } finally {
      isLoading.value = false
    }
  }

  async function init() {
    await Promise.all([fetchStats(), fetchTrayStatus()])
  }

  return {
    stats,
    tray,
    isLoading,
    fetchStats,
    fetchTrayStatus,
    toggleTray,
    init
  }
})
