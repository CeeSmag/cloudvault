import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import Navbar from './Navbar.vue'
import { api } from '../../api/client'
import { router } from '../../router'
import { useFileStore } from '../../stores/files'
import { useUploadStore } from '../../stores/upload'
import { useLayoutStore } from '../../stores/layout'
import { usePinia, PHONE, DESKTOP, file } from '../../test/helpers'

function navbar() {
  return mount(Navbar, { attachTo: document.body, global: { plugins: [router] } })
}

beforeEach(async () => {
  vi.spyOn(api, 'checkAuth').mockResolvedValue(true)
  vi.spyOn(api, 'listFiles').mockResolvedValue([])
  vi.spyOn(api, 'getStats').mockResolvedValue({} as never)
  vi.spyOn(api, 'searchFiles').mockResolvedValue([file('found.txt')])
})

afterEach(() => {
  document.body.innerHTML = ''
  vi.useRealTimers()
})

describe('search', () => {
  beforeEach(() => usePinia(DESKTOP))

  it('sends one server search for a word typed letter by letter', async () => {
    vi.useFakeTimers()
    const w = navbar()
    const input = w.get('input[type=search]')
    for (const q of ['r', 're', 'rep', 'repo']) {
      await input.setValue(q)
    }
    expect(api.searchFiles).not.toHaveBeenCalled()
    await vi.advanceTimersByTimeAsync(300)
    expect(api.searchFiles).toHaveBeenCalledTimes(1)
    expect(api.searchFiles).toHaveBeenCalledWith('repo', '/', expect.any(AbortSignal))
  })

  it('keeps the typed text visible at once, for the "no matches" message', async () => {
    vi.useFakeTimers()
    const w = navbar()
    await w.get('input[type=search]').setValue('holiday')
    expect(useFileStore().searchQuery).toBe('holiday')
  })

  it('clearing the box reloads the folder instead of searching', async () => {
    const w = navbar()
    const store = useFileStore()
    await w.get('input[type=search]').setValue('x')
    await w.get('button[aria-label="Clear search"]').trigger('click')
    await flushPromises()
    expect(store.searchQuery).toBe('')
    expect(api.listFiles).toHaveBeenCalled()
  })
})

describe('breadcrumbs and navigation', () => {
  beforeEach(() => usePinia(DESKTOP))

  it('shows the whole path and jumps to any part of it', async () => {
    const store = useFileStore()
    store.currentPath = '/Projects/2026'
    const w = navbar()
    await flushPromises()
    const crumbs = w.get('nav[aria-label="Folder path"]').findAll('button')
    expect(crumbs.map((c) => c.text())).toEqual(['Home', 'Projects', '2026'])
    const spy = vi.spyOn(store, 'loadPath')
    await crumbs[1].trigger('click')
    expect(spy).toHaveBeenCalledWith('/Projects')
  })

  it('marks the open folder as the current location', async () => {
    useFileStore().currentPath = '/Projects'
    const w = navbar()
    await flushPromises()
    const crumbs = w.get('nav[aria-label="Folder path"]').findAll('button')
    expect(crumbs[1].attributes('aria-current')).toBe('location')
  })
})

describe('desktop toolbar', () => {
  beforeEach(() => usePinia(DESKTOP))

  it('switches between list and grid, and remembers the choice', async () => {
    const w = navbar()
    const store = useFileStore()
    await w.get('button[aria-label="Grid view"]').trigger('click')
    expect(store.viewMode).toBe('grid')
    expect(localStorage.getItem('cloudvault_view_mode')).toBe('grid')
    await w.get('button[aria-label="List view"]').trigger('click')
    expect(store.viewMode).toBe('list')
  })

  it('sorts by any of the eight orders from one menu', async () => {
    const w = navbar()
    const store = useFileStore()
    await w.get('button[aria-label^="Sort files"]').trigger('click')
    const options = w.findAll('button').filter((b) => b.text().includes('File Size (Largest first)'))
    expect(options.length).toBeGreaterThan(0)
    await options[0].trigger('click')
    expect(store.sortKey).toBe('size')
    expect(store.sortOrder).toBe('desc')
  })

  it('creates folders and files, refreshes and signs out', async () => {
    const w = navbar()
    await w.get('button[title="Create Folder"]').trigger('click')
    expect(w.emitted('new-folder')).toHaveLength(1)
    await w.get('button[title="Create Text File"]').trigger('click')
    expect(w.emitted('new-file')).toHaveLength(1)
    await w.get('button[aria-label="Refresh folder"]').trigger('click')
    expect(api.listFiles).toHaveBeenCalled()
    const logout = vi.spyOn(api, 'logout').mockResolvedValue()
    const push = vi.spyOn(router, 'push').mockResolvedValue()
    await w.get('button[aria-label="Lock and sign out"]').trigger('click')
    await flushPromises()
    expect(logout).toHaveBeenCalled()
    expect(push).toHaveBeenCalledWith('/login')
    push.mockRestore()
    logout.mockRestore()
  })

  it('queues the chosen files for upload', async () => {
    const w = navbar()
    const upload = useUploadStore()
    const spy = vi.spyOn(upload, 'enqueueFiles').mockResolvedValue()
    const input = w.get('input[type=file]:not([webkitdirectory])')
    const f = new File(['x'], 'photo.jpg')
    Object.defineProperty(input.element, 'files', { value: [f], configurable: true })
    await input.trigger('change')
    expect(spy).toHaveBeenCalledWith([f], '/')
  })
})

describe('phone toolbar', () => {
  beforeEach(() => usePinia(PHONE))

  it('the hamburger opens the drawer', async () => {
    const w = navbar()
    await w.get('button[aria-label="Open navigation menu"]').trigger('click')
    expect(useLayoutStore().isMobileSidebarOpen).toBe(true)
  })

  it('the search icon opens a full-width bar and focuses it', async () => {
    const w = navbar()
    await w.get('button[aria-label="Search"]').trigger('click')
    await flushPromises()
    const field = w.get('input[aria-label="Search files"]')
    expect(document.activeElement).toBe(field.element)
    // 16px text, so iOS does not zoom the page when the field is focused.
    expect(field.classes()).toContain('text-base')
  })

  it('offers an up-one-folder button only below the root', async () => {
    const store = useFileStore()
    const w = navbar()
    expect(w.find('button[aria-label="Go up one folder"]').exists()).toBe(false)
    store.currentPath = '/a/b'
    await w.vm.$nextTick()
    const spy = vi.spyOn(store, 'loadPath')
    await w.get('button[aria-label="Go up one folder"]').trigger('click')
    expect(spy).toHaveBeenCalledWith('/a')
  })

  it('puts the desktop-only actions in the overflow menu', async () => {
    const w = mount(Navbar, { attachTo: document.body, global: { plugins: [router] } })
    await w.get('button[aria-label="More options"]').trigger('click')
    const text = document.body.textContent || ''
    for (const label of ['New Folder', 'New File', 'Upload Folder', 'Sort By', 'Switch View Mode', 'Refresh Directory', 'Lock & Logout']) {
      expect(text).toContain(label)
    }
    w.unmount()
  })

  it('the sort sheet applies an order and closes', async () => {
    const w = mount(Navbar, { attachTo: document.body, global: { plugins: [router] } })
    const store = useFileStore()
    await w.get('button[aria-label="More options"]').trigger('click')
    const sortBy = Array.from(document.querySelectorAll('button')).find((b) => b.textContent?.includes('Sort By'))!
    sortBy.click()
    await w.vm.$nextTick()
    const option = Array.from(document.querySelectorAll('button')).find((b) => b.textContent?.includes('Name (Z to A)'))!
    option.click()
    await w.vm.$nextTick()
    expect(store.sortKey).toBe('name')
    expect(store.sortOrder).toBe('desc')
    w.unmount()
  })
})
