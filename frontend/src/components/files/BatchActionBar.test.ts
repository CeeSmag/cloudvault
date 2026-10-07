import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { mount } from '@vue/test-utils'
import { setActivePinia, createPinia } from 'pinia'
import BatchActionBar from './BatchActionBar.vue'
import { useFileStore } from '../../stores/files'
import type { FileItem } from '../../types'

const item = (name: string, is_dir = false): FileItem => ({
  name, path: '/' + name, is_dir, size: 10, mime_type: '', created_at: 0, modified_at: 0, permissions: ''
})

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
