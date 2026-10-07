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

  it('downloads each file normally, folders as their own zip', () => {
    const store = useFileStore()
    store.rawItems = [item('a.jpg'), item('b.pdf'), item('Docs', true)]
    store.selectAll()
    const w = mount(BatchActionBar)
    w.get('[aria-label="Download selected files"]').trigger('click')
    vi.advanceTimersByTime(2000)
    expect(clicked).toEqual(expect.arrayContaining([
      { href: '/api/fs/raw?path=%2Fa.jpg', download: 'a.jpg' },
      { href: '/api/fs/raw?path=%2Fb.pdf', download: 'b.pdf' },
      { href: '/api/fs/download?paths=%2FDocs', download: '' }
    ]))
    expect(clicked).toHaveLength(3)
  })

  it('still offers one zip for the whole selection', () => {
    const store = useFileStore()
    store.rawItems = [item('a.jpg'), item('b.pdf')]
    store.selectAll()
    const w = mount(BatchActionBar)
    w.get('[aria-label="Download selection as one zip file"]').trigger('click')
    expect(clicked).toEqual([{ href: '/api/fs/download?paths=%2Fa.jpg&paths=%2Fb.pdf', download: '' }])
  })

  it('hides Zip for a single plain file (Download is already direct)', () => {
    const store = useFileStore()
    store.rawItems = [item('a.jpg'), item('b.pdf')]
    store.selectSingle('/a.jpg')
    const w = mount(BatchActionBar)
    expect(w.find('[aria-label="Download selection as one zip file"]').exists()).toBe(false)
    expect(w.find('[aria-label="Download selected files"]').exists()).toBe(true)
  })
})
