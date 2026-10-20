import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import UploadHUD from './UploadHUD.vue'
import ConflictModal from './ConflictModal.vue'
import { useUploadStore } from '../../stores/upload'
import { usePinia, PHONE, DESKTOP, file } from '../../test/helpers'
import type { UploadTask } from '../../types'

function task(name: string, extra: Partial<UploadTask> = {}): UploadTask {
  return {
    id: name,
    name,
    file: new File(['x'], name),
    path: '/',
    totalBytes: 1000,
    sentBytes: 0,
    status: 'pending',
    progress: 0,
    ...extra
  }
}

afterEach(() => {
  document.body.innerHTML = ''
})

describe('UploadHUD', () => {
  beforeEach(() => usePinia(PHONE))

  it('stays hidden until there is something to show', () => {
    expect(mount(UploadHUD).find('section').exists()).toBe(false)
  })

  it('reports progress, speed and what is left', async () => {
    const store = useUploadStore()
    store.isVisible = true
    store.isUploading = true
    store.queue = [task('a.jpg', { status: 'uploading', sentBytes: 500, progress: 50 }), task('b.jpg')]
    store.speed = 1024 * 1024
    store.eta = 90
    const w = mount(UploadHUD)
    await flushPromises()
    expect(w.text()).toContain('Uploading (0/2)')
    expect(w.text()).toContain('1 MB/s')
    expect(w.text()).toContain('1m 30s left')
    expect(w.get('[role=progressbar]').attributes('aria-valuenow')).toBe('25')
  })

  it('pauses, resumes and cancels everything', async () => {
    const store = useUploadStore()
    store.isVisible = true
    store.queue = [task('a.jpg', { status: 'uploading' })]
    const pause = vi.spyOn(store, 'pause')
    const resume = vi.spyOn(store, 'resume')
    const abortAll = vi.spyOn(store, 'abortAll')
    const w = mount(UploadHUD)
    await w.findAll('button').find((b) => b.text() === 'Pause')!.trigger('click')
    expect(pause).toHaveBeenCalled()
    store.isPaused = true
    await w.vm.$nextTick()
    expect(w.text()).toContain('Paused (0/1)')
    expect(w.text()).toContain('will start over when you resume')
    await w.findAll('button').find((b) => b.text() === 'Resume')!.trigger('click')
    expect(resume).toHaveBeenCalled()
    await w.findAll('button').find((b) => b.text() === 'Cancel all')!.trigger('click')
    expect(abortAll).toHaveBeenCalled()
  })

  it('cancels a single file and lists the failures with their reason', async () => {
    const store = useUploadStore()
    store.isVisible = true
    store.queue = [task('a.jpg', { status: 'uploading' }), task('big.iso', { status: 'failed', error: 'Not enough space (9 GB)' })]
    const abortTask = vi.spyOn(store, 'abortTask')
    const w = mount(UploadHUD)
    expect(w.text()).toContain('Not enough space (9 GB)')
    await w.get('button[aria-label="Cancel a.jpg"]').trigger('click')
    expect(abortTask).toHaveBeenCalledWith('a.jpg')
  })

  it('can only be closed once the work is done, and clears the list', async () => {
    const store = useUploadStore()
    store.isVisible = true
    store.queue = [task('a.jpg', { status: 'uploading' })]
    const w = mount(UploadHUD)
    expect(w.find('button[aria-label="Close upload window"]').exists()).toBe(false)
    store.queue = [task('a.jpg', { status: 'completed', progress: 100, sentBytes: 1000 })]
    await w.vm.$nextTick()
    expect(w.text()).toContain('Uploads finished')
    await w.get('button[aria-label="Close upload window"]').trigger('click')
    expect(store.isVisible).toBe(false)
  })

  it('collapses the file list, which is tall on a phone', async () => {
    const store = useUploadStore()
    store.isVisible = true
    store.queue = [task('a.jpg')]
    const w = mount(UploadHUD)
    expect(w.find('ul').exists()).toBe(true)
    await w.get('button[aria-label="Hide file list"]').trigger('click')
    expect(w.find('ul').exists()).toBe(false)
  })

  it('shows at most 100 rows so a huge folder stays responsive', () => {
    const store = useUploadStore()
    store.isVisible = true
    store.queue = Array.from({ length: 250 }, (_, i) => task(`f${i}.txt`))
    const w = mount(UploadHUD)
    expect(w.findAll('li').length).toBe(101) // 100 rows + the "more files" line
    expect(w.text()).toContain('+ 150 more files')
  })

  it('has big enough buttons for a finger', () => {
    const store = useUploadStore()
    store.isVisible = true
    store.queue = [task('a.jpg', { status: 'uploading' })]
    const w = mount(UploadHUD)
    expect(w.get('button[aria-label="Hide file list"]').classes()).toContain('w-11')
    expect(w.findAll('button').find((b) => b.text() === 'Pause')!.classes()).toContain('min-h-11')
  })
})

describe('ConflictModal', () => {
  beforeEach(() => usePinia(DESKTOP))

  function conflict(isFolder = false) {
    const store = useUploadStore()
    const resolve = vi.fn()
    store.activeConflict = {
      item: {
        isFolder,
        fileCount: isFolder ? 4 : undefined,
        file: new File(['x'], 'photo.jpg'),
        targetPath: '/',
        name: isFolder ? 'Album' : 'photo.jpg',
        size: 2048,
        lastModified: 1_700_000_000_000,
        existingItem: file('photo.jpg', { size: 1024 })
      },
      remainingCount: 3,
      resolve
    }
    return { w: mount(ConflictModal, { attachTo: document.body }), resolve, store }
  }

  it('compares the two files and offers overwrite, keep both and skip', async () => {
    const { resolve } = conflict()
    const dialog = document.querySelector('[role=alertdialog]')!
    expect(dialog.textContent).toContain('photo.jpg')
    expect(dialog.textContent).toContain('1 KB') // what is in the vault
    expect(dialog.textContent).toContain('2 KB') // what is being uploaded
    const buttons = Array.from(dialog.querySelectorAll('button'))
    buttons.find((b) => b.textContent?.includes('Overwrite'))!.click()
    expect(resolve).toHaveBeenCalledWith('overwrite', false)
  })

  it('can apply the choice to every remaining clash', async () => {
    const { resolve } = conflict()
    const dialog = document.querySelector('[role=alertdialog]')!
    expect(dialog.textContent).toContain('Apply to all remaining conflicts (3 files)')
    const check = dialog.querySelector('input[type=checkbox]') as HTMLInputElement
    check.click()
    check.dispatchEvent(new Event('change'))
    await flushPromises()
    Array.from(dialog.querySelectorAll('button')).find((b) => b.textContent?.includes('Skip'))!.click()
    expect(resolve).toHaveBeenCalledWith('skip', true)
  })

  it('offers merge / keep both / skip for a whole folder', () => {
    conflict(true)
    const text = document.querySelector('[role=alertdialog]')!.textContent || ''
    expect(text).toContain('Folder Already Exists')
    expect(text).toContain('Merge into existing folder')
    expect(text).toContain('4 files')
  })

  it('must be answered: Esc and the backdrop do not dismiss it', async () => {
    const { resolve, store } = conflict()
    const dialog = document.querySelector('[role=alertdialog]') as HTMLElement
    expect(dialog.getAttribute('aria-modal')).toBe('true')
    dialog.parentElement!.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }))
    dialog.parentElement!.click()
    await flushPromises()
    expect(resolve).not.toHaveBeenCalled()
    expect(store.activeConflict).not.toBeNull()
  })

  it('can abort the whole upload from the prompt', async () => {
    const { store } = conflict()
    const abortAll = vi.spyOn(store, 'abortAll')
    Array.from(document.querySelectorAll('button')).find((b) => b.textContent?.includes('Abort all uploads'))!.click()
    expect(abortAll).toHaveBeenCalled()
  })
})
