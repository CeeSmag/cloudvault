import { defineStore } from 'pinia'
import { ref } from 'vue'
import { api } from '../api/client'
import type { StorageStats } from '../types'

const DEFAULT_POLL_INTERVAL_MS = 60_000

export const useSystemStore = defineStore('system', () => {
  const stats = ref<StorageStats | null>(null)
  const serverVersion = ref<string>('')
  let pollTimer: ReturnType<typeof setInterval> | null = null

  async function fetchStats() {
    try {
      stats.value = await api.getStats()
    } catch {
      // Ignore background error
    }
  }

  async function fetchVersion() {
    if (serverVersion.value) return
    try {
      const info = await api.ping()
      if (info.version) serverVersion.value = info.version
    } catch {
      // Ignore background error
    }
  }

  async function init() {
    await fetchStats()
    void fetchVersion()
  }

  function startPolling(intervalMs: number = DEFAULT_POLL_INTERVAL_MS) {
    if (pollTimer !== null) return
    pollTimer = setInterval(() => {
      if (typeof document === 'undefined' || !document.hidden) {
        void fetchStats()
      }
    }, intervalMs)
  }

  function stopPolling() {
    if (pollTimer !== null) {
      clearInterval(pollTimer)
      pollTimer = null
    }
  }

  function reset() {
    stopPolling()
    stats.value = null
  }

  return {
    stats,
    serverVersion,
    fetchStats,
    fetchVersion,
    init,
    startPolling,
    stopPolling,
    reset
  }
})
