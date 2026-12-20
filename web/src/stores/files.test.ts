import { describe, it, expect, vi, beforeEach } from 'vitest'
import { setActivePinia, createPinia } from 'pinia'
import { api } from '../api/client'
import { router } from '../router'
import { useFileStore, normalizePath } from './files'
import type { FileItem } from '../types'

const item = (name: string): FileItem => ({
  name, path: '/' + name, is_dir: false, size: 1, mime_type: '', created_at: 0, modified_at: 0, permissions: ''
})

function deferred<T>() {
  let resolve!: (v: T) => void
  const promise = new Promise<T>((r) => (resolve = r))
  return { promise, resolve }
}

describe('files store navigation', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.spyOn(api, 'getStats').mockResolvedValue({} as never)
  })

  it('normalizes folder paths', () => {
    expect(normalizePath(undefined)).toBe('/')
    expect(normalizePath('a//b/')).toBe('/a/b')
    expect(normalizePath('/')).toBe('/')
  })

  it('ignores a slow response for a folder the user already left', async () => {
    const slow = deferred<FileItem[]>()
    const fast = deferred<FileItem[]>()
    vi.spyOn(api, 'listFiles').mockImplementation((p) => (p === '/a' ? slow.promise : fast.promise))
    const store = useFileStore()
    const first = store.fetchDir('/a')
    const second = store.fetchDir('/b')
    fast.resolve([item('from-b')])
    await second
    slow.resolve([item('from-a')])
    await first
    expect(store.currentPath).toBe('/b')
    expect(store.rawItems.map((i) => i.name)).toEqual(['from-b'])
    expect(store.isLoading).toBe(false)
  })

  it('shows a readable error and keeps the user in place', async () => {
    vi.spyOn(api, 'listFiles').mockRejectedValue(new TypeError('Failed to fetch'))
    const store = useFileStore()
    await store.fetchDir('/x')
    expect(store.error).toMatch(/Can't reach CloudVault/)
    expect(store.currentPath).toBe('/x')
  })

  it('puts the folder in the URL so refresh and Back work', async () => {
    vi.spyOn(api, 'listFiles').mockResolvedValue([])
    vi.spyOn(api, 'checkAuth').mockResolvedValue(true)
    await router.push('/')
    await router.isReady()
    const store = useFileStore()
    await store.loadPath('/Projects/2026')
    expect(router.currentRoute.value.query.path).toBe('/Projects/2026')
    await store.loadPath('/')
    expect(router.currentRoute.value.query.path).toBeUndefined()
  })
})

describe('selection', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.spyOn(api, 'getStats').mockResolvedValue({} as never)
    vi.spyOn(api, 'listFiles').mockResolvedValue([])
  })

  it('selects, deselects and selects all with one call', () => {
    const store = useFileStore()
    store.rawItems = [item('a'), item('b'), item('c')]
    store.toggleSelect('/a')
    expect(store.selectedCount).toBe(1)
    store.toggleSelect('/a')
    expect(store.selectedCount).toBe(0)
    store.selectAll()
    expect(store.isAllSelected).toBe(true)
    store.selectAll() // the same control clears it again
    expect(store.selectedCount).toBe(0)
  })

  it('extends a range with Shift, then carries on from the new end', () => {
    const store = useFileStore()
    store.rawItems = [item('a'), item('b'), item('c'), item('d')]
    store.selectSingle('/a')
    store.toggleSelect('/b', { shiftKey: true } as MouseEvent)
    expect([...store.selectedPaths].sort()).toEqual(['/a', '/b'])
    // The anchor moved to b, so shift-clicking d adds b..d (not a..d).
    store.clearSelection()
    store.selectSingle('/b')
    store.toggleSelect('/d', { shiftKey: true } as MouseEvent)
    expect([...store.selectedPaths].sort()).toEqual(['/b', '/c', '/d'])
  })

  it('adds up the size of what is selected', () => {
    const store = useFileStore()
    store.rawItems = [item('a'), item('b')]
    store.selectAll()
    expect(store.selectedTotalBytes).toBe(2)
  })

  it('folders come first, then the chosen order', () => {
    const store = useFileStore()
    store.rawItems = [
      item('b.txt'),
      { ...item('Zoo'), is_dir: true },
      item('a.txt'),
      { ...item('Alpha'), is_dir: true }
    ]
    store.setSort('name', 'asc')
    expect(store.sortedItems.map((i) => i.name)).toEqual(['Alpha', 'Zoo', 'a.txt', 'b.txt'])
    store.setSort('name', 'desc')
    expect(store.sortedItems.map((i) => i.name)).toEqual(['Zoo', 'Alpha', 'b.txt', 'a.txt'])
  })

  it('sorts names the way a person reads numbers', () => {
    const store = useFileStore()
    store.rawItems = [item('img10.jpg'), item('img2.jpg'), item('img1.jpg')]
    store.setSort('name', 'asc')
    expect(store.sortedItems.map((i) => i.name)).toEqual(['img1.jpg', 'img2.jpg', 'img10.jpg'])
  })

  it('remembers the view and sort choice between visits', () => {
    const store = useFileStore()
    store.setViewMode('grid')
    store.toggleSort('size')
    expect(localStorage.getItem('cloudvault_view_mode')).toBe('grid')
    expect(localStorage.getItem('cloudvault_sort_key')).toBe('size')
    expect(localStorage.getItem('cloudvault_sort_order')).toBe('desc')
    store.toggleSort('size') // same column flips the direction
    expect(store.sortOrder).toBe('asc')
  })
})

describe('clipboard', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.spyOn(api, 'getStats').mockResolvedValue({} as never)
    vi.spyOn(api, 'listFiles').mockResolvedValue([])
  })

  it('copies and pastes without clearing the clipboard (paste again elsewhere)', async () => {
    const copy = vi.spyOn(api, 'copyItems').mockResolvedValue({ success: true, copied: [] })
    const store = useFileStore()
    store.rawItems = [item('a')]
    store.selectAll()
    store.copySelected()
    await store.pasteClipboard('/dest')
    expect(copy).toHaveBeenCalledWith(['/a'], '/dest')
    expect(store.clipboard.op).toBe('copy')
  })

  it('a cut is consumed by the paste', async () => {
    const move = vi.spyOn(api, 'moveItems').mockResolvedValue({ success: true, moved: [] })
    const store = useFileStore()
    store.rawItems = [item('a')]
    store.selectAll()
    store.cutSelected()
    await store.pasteClipboard('/dest')
    expect(move).toHaveBeenCalledWith(['/a'], '/dest')
    expect(store.clipboard).toEqual({ op: null, paths: [] })
  })

  it('pasting with an empty clipboard does nothing', async () => {
    const copy = vi.spyOn(api, 'copyItems')
    await useFileStore().pasteClipboard('/dest')
    expect(copy).not.toHaveBeenCalled()
  })
})

describe('deleting a selection', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.spyOn(api, 'getStats').mockResolvedValue({} as never)
    vi.spyOn(api, 'listFiles').mockResolvedValue([])
  })

  it('reports how many moved and which did not via a single batch call', async () => {
    const batch = vi.spyOn(api, 'batchOps').mockResolvedValue({
      results: [
        { id: '0', ok: true },
        { id: '1', ok: false, error: 'Permission denied' }
      ]
    })
    const store = useFileStore()
    store.rawItems = [item('a'), item('b')]
    store.selectAll()
    const result = await store.deleteSelected()
    expect(batch).toHaveBeenCalledTimes(1)
    expect(batch).toHaveBeenCalledWith([
      { id: '0', op: 'trash', path: '/a' },
      { id: '1', op: 'trash', path: '/b' }
    ])
    expect(result.moved).toBe(1)
    expect(result.failed).toEqual([{ path: '/b', message: 'Permission denied' }])
    expect(store.selectedCount).toBe(0)
  })

  it('does nothing when nothing is selected', async () => {
    const batch = vi.spyOn(api, 'batchOps')
    expect(await useFileStore().deleteSelected()).toEqual({ moved: 0, failed: [] })
    expect(batch).not.toHaveBeenCalled()
  })
})

describe('searching', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.spyOn(api, 'getStats').mockResolvedValue({} as never)
  })

  it('ignores a slow answer for a query the user has moved past', async () => {
    vi.spyOn(api, 'listFiles').mockResolvedValue([])
    const slow = deferred<FileItem[]>()
    const fast = deferred<FileItem[]>()
    vi.spyOn(api, 'searchFiles').mockImplementation((q) => (q === 'ca' ? slow.promise : fast.promise))
    const store = useFileStore()
    const first = store.performServerSearch('ca')
    const second = store.performServerSearch('cat')
    fast.resolve([item('cat.jpg')])
    await second
    slow.resolve([item('cake.jpg'), item('car.jpg')])
    await first
    expect(store.rawItems.map((i) => i.name)).toEqual(['cat.jpg'])
  })

  it('an emptied search box brings the folder back', async () => {
    const list = vi.spyOn(api, 'listFiles').mockResolvedValue([item('all.txt')])
    vi.spyOn(api, 'searchFiles').mockResolvedValue([item('hit.txt')])
    const store = useFileStore()
    await store.fetchDir('/docs')
    await store.performServerSearch('hit')
    expect(store.rawItems.map((i) => i.name)).toEqual(['hit.txt'])
    await store.performServerSearch('')
    expect(store.rawItems.map((i) => i.name)).toEqual(['all.txt'])
    expect(list).toHaveBeenLastCalledWith('/docs', true, expect.any(AbortSignal))
  })

  it('reports a failed search', async () => {
    vi.spyOn(api, 'listFiles').mockResolvedValue([])
    vi.spyOn(api, 'searchFiles').mockRejectedValue(new Error('Search failed'))
    const store = useFileStore()
    await store.performServerSearch('x')
    expect(store.error).toBe('Search failed')
    expect(store.isLoading).toBe(false)
  })
})
