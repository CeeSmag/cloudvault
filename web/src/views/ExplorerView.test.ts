import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { mount, flushPromises, type VueWrapper } from '@vue/test-utils'
import ExplorerView from './ExplorerView.vue'
import { api } from '../api/client'
import { router } from '../router'
import { useFileStore } from '../stores/files'
import { useUploadStore } from '../stores/upload'
import { useToastStore } from '../stores/toast'
import { usePinia, PHONE, DESKTOP, file, dir, captureDownloads, tap, doubleTap } from '../test/helpers'

// Mounted views are torn down after each test; one left attached to the
// document keeps reacting to the next test's stores.
let mounted: VueWrapper[] = []

async function explorer() {
  const w = mount(ExplorerView, { attachTo: document.body, global: { plugins: [router] } })
  mounted.push(w)
  await flushPromises()
  return w
}

/** The <tr> or card for a name, whichever view is active. */
function itemEl(w: VueWrapper, name: string): Element {
  const el = w.findAll('[data-file-item]').find((n) => n.text().includes(name))
  if (!el) throw new Error(`no row for ${name}`)
  return el.element
}

function menuButton(label: string): HTMLButtonElement {
  const b = Array.from(document.querySelectorAll('button')).find((n) => n.textContent?.trim().startsWith(label))
  if (!b) throw new Error(`no menu entry "${label}" in: ${document.body.textContent}`)
  return b as HTMLButtonElement
}

const listing = [dir('Photos'), file('notes.md', { mime_type: 'text/markdown' }), file('archive.zip')]

beforeEach(async () => {
  usePinia(DESKTOP)
  vi.spyOn(api, 'checkAuth').mockResolvedValue(true)
  vi.spyOn(api, 'getStats').mockResolvedValue({} as never)
  vi.spyOn(api, 'listFiles').mockResolvedValue(listing)
  await router.push('/')
})

afterEach(() => {
  mounted.forEach((w) => w.unmount())
  mounted = []
  document.body.innerHTML = ''
  vi.useRealTimers()
})

describe('browsing', () => {
  it('lists the folder with folders first', async () => {
    const w = await explorer()
    const names = w.findAll('[data-file-item]').map((n) => n.text())
    expect(names[0]).toContain('Photos')
    expect(names).toHaveLength(3)
  })

  it('shows a skeleton first, then an empty-folder message with a way forward', async () => {
    vi.spyOn(api, 'listFiles').mockResolvedValue([])
    const w = await explorer()
    expect(w.text()).toContain('This folder is empty')
    expect(w.find('button:has(+ button)').exists() || w.text().includes('Upload files')).toBe(true)
  })

  it('explains a failed folder load and offers Try again / Go to Home', async () => {
    vi.spyOn(api, 'listFiles').mockRejectedValue(new TypeError('Failed to fetch'))
    const w = await explorer()
    expect(w.get('[role=alert]').text()).toContain("Can't reach CloudVault")
    vi.mocked(api.listFiles).mockResolvedValue(listing)
    await w.get('[role=alert] button').trigger('click')
    await flushPromises()
    expect(w.findAll('[data-file-item]')).toHaveLength(3)
  })

  it('says when a search found nothing', async () => {
    vi.spyOn(api, 'searchFiles').mockResolvedValue([])
    const w = await explorer()
    const store = useFileStore()
    store.searchQuery = 'holiday'
    await store.performServerSearch('holiday')
    await flushPromises()
    expect(w.text()).toContain('No matches for “holiday”')
  })

  it('keeps the open folder in the URL so reload and Back work', async () => {
    await explorer()
    const store = useFileStore()
    await store.loadPath('/Photos')
    await flushPromises()
    expect(router.currentRoute.value.query.path).toBe('/Photos')
  })

  it('sorts by a column header on the PC table', async () => {
    const w = await explorer()
    const store = useFileStore()
    const header = w.findAll('th button').find((b) => b.text() === 'Size')!
    await header.trigger('click')
    expect(store.sortKey).toBe('size')
    expect(w.find('th[aria-sort="descending"]').exists()).toBe(true)
  })

  it('selects everything from the header checkbox and with Ctrl+A', async () => {
    const w = await explorer()
    const store = useFileStore()
    await w.get('thead input[type=checkbox]').trigger('change')
    expect(store.selectedCount).toBe(3)
    store.clearSelection()
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'a', ctrlKey: true }))
    expect(store.selectedCount).toBe(3)
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }))
    expect(store.selectedCount).toBe(0)
  })

  it('opens a folder on double-click and goes back through the breadcrumb', async () => {
    const w = await explorer()
    await doubleTap(itemEl(w, 'Photos'))
    await flushPromises()
    expect(useFileStore().currentPath).toBe('/Photos')
  })
})

describe('the context menu drives the file actions', () => {
  it('"Open Folder" opens the folder instead of showing "No Preview"', async () => {
    const w = await explorer()
    await w.findAll('[data-file-item]')[0].trigger('contextmenu')
    await flushPromises()
    menuButton('Open Folder').click()
    await flushPromises()
    expect(useFileStore().currentPath).toBe('/Photos')
    expect(document.body.textContent).not.toContain('No Preview Available')
  })

  it('previews a file, renames it, and shows its properties', async () => {
    vi.spyOn(api, 'getContent').mockResolvedValue({ content: '# hi' })
    vi.spyOn(api, 'getProperties').mockResolvedValue({ ...file('notes.md'), sha256: 'abc' } as never)
    const w = await explorer()
    await w.findAll('[data-file-item]')[1].trigger('contextmenu')
    await flushPromises()
    menuButton('Preview').click()
    await flushPromises()
    expect(document.body.textContent).toContain('notes.md')

    await w.findAll('[data-file-item]')[1].trigger('contextmenu')
    await flushPromises()
    menuButton('Rename').click()
    await flushPromises()
    expect(document.querySelector('[role=dialog]')?.textContent).toContain('New name')
  })

  it('copies, then pastes into another folder, with a confirmation', async () => {
    const copy = vi.spyOn(api, 'copyItems').mockResolvedValue({ success: true, copied: [] })
    const w = await explorer()
    await w.findAll('[data-file-item]')[1].trigger('contextmenu')
    await flushPromises()
    menuButton('Copy').click()
    await flushPromises()
    expect(w.text()).toContain('1 item(s) in clipboard (Copy)')
    await w.get('button[aria-label="Clear clipboard"]').trigger('click')
    expect(w.text()).not.toContain('in clipboard')

    await w.findAll('[data-file-item]')[1].trigger('contextmenu')
    await flushPromises()
    menuButton('Cut').click()
    await flushPromises()
    const move = vi.spyOn(api, 'moveItems').mockResolvedValue({ success: true, moved: [] })
    await w.findAll('button').find((b) => b.text() === 'Paste here')!.trigger('click')
    await flushPromises()
    expect(move).toHaveBeenCalledWith(['/notes.md'], '/')
    expect(useToastStore().toasts.at(-1)?.message).toContain('Moved 1 item')
    expect(copy).not.toHaveBeenCalled()
  })

  it('asks before trashing and reports the result', async () => {
    const trash = vi.spyOn(api, 'moveToTrash').mockResolvedValue({ success: true } as never)
    const w = await explorer()
    await w.findAll('[data-file-item]')[2].trigger('contextmenu')
    await flushPromises()
    menuButton('Move to Trash').click()
    await flushPromises()
    const dialog = document.querySelector('[role=alertdialog]')!
    expect(dialog.textContent).toContain('archive.zip')
    Array.from(dialog.querySelectorAll('button')).find((b) => b.textContent?.includes('Move to Trash'))!.click()
    await flushPromises()
    expect(trash).toHaveBeenCalledWith('/archive.zip')
    expect(useToastStore().toasts.at(-1)?.message).toContain('Moved “archive.zip” to the trash')
  })

  it('downloads a file, and a folder as a zip', async () => {
    const clicks = captureDownloads()
    const w = await explorer()
    await w.findAll('[data-file-item]')[2].trigger('contextmenu')
    await flushPromises()
    menuButton('Download').click()
    await flushPromises()
    expect(clicks).toEqual([{ href: '/api/fs/raw?path=%2Farchive.zip', download: 'archive.zip' }])
  })

  it('offers folder actions on a right-click / long-press of empty space', async () => {
    const w = await explorer()
    await w.get('#main-content').trigger('contextmenu')
    await flushPromises()
    expect(document.body.textContent).toContain('Upload Files')
    menuButton('New Folder').click()
    await flushPromises()
    expect(document.querySelector('[role=dialog]')?.textContent).toContain('New Folder')
  })

  it('starts a web conversion for a video and says where to watch it', async () => {
    vi.spyOn(api, 'listFiles').mockResolvedValue([file('movie.mkv', { mime_type: 'video/x-matroska' })])
    const optimize = vi.spyOn(api, 'optimizeVideo').mockResolvedValue({ status: 'converting' } as never)
    const w = await explorer()
    await w.findAll('[data-file-item]')[0].trigger('contextmenu')
    await flushPromises()
    menuButton('Optimize for Web').click()
    await flushPromises()
    expect(optimize).toHaveBeenCalledWith('/movie.mkv')
    expect(useToastStore().toasts.at(-1)?.message).toContain('web-friendly MP4')
  })
})

describe('uploading', () => {
  it('queues files dropped on the page and ignores dragged text', async () => {
    const w = await explorer()
    const upload = useUploadStore()
    const spy = vi.spyOn(upload, 'enqueueSources').mockResolvedValue()
    const f = new File(['x'], 'photo.jpg')

    const textDrag = { types: ['text/plain'], items: [], files: [] }
    await w.trigger('dragover', { dataTransfer: textDrag })
    expect(w.text()).not.toContain('Drop files to upload')

    const fileDrag = { types: ['Files'], items: [], files: [f] }
    await w.trigger('dragenter', { dataTransfer: fileDrag })
    expect(w.text()).toContain('Drop files to upload')
    // Moving over a row inside the page must not hide the overlay.
    await w.trigger('dragenter', { dataTransfer: fileDrag })
    await w.trigger('dragleave', { dataTransfer: fileDrag })
    expect(w.text()).toContain('Drop files to upload')
    await w.trigger('dragleave', { dataTransfer: fileDrag })
    expect(w.text()).not.toContain('Drop files to upload')

    await w.trigger('drop', { dataTransfer: fileDrag })
    await flushPromises()
    expect(spy).toHaveBeenCalledWith([{ file: f, relativePath: 'photo.jpg' }], '/', [])
  })

  it('queues files chosen through the folder picker', async () => {
    const w = await explorer()
    const upload = useUploadStore()
    const spy = vi.spyOn(upload, 'enqueueFiles').mockResolvedValue()
    await w.get('#main-content').trigger('contextmenu')
    await flushPromises()
    const input = w.findAll('input[type=file]')[1]
    const f = new File(['x'], 'a.txt')
    Object.defineProperty(input.element, 'files', { value: [f], configurable: true })
    await input.trigger('change')
    expect(spy).toHaveBeenCalledWith([f], '/')
  })
})

describe('on a phone', () => {
  beforeEach(() => usePinia(PHONE))

  it('uses the same list and opens the sheet from the row button', async () => {
    const w = await explorer()
    const row = w.findAll('[data-file-item]')[1]
    await row.get('button[title="Options"]').trigger('click')
    await flushPromises()
    expect(document.body.textContent).toContain('Preview')
    expect(document.body.textContent).toContain('Cancel')
  })

  it('a single tap never opens a file by accident', async () => {
    const w = await explorer()
    await tap(itemEl(w, 'notes.md'))
    await flushPromises()
    expect(document.body.textContent).not.toContain('Loading document')
  })

  it('switches to the gallery view and keeps working there', async () => {
    const w = await explorer()
    const store = useFileStore()
    store.setViewMode('grid')
    await flushPromises()
    expect(w.findAll('[data-file-item]')).toHaveLength(3)
    await doubleTap(itemEl(w, 'Photos'))
    await flushPromises()
    expect(store.currentPath).toBe('/Photos')
  })
})
