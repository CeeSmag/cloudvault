import { describe, it, expect, beforeEach } from 'vitest'
import { setActivePinia, createPinia } from 'pinia'
import { useSelectionStore } from './selection'
import type { FileItem } from '../types'

const item = (name: string): FileItem => ({
  name,
  path: '/' + name,
  is_dir: false,
  size: 10,
  mime_type: 'text/plain',
  created_at: 0,
  modified_at: 0,
  permissions: ''
})

describe('selection store', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
  })

  it('toggles single items, ctrl-toggles, and clears', () => {
    const store = useSelectionStore()
    const list = [item('a'), item('b'), item('c')]

    store.toggleSelect('/a', list)
    expect(store.selectedCount).toBe(1)
    store.toggleSelect('/b', list, { ctrlKey: true } as MouseEvent)
    expect([...store.selectedPaths].sort()).toEqual(['/a', '/b'])
    store.toggleSelect('/a', list)
    expect([...store.selectedPaths]).toEqual(['/b'])

    store.removeSelected('/b')
    expect(store.selectedCount).toBe(0)
  })

  it('extends range selection with Shift in both directions', () => {
    const store = useSelectionStore()
    const list = [item('a'), item('b'), item('c'), item('d')]

    store.selectSingle('/c')
    store.toggleSelect('/a', list, { shiftKey: true } as MouseEvent)
    expect([...store.selectedPaths].sort()).toEqual(['/a', '/b', '/c'])

    store.clearSelection()
    expect(store.selectedCount).toBe(0)
    expect(store.lastSelectedPath).toBeNull()
  })

  it('selects and deselects all items', () => {
    const store = useSelectionStore()
    const list = [item('a'), item('b')]

    store.selectAll(list)
    expect(store.selectedCount).toBe(2)
    store.selectAll(list)
    expect(store.selectedCount).toBe(0)
  })

  it('manages copy/cut clipboard and partial retention', () => {
    const store = useSelectionStore()
    const list = [item('a'), item('b')]

    // Empty selection does not overwrite clipboard
    store.copySelected()
    expect(store.clipboard).toEqual({ op: null, paths: [] })

    store.selectAll(list)
    store.cutSelected()
    expect(store.clipboard).toEqual({ op: 'cut', paths: ['/a', '/b'] })

    store.retainClipboardPaths(new Set(['/b']))
    expect(store.clipboard).toEqual({ op: 'cut', paths: ['/b'] })

    store.setClipboard('copy', ['/a'])
    expect(store.clipboard).toEqual({ op: 'copy', paths: ['/a'] })

    store.clearClipboard()
    expect(store.clipboard).toEqual({ op: null, paths: [] })
  })
})
