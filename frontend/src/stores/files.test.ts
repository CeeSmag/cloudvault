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
