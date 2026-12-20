import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { setActivePinia, createPinia } from 'pinia'
import BatchActionBar from './BatchActionBar.vue'
import { api } from '../../api/client'
import { useFileStore } from '../../stores/files'
import { useUploadStore } from '../../stores/upload'
import { useToastStore } from '../../stores/toast'
import type { FileItem } from '../../types'

const item = (name: string, is_dir = false): FileItem => ({
  name, path: '/' + name, is_dir, size: 10, mime_type: '', created_at: 0, modified_at: 0, permissions: ''
})

function dialogButton(label: string): HTMLButtonElement {
  const b = Array.from(document.querySelectorAll('[role=alertdialog] button')).find((n) =>
    n.textContent?.trim().startsWith(label)
  )
  if (!b) throw new Error(`no button "${label}"`)
  return b as HTMLButtonElement
}

describe('selection download options', () => {
  let clicked: { href: string; download: string }[]
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.useFakeTimers()
    clicked = []
    vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(function (this: HTMLAnchorElement) {
      clicked.push({ href: this.getAttribute('href') || '', download: this.download })
    })
  })
  afterEach(() => vi.useRealTimers())

  it('only files: offers normal Download (each file) and Zip', () => {
    const store = useFileStore()
    store.rawItems = [item('a.jpg'), item('b.pdf')]
    store.selectAll()
    const w = mount(BatchActionBar)
    expect(w.find('[aria-label="Download selection as one zip file"]').exists()).toBe(true)
    w.get('[aria-label="Download selected files"]').trigger('click')
    vi.advanceTimersByTime(2000)
    expect(clicked).toEqual([
      { href: '/api/fs/raw?path=%2Fa.jpg', download: 'a.jpg' },
      { href: '/api/fs/raw?path=%2Fb.pdf', download: 'b.pdf' }
    ])
  })

  it('a single file also offers both, and Zip really zips it', () => {
    const store = useFileStore()
    store.rawItems = [item('a.jpg'), item('b.pdf')]
    store.selectSingle('/a.jpg')
    const w = mount(BatchActionBar)
    expect(w.find('[aria-label="Download selected files"]').exists()).toBe(true)
    w.get('[aria-label="Download selection as one zip file"]').trigger('click')
    expect(clicked).toEqual([{ href: '/api/fs/download?paths=%2Fa.jpg&zip=1', download: '' }])
  })

  it('folders, or files and folders: Zip only', () => {
    const store = useFileStore()
    store.rawItems = [item('a.jpg'), item('Docs', true)]
    store.selectAll()
    let w = mount(BatchActionBar)
    expect(w.find('[aria-label="Download selected files"]').exists()).toBe(false)
    w.get('[aria-label="Download selection as one zip file"]').trigger('click')
    expect(clicked).toEqual([{ href: '/api/fs/download?paths=%2FDocs&paths=%2Fa.jpg&zip=1', download: '' }])
    w.unmount()
    store.clearSelection()
    store.selectSingle('/Docs')
    w = mount(BatchActionBar)
    expect(w.find('[aria-label="Download selected files"]').exists()).toBe(false)
    expect(w.find('[aria-label="Download selection as one zip file"]').exists()).toBe(true)
  })
})

describe('selection actions', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.spyOn(api, 'listFiles').mockResolvedValue([])
    vi.spyOn(api, 'getStats').mockResolvedValue({} as never)
  })
  afterEach(() => {
    document.body.innerHTML = ''
  })

  it('shows how many items are selected and how big they are', () => {
    const store = useFileStore()
    store.rawItems = [item('a.jpg'), item('b.pdf')]
    store.selectAll()
    const w = mount(BatchActionBar)
    expect(w.text()).toContain('2')
    expect(w.text()).toContain('20 B')
  })

  it('copies and cuts, saying where to paste', async () => {
    const store = useFileStore()
    store.rawItems = [item('a.jpg')]
    store.selectAll()
    const w = mount(BatchActionBar, { attachTo: document.body })
    await w.get('button[title="Copy"]').trigger('click')
    expect(store.clipboard).toEqual({ op: 'copy', paths: ['/a.jpg'] })
    expect(useToastStore().toasts.at(-1)?.message).toContain('1 item copied')
    await w.get('button[title="Cut"]').trigger('click')
    expect(store.clipboard.op).toBe('cut')
    expect(useToastStore().toasts.at(-1)?.message).toContain('1 item cut')
  })

  it('asks before trashing the whole selection, and reports the result', async () => {
    const batch = vi.spyOn(api, 'batchOps').mockResolvedValue({
      results: [
        { id: '0', ok: true },
        { id: '1', ok: true }
      ]
    })
    const store = useFileStore()
    store.rawItems = [item('a.jpg'), item('b.pdf')]
    store.selectAll()
    const w = mount(BatchActionBar, { attachTo: document.body })
    await w.get('button[aria-label="Move selection to Trash"]').trigger('click')
    await flushPromises()
    expect(document.querySelector('[role=alertdialog]')!.textContent).toContain('Move 2 selected items')
    expect(batch).not.toHaveBeenCalled()
    dialogButton('Move to Trash').click()
    await flushPromises()
    expect(batch).toHaveBeenCalledTimes(1)
    expect(batch).toHaveBeenCalledWith([
      { id: '0', op: 'trash', path: '/a.jpg' },
      { id: '1', op: 'trash', path: '/b.pdf' }
    ])
    expect(useToastStore().toasts.at(-1)?.message).toBe('Moved 2 items to the trash')
  })

  it('can be backed out of', async () => {
    const batch = vi.spyOn(api, 'batchOps')
    const store = useFileStore()
    store.rawItems = [item('a.jpg')]
    store.selectAll()
    const w = mount(BatchActionBar, { attachTo: document.body })
    await w.get('button[aria-label="Move selection to Trash"]').trigger('click')
    await flushPromises()
    dialogButton('Cancel').click()
    await flushPromises()
    expect(batch).not.toHaveBeenCalled()
    expect(store.selectedCount).toBe(1)
  })

  it('names the files it could not trash instead of stopping silently', async () => {
    const batch = vi.spyOn(api, 'batchOps').mockResolvedValue({
      results: [
        { id: '0', ok: true },
        { id: '1', ok: false, error: 'Permission denied' },
        { id: '2', ok: true }
      ]
    })
    const store = useFileStore()
    store.rawItems = [item('a.jpg'), item('b.pdf'), item('c.txt')]
    store.selectAll()
    const w = mount(BatchActionBar, { attachTo: document.body })
    await w.get('button[aria-label="Move selection to Trash"]').trigger('click')
    await flushPromises()
    dialogButton('Move to Trash').click()
    await flushPromises()
    // All three were sent in one batch call, not stopped at the first failure.
    expect(batch).toHaveBeenCalledTimes(1)
    const toast = useToastStore().toasts.at(-1)!
    expect(toast.kind).toBe('error')
    expect(toast.message).toBe('Moved 2 items to the trash; 1 could not be moved.')
  })

  it('clears the selection', async () => {
    const store = useFileStore()
    store.rawItems = [item('a.jpg')]
    store.selectAll()
    const w = mount(BatchActionBar)
    await w.get('button[title="Deselect"]').trigger('click')
    expect(store.selectedCount).toBe(0)
  })

  it('moves out of the way of the upload window on a phone', async () => {
    const store = useFileStore()
    store.rawItems = [item('a.jpg')]
    store.selectAll()
    const upload = useUploadStore()
    const w = mount(BatchActionBar)
    expect(w.get('.fixed').classes().join(' ')).toContain('bottom-[max(1rem,env(safe-area-inset-bottom))]')
    upload.isVisible = true
    await w.vm.$nextTick()
    const classes = w.get('.fixed').classes().join(' ')
    expect(classes).toContain('top-[calc(env(safe-area-inset-top)+3.75rem)]')
    expect(classes).toContain('sm:bottom-[max(1rem,env(safe-area-inset-bottom))]')
  })
})
