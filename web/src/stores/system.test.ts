import { describe, it, expect, vi, beforeEach } from 'vitest'
import { usePinia } from '../test/helpers'
import { useSystemStore } from './system'
import { api } from '../api/client'

describe('useSystemStore', () => {
  beforeEach(() => {
    usePinia()
  })

  it('init loads storage stats from the API', async () => {
    const mockStats = {
      vault_bytes: 4096,
      disk_total_bytes: 100_000,
      disk_free_bytes: 90_000,
      disk_used_bytes: 10_000,
      disk_reserve_bytes: 10_000,
      upload_available_bytes: 80_000,
      storage_mode: 'max' as const,
      storage_limit_bytes: 0,
      storage_used_bytes: 4096,
      file_count: 2,
      dir_count: 1,
      trash_count: 0
    }
    vi.spyOn(api, 'getStats').mockResolvedValueOnce(mockStats)

    const store = useSystemStore()
    await store.init()
    expect(store.stats).toEqual(mockStats)
  })

  it('fetchStats silently ignores background errors', async () => {
    vi.spyOn(api, 'getStats').mockRejectedValueOnce(new Error('temporary 503'))

    const store = useSystemStore()
    await expect(store.fetchStats()).resolves.toBeUndefined()
    expect(store.stats).toBeNull()
  })
})
