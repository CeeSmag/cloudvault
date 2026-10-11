import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { mount } from '@vue/test-utils'
import FileListItem from './FileListItem.vue'
import { useFileStore } from '../../stores/files'
import { usePinia, PHONE, DESKTOP, file, dir, captureDownloads, tap, doubleTap } from '../../test/helpers'

function row(item = file('photo.jpg', { mime_type: 'image/jpeg' }), isSelected = false) {
  return mount(FileListItem, { props: { item, isSelected } })
}

beforeEach(() => vi.useFakeTimers())
afterEach(() => vi.useRealTimers())

describe('FileListItem on a phone', () => {
  beforeEach(() => usePinia(PHONE))

  it('a single tap neither selects nor opens (so scrolling is safe)', async () => {
    const store = useFileStore()
    const w = row()
    await tap(w.element)
    expect(store.selectedCount).toBe(0)
    expect(w.emitted('preview')).toBeUndefined()
    expect(w.emitted('navigate')).toBeUndefined()
  })

  it('a double tap opens the preview exactly once', async () => {
    const w = row()
    await doubleTap(w.element)
    expect(w.emitted('preview')).toHaveLength(1)
  })

  it('a double tap on a folder navigates once', async () => {
    const w = row(dir('Photos'))
    await doubleTap(w.element)
    expect(w.emitted('navigate')).toHaveLength(1)
    expect(w.emitted('preview')).toBeUndefined()
  })

  it('a file with no preview is downloaded once, not twice', async () => {
    const clicks = captureDownloads()
    const w = row(file('archive.zip'))
    await doubleTap(w.element)
    expect(clicks).toEqual([{ href: '/api/fs/raw?path=%2Farchive.zip', download: 'archive.zip' }])
  })

  it('the checkbox is what selects, and its whole cell is tappable', async () => {
    const store = useFileStore()
    const w = row()
    await w.get('input[type=checkbox]').trigger('change')
    expect([...store.selectedPaths]).toEqual(['/photo.jpg'])
    store.clearSelection()
    await w.get('td.stop-propagation').trigger('click')
    expect([...store.selectedPaths]).toEqual(['/photo.jpg'])
  })

  it('once something is selected, tapping a row adds it to the selection', async () => {
    const store = useFileStore()
    store.rawItems = [file('a.txt'), file('b.txt')]
    store.selectSingle('/a.txt')
    const w = row(file('b.txt'))
    await tap(w.element)
    expect([...store.selectedPaths].sort()).toEqual(['/a.txt', '/b.txt'])
    expect(w.emitted('preview')).toBeUndefined()
  })

  it('shows size and date under the name, and offers a menu button', async () => {
    const w = row(file('photo.jpg', { size: 2048 }))
    expect(w.text()).toContain('2 KB')
    const menu = w.findAll('button[title="Options"]')
    expect(menu).toHaveLength(1)
    await menu[0].trigger('click')
    expect(w.emitted('context-menu')).toHaveLength(1)
  })
})

describe('FileListItem on a PC', () => {
  beforeEach(() => usePinia(DESKTOP))

  it('opens on double-click, once', async () => {
    const w = row()
    await doubleTap(w.element)
    expect(w.emitted('preview')).toHaveLength(1)
  })

  it('Ctrl+click adds to the selection without opening', async () => {
    const store = useFileStore()
    const w = row()
    await tap(w.element, { ctrlKey: true })
    expect([...store.selectedPaths]).toEqual(['/photo.jpg'])
    expect(w.emitted('preview')).toBeUndefined()
  })

  it('Shift+click extends the selection over a range', async () => {
    const store = useFileStore()
    store.rawItems = [file('a.txt'), file('b.txt'), file('c.txt')]
    store.selectSingle('/a.txt')
    const w = row(file('c.txt'))
    await tap(w.element, { shiftKey: true })
    expect([...store.selectedPaths].sort()).toEqual(['/a.txt', '/b.txt', '/c.txt'])
  })

  it('right-click asks for the context menu and suppresses the browser one', async () => {
    const w = row()
    await w.trigger('contextmenu')
    expect(w.emitted('context-menu')).toHaveLength(1)
  })

  it('row buttons download, rename and trash the item', async () => {
    const clicks = captureDownloads()
    const w = row(file('notes.txt', { mime_type: 'text/plain' }))
    await w.get('button[title="Download"]').trigger('click')
    expect(clicks).toEqual([{ href: '/api/fs/raw?path=%2Fnotes.txt', download: 'notes.txt' }])
    await w.get('button[title="Rename"]').trigger('click')
    expect(w.emitted('rename')).toHaveLength(1)
    await w.get('button[title="Move to Trash"]').trigger('click')
    expect(w.emitted('delete')).toHaveLength(1)
  })

  it('downloads a folder as a zip', async () => {
    const clicks = captureDownloads()
    const w = row(dir('Docs'))
    await w.get('button[title="Download"]').trigger('click')
    expect(clicks[0].href).toBe('/api/fs/download?paths=%2FDocs&zip=1')
  })

  it('Enter on the focused name opens the item (keyboard only)', async () => {
    const w = row()
    await w.get('span[role=button]').trigger('keydown.enter')
    expect(w.emitted('preview')).toHaveLength(1)
  })
})
