import { describe, it, expect, vi, beforeEach } from 'vitest'
import { usePinia, trashItem } from '../test/helpers'
import { useTrashStore } from './trash'
import { api } from '../api/client'

describe('useTrashStore', () => {
  beforeEach(() => {
    usePinia()
    vi.spyOn(api, 'getStats').mockResolvedValue({} as never)
  })

  it('loads items, restores, deletes permanently, and empties trash', async () => {
    vi.spyOn(api, 'listTrash').mockResolvedValue([trashItem('a.txt'), trashItem('b.txt')])
    vi.spyOn(api, 'restoreTrash').mockResolvedValue({
      success: true,
      message: 'Restored',
      restored_path: '/docs/a (1).txt',
      renamed: true
    })
    vi.spyOn(api, 'deleteTrashPermanently').mockResolvedValue({ success: true })
    vi.spyOn(api, 'emptyTrash').mockResolvedValue({ success: true })

    const store = useTrashStore()
    await store.loadTrash()
    expect(store.items.map((i) => i.name)).toEqual(['a.txt', 'b.txt'])

    const res = await store.restoreItem(store.items[0])
    expect(res.renamed).toBe(true)
    expect(res.restored_path).toBe('/docs/a (1).txt')
    expect(store.items.map((i) => i.name)).toEqual(['b.txt'])

    await store.deletePermanently(store.items[0])
    expect(store.items).toEqual([])

    store.items = [trashItem('c.txt')]
    expect(await store.emptyTrash()).toBe(1)
    expect(store.items).toEqual([])
  })

  it('clears state on reset', () => {
    const store = useTrashStore()
    store.items = [trashItem('a.txt')]
    store.error = 'boom'
    store.reset()
    expect(store.items).toEqual([])
    expect(store.error).toBeNull()
  })
})
