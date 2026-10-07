import { describe, it, expect, vi, beforeEach } from 'vitest'
import { setActivePinia, createPinia } from 'pinia'
import { flushPromises } from '@vue/test-utils'
import { api } from '../api/client'
import { useUploadStore } from './upload'
import { useFileStore } from './files'
import type { FileItem } from '../types'

const sent: { path: string; name: string }[] = []
function src(rel: string) {
  return { file: new File(['data'], rel.split('/').pop()!), relativePath: rel }
}

describe('folder uploads keep their structure', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    sent.length = 0
    vi.spyOn(api, 'uploadFile').mockImplementation((file: File, path: string) => {
      sent.push({ path, name: file.name })
      return { promise: Promise.resolve({ success: true }), abort: () => {} }
    })
    vi.spyOn(api, 'listFiles').mockResolvedValue([])
    vi.spyOn(api, 'getStats').mockResolvedValue({} as never)
    vi.spyOn(api, 'createFolder').mockResolvedValue({ success: true, path: '' })
  })

  it('uploads each file into its own subfolder (it used to flatten everything)', async () => {
    const store = useUploadStore()
    useFileStore().currentPath = '/Backups'
    await store.enqueueSources([src('Proj/main.go'), src('Proj/.git/objects/ab/cdef'), src('Proj/.git/HEAD')], '/Backups')
    await flushPromises()
    expect(sent).toEqual([
      { path: '/Backups/Proj', name: 'main.go' },
      { path: '/Backups/Proj/.git/objects/ab', name: 'cdef' },
      { path: '/Backups/Proj/.git', name: 'HEAD' }
    ])
  })

  it('asks once for a clashing folder; "keep both" uploads into "Name (1)"', async () => {
    const store = useUploadStore()
    const files = useFileStore()
    files.currentPath = '/'
    files.rawItems = [{ name: 'Proj', path: '/Proj', is_dir: true } as FileItem]
    const p = store.enqueueSources([src('Proj/a.txt'), src('Proj/sub/b.txt')], '/')
    await flushPromises()
    expect(store.activeConflict?.item.isFolder).toBe(true)
    expect(store.activeConflict?.item.fileCount).toBe(2)
    store.activeConflict!.resolve('rename', false)
    await p
    await flushPromises()
    expect(sent.map((s) => s.path)).toEqual(['/Proj (1)', '/Proj (1)/sub'])
  })

  it('"skip" leaves the existing folder alone', async () => {
    const store = useUploadStore()
    const files = useFileStore()
    files.rawItems = [{ name: 'Proj', path: '/Proj', is_dir: true } as FileItem]
    const p = store.enqueueSources([src('Proj/a.txt'), src('other.txt')], '/')
    await flushPromises()
    store.activeConflict!.resolve('skip', false)
    await p
    await flushPromises()
    expect(sent).toEqual([{ path: '/', name: 'other.txt' }])
  })

  it('creates empty folders from a drop', async () => {
    const store = useUploadStore()
    await store.enqueueSources([src('Proj/a.txt')], '/Docs', ['Proj/empty'])
    expect(api.createFolder).toHaveBeenCalledWith('/Docs/Proj', 'empty')
  })
})
