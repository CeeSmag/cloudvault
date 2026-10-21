import { describe, it, expect, vi, beforeEach } from 'vitest'
import { setActivePinia, createPinia } from 'pinia'
import { flushPromises } from '@vue/test-utils'
import { api, ApiError } from '../api/client'
import { useUploadStore } from './upload'
import { useFileStore } from './files'
import type { FileItem } from '../types'

const sent: { path: string; name: string }[] = []
const requests: string[][] = []
function src(rel: string) {
  return { file: new File(['data'], rel.split('/').pop()!), relativePath: rel }
}

describe('folder uploads keep their structure', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    sent.length = 0
    requests.length = 0
    vi.spyOn(api, 'uploadFiles').mockImplementation((files: File[], path: string) => {
      requests.push(files.map((f) => f.name))
      for (const f of files) sent.push({ path, name: f.name })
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
    expect(sent).toHaveLength(3)
    expect(sent).toEqual(expect.arrayContaining([
      { path: '/Backups/Proj', name: 'main.go' },
      { path: '/Backups/Proj/.git', name: 'HEAD' },
      { path: '/Backups/Proj/.git/objects/ab', name: 'cdef' }
    ]))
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
    expect(sent.map((s) => s.path).sort()).toEqual(['/Proj (1)', '/Proj (1)/sub'])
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

describe('upload speed and cancelling', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.spyOn(api, 'listFiles').mockResolvedValue([])
    vi.spyOn(api, 'getStats').mockResolvedValue({} as never)
  })

  it('batches many small files for the same folder into few requests', async () => {
    const calls: number[] = []
    vi.spyOn(api, 'uploadFiles').mockImplementation((files: File[]) => {
      calls.push(files.length)
      return { promise: Promise.resolve({ success: true }), abort: () => {} }
    })
    const store = useUploadStore()
    const sources = Array.from({ length: 100 }, (_, i) => src(`Proj/.git/objects/ab/obj${i}`))
    await store.enqueueSources(sources, '/')
    await flushPromises()
    expect(calls.reduce((a, b) => a + b, 0)).toBe(100)
    expect(calls.length).toBeLessThanOrEqual(5) // was 100 sequential requests
    expect(store.completedCount).toBe(100)
  })

  it('uploads large files in parallel (up to 4 at once)', async () => {
    let inFlight = 0
    let peak = 0
    const releases: (() => void)[] = []
    vi.spyOn(api, 'uploadFiles').mockImplementation(() => {
      inFlight++
      peak = Math.max(peak, inFlight)
      const promise = new Promise<{ success: boolean }>((resolve) => releases.push(() => { inFlight--; resolve({ success: true }) }))
      return { promise, abort: () => {} }
    })
    const store = useUploadStore()
    const big = (n: number) => ({ file: new File([new Uint8Array(3 * 1024 * 1024)], `big${n}.mov`), relativePath: `big${n}.mov` })
    await store.enqueueSources([1, 2, 3, 4, 5, 6].map(big), '/')
    await flushPromises()
    expect(peak).toBe(4)
    while (releases.length) { releases.shift()!(); await flushPromises() }
    expect(store.completedCount).toBe(6)
  })

  it('uses max_upload_workers from system stats when available', async () => {
    let inFlight = 0
    let peak = 0
    const releases: (() => void)[] = []
    vi.spyOn(api, 'uploadFiles').mockImplementation(() => {
      inFlight++
      peak = Math.max(peak, inFlight)
      const promise = new Promise<{ success: boolean }>((resolve) => releases.push(() => { inFlight--; resolve({ success: true }) }))
      return { promise, abort: () => {} }
    })
    vi.spyOn(api, 'getStats').mockResolvedValue({ upload_workers: 6 } as never)
    const { useSystemStore } = await import('./system')
    const system = useSystemStore()
    await system.fetchStats()
    const store = useUploadStore()
    const big = (n: number) => ({ file: new File([new Uint8Array(3 * 1024 * 1024)], `dyn${n}.mov`), relativePath: `dyn${n}.mov` })
    await store.enqueueSources([1, 2, 3, 4, 5, 6, 7].map(big), '/')
    await flushPromises()
    expect(peak).toBe(6)
    while (releases.length) { releases.shift()!(); await flushPromises() }
    expect(store.completedCount).toBe(7)
  })

  it('cancel all stops in-flight and waiting uploads', async () => {
    const aborts: (() => void)[] = []
    vi.spyOn(api, 'uploadFiles').mockImplementation(() => {
      let reject!: (e: unknown) => void
      const promise = new Promise<{ success: boolean }>((_, rj) => (reject = rj))
      const abort = () => reject(new ApiError('Upload aborted by user', 0))
      aborts.push(abort)
      return { promise, abort }
    })
    const store = useUploadStore()
    const big = (n: number) => ({ file: new File([new Uint8Array(3 * 1024 * 1024)], `v${n}.mp4`), relativePath: `v${n}.mp4` })
    await store.enqueueSources([1, 2, 3, 4, 5, 6, 7, 8].map(big), '/')
    await flushPromises()
    store.abortAll()
    await flushPromises()
    expect(store.isUploading).toBe(false)
    expect(store.queue.every((t) => t.status === 'failed' && t.error === 'Cancelled')).toBe(true)
    expect(aborts.length).toBe(4) // only the 4 in flight were ever started
  })

  it('cancelling one file in a batch retries the others', async () => {
    let first = true
    vi.spyOn(api, 'uploadFiles').mockImplementation(() => {
      if (first) {
        first = false
        let reject!: (e: unknown) => void
        const promise = new Promise<{ success: boolean }>((_, rj) => (reject = rj))
        return { promise, abort: () => reject(new ApiError('Upload aborted by user', 0)) }
      }
      return { promise: Promise.resolve({ success: true }), abort: () => {} }
    })
    const store = useUploadStore()
    await store.enqueueSources([src('a.txt'), src('b.txt'), src('c.txt')], '/')
    await flushPromises()
    store.abortTask(store.queue[1].id)
    await flushPromises()
    expect(store.queue.map((t) => t.status)).toEqual(['completed', 'failed', 'completed'])
  })
})

describe('pause and resume', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.spyOn(api, 'listFiles').mockResolvedValue([])
    vi.spyOn(api, 'getStats').mockResolvedValue({} as never)
  })

  it('pause stops new uploads and returns in-flight files to the queue; resume finishes them', async () => {
    let hold = true
    const started: string[] = []
    vi.spyOn(api, 'uploadFiles').mockImplementation((files: File[]) => {
      started.push(files[0].name)
      if (!hold) return { promise: Promise.resolve({ success: true }), abort: () => {} }
      let reject!: (e: unknown) => void
      const promise = new Promise<{ success: boolean }>((_, rj) => (reject = rj))
      return { promise, abort: () => reject(new ApiError('Upload aborted by user', 0)) }
    })
    const store = useUploadStore()
    const big = (n: number) => ({ file: new File([new Uint8Array(3 * 1024 * 1024)], `v${n}.mp4`), relativePath: `v${n}.mp4` })
    await store.enqueueSources([1, 2, 3, 4, 5, 6].map(big), '/')
    await flushPromises()
    expect(started).toHaveLength(4)

    store.pause()
    await flushPromises()
    expect(store.isPaused).toBe(true)
    expect(store.isUploading).toBe(false)
    expect(store.queue.every((t) => t.status === 'pending')).toBe(true) // nothing lost, nothing cancelled

    // Files added while paused wait too.
    await store.enqueueSources([big(7)], '/')
    await flushPromises()
    expect(started).toHaveLength(4)

    hold = false
    store.resume()
    await flushPromises()
    expect(store.completedCount).toBe(7)
    expect(store.isPaused).toBe(false)
  })

  it('cancel all while paused clears the queue and the paused state', async () => {
    vi.spyOn(api, 'uploadFiles').mockImplementation(() => ({ promise: new Promise(() => {}), abort: () => {} }))
    const store = useUploadStore()
    store.pause()
    await store.enqueueSources([src('a.txt')], '/')
    store.abortAll()
    expect(store.isPaused).toBe(false)
    expect(store.queue[0].status).toBe('failed')
  })
})

describe('uploads respect what the server has room for', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    sent.length = 0
    vi.spyOn(api, 'uploadFiles').mockImplementation((files: File[], path: string) => {
      for (const f of files) sent.push({ path, name: f.name })
      return { promise: Promise.resolve({ success: true }), abort: () => {} }
    })
    vi.spyOn(api, 'listFiles').mockResolvedValue([])
    vi.spyOn(api, 'createFolder').mockResolvedValue({ success: true, path: '' })
  })

  function stats(available: number, reserve: number, limit = 0) {
    vi.spyOn(api, 'getStats').mockResolvedValue({
      upload_available_bytes: available,
      disk_reserve_bytes: reserve,
      storage_mode: limit > 0 ? 'limit' : 'max',
      storage_limit_bytes: limit
    } as never)
  }

  function bigSrc(name: string, size: number) {
    return { file: new File([new Uint8Array(size)], name), relativePath: name }
  }

  it('fails a file larger than the free space without sending it', async () => {
    stats(1024, 10 * 1024)
    const store = useUploadStore()
    await store.enqueueSources([bigSrc('huge.bin', 4096)], '/')
    await flushPromises()
    expect(sent).toHaveLength(0)
    expect(store.queue[0].status).toBe('failed')
    expect(store.queue[0].error).toContain('Not enough space')
    expect(store.queue[0].error).toContain('kept for the system')
  })

  it('says the storage is full when the storage limit is reached', async () => {
    stats(0, 10 * 1024, 20 * 1024 ** 3)
    const store = useUploadStore()
    await store.enqueueSources([bigSrc('any.bin', 4096)], '/')
    await flushPromises()
    expect(sent).toHaveLength(0)
    expect(store.queue[0].error).toContain('Storage is full')
    expect(store.queue[0].error).toContain('20 GB storage limit')
  })

  it('names the storage limit when a file does not fit under it', async () => {
    stats(1024, 10 * 1024, 20 * 1024 ** 3)
    const store = useUploadStore()
    await store.enqueueSources([bigSrc('big.bin', 4096)], '/')
    await flushPromises()
    expect(store.queue[0].error).toContain('Not enough space')
    expect(store.queue[0].error).toContain('under the 20 GB storage limit')
  })

  it('uploads a file that fits in the free space', async () => {
    stats(1 << 20, 10 * 1024)
    const store = useUploadStore()
    await store.enqueueSources([bigSrc('fits.bin', 4096)], '/')
    await flushPromises()
    expect(sent).toEqual([{ path: '/', name: 'fits.bin' }])
    expect(store.queue[0].status).toBe('completed')
  })

  it('uploads normally when the server does not report its free space', async () => {
    vi.spyOn(api, 'getStats').mockRejectedValue(new Error('offline'))
    const store = useUploadStore()
    await store.enqueueSources([bigSrc('any.bin', 4096)], '/')
    await flushPromises()
    expect(sent).toEqual([{ path: '/', name: 'any.bin' }])
  })
})
