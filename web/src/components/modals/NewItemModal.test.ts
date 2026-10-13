import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import NewItemModal from './NewItemModal.vue'
import RenameModal from './RenameModal.vue'
import PropertiesModal from './PropertiesModal.vue'
import { api } from '../../api/client'
import { useFileStore } from '../../stores/files'
import { useToastStore } from '../../stores/toast'
import { usePinia, DESKTOP, file } from '../../test/helpers'

// These dialogs render into <body> through BaseDialog's teleport, so the
// tests read the document rather than the wrapper's own tree.
function submit() {
  document.querySelector('form')!.dispatchEvent(new Event('submit', { cancelable: true }))
  return flushPromises()
}

function field(): HTMLInputElement {
  return document.querySelector('input[type=text]') as HTMLInputElement
}

async function type(value: string) {
  field().value = value
  field().dispatchEvent(new Event('input'))
  await flushPromises()
}

function text(): string {
  return document.body.textContent || ''
}

function alertText(): string {
  return document.querySelector('[role=alert]')?.textContent || ''
}

function button(label: string): HTMLButtonElement {
  const b = Array.from(document.querySelectorAll('button')).find((n) => n.textContent?.trim() === label)
  if (!b) throw new Error(`no button "${label}" in: ${text()}`)
  return b as HTMLButtonElement
}

beforeEach(() => {
  usePinia(DESKTOP)
  vi.spyOn(api, 'listFiles').mockResolvedValue([])
  vi.spyOn(api, 'getStats').mockResolvedValue({} as never)
})

afterEach(() => {
  document.body.innerHTML = ''
})

describe('NewItemModal', () => {
  it('creates a folder in the open directory and says so', async () => {
    const create = vi.spyOn(api, 'createFolder').mockResolvedValue({ success: true, path: '/Trip' })
    useFileStore().currentPath = '/Photos'
    const w = mount(NewItemModal, { attachTo: document.body, props: { type: 'folder' } })
    await flushPromises()
    expect(document.activeElement).toBe(field())
    await type('  Trip  ')
    await submit()
    expect(create).toHaveBeenCalledWith('/Photos', 'Trip')
    expect(useToastStore().toasts.at(-1)?.message).toContain('Folder “Trip” created')
    expect(w.emitted('close')).toHaveLength(1)
  })

  it('creates a text file', async () => {
    const create = vi.spyOn(api, 'createFile').mockResolvedValue({ success: true, path: '/a.txt' })
    mount(NewItemModal, { attachTo: document.body, props: { type: 'file' } })
    await type('notes.txt')
    await submit()
    expect(create).toHaveBeenCalledWith('/', 'notes.txt')
  })

  it('refuses names the server would reject, before sending anything', async () => {
    const create = vi.spyOn(api, 'createFolder')
    mount(NewItemModal, { attachTo: document.body, props: { type: 'folder' } })
    for (const [name, message] of [['', 'Enter a name.'], ['../etc', '“..”'], ['a/b', '“/”']] as const) {
      await type(name)
      await submit()
      expect(alertText()).toContain(message)
      expect(create).not.toHaveBeenCalled()
    }
  })

  it('shows the server error and stays open', async () => {
    vi.spyOn(api, 'createFolder').mockRejectedValue(new Error('A file with that name already exists'))
    const w = mount(NewItemModal, { attachTo: document.body, props: { type: 'folder' } })
    await flushPromises()
    await type('Trip')
    await submit()
    expect(alertText()).toContain('already exists')
    expect(w.emitted('close')).toBeUndefined()
  })

  it('cannot be submitted twice', async () => {
    let release!: () => void
    vi.spyOn(api, 'createFolder').mockImplementation(
      () => new Promise((resolve) => (release = () => resolve({ success: true, path: '/x' })))
    )
    mount(NewItemModal, { attachTo: document.body, props: { type: 'folder' } })
    await type('Trip')
    await submit()
    await submit()
    expect(api.createFolder).toHaveBeenCalledTimes(1)
    expect(text()).toContain('Creating…')
    release()
    await flushPromises()
  })
})

describe('RenameModal', () => {
  it('preselects the name without its extension', async () => {
    mount(RenameModal, { attachTo: document.body, props: { item: file('holiday.jpeg') } })
    await flushPromises()
    const input = field()
    expect(input.value).toBe('holiday.jpeg')
    expect([input.selectionStart, input.selectionEnd]).toEqual([0, 7])
  })

  it('renames and confirms', async () => {
    const rename = vi.spyOn(api, 'renameItem').mockResolvedValue({ success: true, new_path: '/b.txt' })
    mount(RenameModal, { attachTo: document.body, props: { item: file('a.txt') } })
    await flushPromises()
    await type('b.txt')
    await submit()
    expect(rename).toHaveBeenCalledWith('/a.txt', 'b.txt')
    expect(useToastStore().toasts.at(-1)?.message).toContain('Renamed to “b.txt”')
  })

  it('just closes when the name did not change', async () => {
    const rename = vi.spyOn(api, 'renameItem')
    const w = mount(RenameModal, { attachTo: document.body, props: { item: file('a.txt') } })
    await flushPromises()
    await submit()
    expect(rename).not.toHaveBeenCalled()
    expect(w.emitted('close')).toHaveLength(1)
  })

  it('reports a rename that the server refused', async () => {
    vi.spyOn(api, 'renameItem').mockRejectedValue(new Error('Permission denied'))
    mount(RenameModal, { attachTo: document.body, props: { item: file('a.txt') } })
    await flushPromises()
    await type('b.txt')
    await submit()
    expect(alertText()).toContain('Permission denied')
  })
})

describe('PropertiesModal', () => {
  it('shows the server details and copies the checksum', async () => {
    vi.spyOn(api, 'getProperties').mockResolvedValue({
      ...file('a.txt', { mime_type: 'text/plain', size: 2048 }),
      sha256: 'deadbeef'
    } as never)
    Object.defineProperty(navigator, 'clipboard', { value: undefined, configurable: true })
    Object.defineProperty(document, 'execCommand', { value: vi.fn().mockReturnValue(true), configurable: true })
    mount(PropertiesModal, { attachTo: document.body, props: { item: file('a.txt') } })
    await flushPromises()
    expect(text()).toContain('text/plain')
    expect(text()).toContain('2 KB')
    expect(text()).toContain('deadbeef')
    button('Copy').click()
    await flushPromises()
    expect(document.execCommand).toHaveBeenCalledWith('copy')
    expect(text()).toContain('Copied')
  })

  it('falls back to what the listing knew when the request fails', async () => {
    vi.spyOn(api, 'getProperties').mockRejectedValue(new Error('nope'))
    mount(PropertiesModal, { attachTo: document.body, props: { item: file('a.txt', { size: 1024 }) } })
    await flushPromises()
    expect(text()).toContain('1 KB')
    expect(text()).toContain('-rw-r--r--')
  })
})
