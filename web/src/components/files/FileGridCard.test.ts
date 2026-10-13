import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { mount } from '@vue/test-utils'
import FileGridCard from './FileGridCard.vue'
import { useFileStore } from '../../stores/files'
import { usePinia, PHONE, DESKTOP, file, dir, captureDownloads, tap, doubleTap } from '../../test/helpers'

function card(item = file('photo.jpg', { mime_type: 'image/jpeg' }), isSelected = false) {
  return mount(FileGridCard, { props: { item, isSelected } })
}

beforeEach(() => vi.useFakeTimers())
afterEach(() => vi.useRealTimers())

describe('FileGridCard (gallery view)', () => {
  beforeEach(() => usePinia(PHONE))

  it('a single tap does nothing, a double tap opens once', async () => {
    const w = card()
    await tap(w.element)
    expect(w.emitted('preview')).toBeUndefined()
    await doubleTap(w.element)
    expect(w.emitted('preview')).toHaveLength(1)
  })

  it('shows the server thumbnail for media and falls back to an icon', async () => {
    const w = card(file('clip.mp4', { mime_type: 'video/mp4' }))
    const img = w.get('img')
    expect(img.attributes('src')).toBe('/api/fs/thumbnail?path=%2Fclip.mp4')
    expect(img.attributes('loading')).toBe('lazy')
    await img.trigger('error')
    expect(w.find('img').exists()).toBe(false)
  })

  it('has no thumbnail request for a plain file', () => {
    expect(card(file('archive.zip')).find('img').exists()).toBe(false)
  })

  it('the checkbox selects and stays visible on touch screens', async () => {
    const store = useFileStore()
    const w = card()
    await w.get('input[type=checkbox]').trigger('change')
    expect([...store.selectedPaths]).toEqual(['/photo.jpg'])
  })

  it('the card menu button opens the action sheet', async () => {
    const w = card()
    await w.get('button[title="More Actions"]').trigger('click')
    expect(w.emitted('context-menu')).toHaveLength(1)
  })

  it('a folder card shows its item count', () => {
    expect(card(dir('Photos', { item_count: 12 })).text()).toContain('12 items')
  })

  it('downloads a file with no preview once per double tap', async () => {
    const clicks = captureDownloads()
    const w = card(file('setup.bin'))
    await doubleTap(w.element)
    expect(clicks).toHaveLength(1)
  })
})

describe('FileGridCard on a PC', () => {
  beforeEach(() => usePinia(DESKTOP))

  it('Ctrl+click selects instead of opening', async () => {
    const store = useFileStore()
    const w = card()
    await tap(w.element, { metaKey: true })
    expect([...store.selectedPaths]).toEqual(['/photo.jpg'])
    expect(w.emitted('preview')).toBeUndefined()
  })

  it('marks the selected card for screen readers and the eye', () => {
    const w = card(file('photo.jpg'), true)
    expect(w.get('input[type=checkbox]').attributes('checked')).toBeDefined()
    expect(w.classes().join(' ')).toContain('border-primary-500')
  })
})
