import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { mount } from '@vue/test-utils'
import { nextTick } from 'vue'
import ContextMenu from './ContextMenu.vue'
import { usePinia, PHONE, DESKTOP, file, dir, touchEvent } from '../../test/helpers'

const base = {
  visible: true,
  x: 100,
  y: 100,
  item: null as ReturnType<typeof file> | null,
  currentPath: '/docs',
  hasClipboard: false,
  clipboardCount: 0,
  clipboardOp: null as 'copy' | 'cut' | null
}

function menu(props: Partial<typeof base> = {}) {
  return mount(ContextMenu, { attachTo: document.body, props: { ...base, ...props } })
}

/** The sheet (phones) and the menu (PC) are both in the DOM; CSS picks one. */
function labels(scope: 'sheet' | 'menu') {
  const root = document.querySelector(scope === 'sheet' ? '.sm\\:hidden' : '[class*="hidden"].sm\\:block')
  return Array.from(root?.querySelectorAll('button') ?? []).map((b) => b.textContent?.trim() || '')
}

afterEach(() => {
  document.body.innerHTML = ''
})

describe('item actions', () => {
  beforeEach(() => usePinia(DESKTOP))

  it('offers every action for a file, and emits the one chosen', async () => {
    const w = menu({ item: file('notes.md', { mime_type: 'text/markdown' }) })
    const text = document.body.textContent || ''
    for (const label of ['Preview', 'Download', 'Rename', 'Copy', 'Cut', 'Move to Trash', 'Properties']) {
      expect(text).toContain(label)
    }
    const buttons = Array.from(document.querySelectorAll('button'))
    buttons.find((b) => b.textContent?.includes('Rename'))!.click()
    expect(w.emitted('rename')).toHaveLength(1)
    expect(w.emitted('close')).toHaveLength(1)
  })

  it('says "Open Folder" and "Download as Zip" for a folder', () => {
    menu({ item: dir('Photos') })
    const text = document.body.textContent || ''
    expect(text).toContain('Open Folder')
    expect(text).toContain('Download as Zip')
  })

  it('offers "Optimize for Web" only for videos', () => {
    menu({ item: file('clip.mkv', { mime_type: 'video/x-matroska' }) })
    expect(document.body.textContent).toContain('Optimize for Web')
    document.body.innerHTML = ''
    menu({ item: file('a.txt', { mime_type: 'text/plain' }) })
    expect(document.body.textContent).not.toContain('Optimize for Web')
  })

  it('hides Preview for a file that cannot be shown in the browser', () => {
    menu({ item: file('setup.bin') })
    expect(document.body.textContent).not.toContain('Preview')
    expect(document.body.textContent).toContain('Download')
  })

  it('closes on Escape, and on a scroll once it has settled', async () => {
    vi.useFakeTimers()
    const w = menu({ item: file('a.txt') })
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }))
    expect(w.emitted('close')).toHaveLength(1)
    // A scroll in the moment it opened is the tap's own momentum: ignored.
    window.dispatchEvent(new Event('scroll'))
    expect(w.emitted('close')).toHaveLength(1)
    vi.advanceTimersByTime(400)
    window.dispatchEvent(new Event('scroll'))
    expect(w.emitted('close')).toHaveLength(2)
    vi.useRealTimers()
  })
})

describe('folder (empty space) actions', () => {
  beforeEach(() => usePinia(DESKTOP))

  it('offers uploads, new items, select all and refresh', () => {
    menu({ item: null })
    const text = document.body.textContent || ''
    for (const label of ['Upload Files', 'Upload Folder', 'New Folder', 'New File', 'Select All', 'Refresh', 'Folder Properties']) {
      expect(text).toContain(label)
    }
    expect(text).toContain('/docs')
  })

  it('shows Paste only when something was copied or cut', () => {
    menu({ item: null })
    expect(document.body.textContent).not.toContain('Paste')
    document.body.innerHTML = ''
    const w = menu({ item: null, hasClipboard: true, clipboardCount: 3, clipboardOp: 'cut' })
    expect(document.body.textContent).toContain('Paste (3 items)')
    Array.from(document.querySelectorAll('button')).find((b) => b.textContent?.includes('Paste'))!.click()
    expect(w.emitted('paste')).toHaveLength(1)
  })

  it('stays inside the window when opened near the bottom edge', async () => {
    // A long menu at the bottom-right corner of a 1440x900 window: it used
    // to be cut off because the size was guessed instead of measured.
    vi.spyOn(HTMLElement.prototype, 'getBoundingClientRect').mockReturnValue({
      width: 220, height: 420, top: 0, left: 0, right: 0, bottom: 0, x: 0, y: 0, toJSON: () => ({})
    } as DOMRect)
    const w = menu({ item: null, x: 1430, y: 880 })
    await nextTick()
    await nextTick()
    const el = document.querySelector('[style*="left"]') as HTMLElement
    expect(el.style.left).toBe('1212px') // 1440 - 220 - 8
    expect(el.style.top).toBe('472px') //  900 - 420 - 8
    w.unmount()
  })
})

describe('on a phone the same menu is a bottom sheet', () => {
  beforeEach(() => usePinia(PHONE))

  it('names the item, has a Cancel button and the same item actions', async () => {
    const w = menu({ item: file('song.mp3', { mime_type: 'audio/mpeg' }) })
    const sheet = labels('sheet')
    expect(sheet).toContain('Cancel')
    expect(sheet.join(' ')).toContain('Move to Trash')
    expect(document.body.textContent).toContain('song.mp3')
    Array.from(document.querySelectorAll('button')).find((b) => b.textContent?.trim() === 'Cancel')!.click()
    expect(w.emitted('close')).toHaveLength(1)
  })

  it('the folder sheet matches the PC menu (uploads, new file, select all, refresh)', () => {
    menu({ item: null, hasClipboard: true, clipboardCount: 2, clipboardOp: 'copy' })
    const sheet = labels('sheet').join(' | ')
    for (const label of ['Upload Files', 'Upload Folder', 'New Folder', 'New File', 'Paste (2 items)', 'Select All', 'Refresh', 'Folder Properties']) {
      expect(sheet).toContain(label)
    }
  })

  it('stays open while the list glides on under it', () => {
    vi.useFakeTimers()
    const w = menu({ item: file('a.txt') })
    vi.advanceTimersByTime(1000)
    window.dispatchEvent(new Event('scroll'))
    expect(w.emitted('close')).toBeUndefined()
    vi.useRealTimers()
  })

  it('a touch on the backdrop closes it and does not scroll the list behind', () => {
    const w = menu({ item: file('a.txt') })
    const backdrop = document.querySelector('.sm\\:hidden.fixed') as HTMLElement
    backdrop.dispatchEvent(touchEvent('touchstart', [{ x: 10, y: 10 }]))
    expect(w.emitted('close')).toHaveLength(1)
    const move = touchEvent('touchmove', [{ x: 10, y: 200 }])
    backdrop.dispatchEvent(move)
    expect(move.defaultPrevented).toBe(true)
  })
})
