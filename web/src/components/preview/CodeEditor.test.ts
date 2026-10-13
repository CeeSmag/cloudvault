import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import CodeEditor from './CodeEditor.vue'
import { api } from '../../api/client'
import { usePinia, DESKTOP, file } from '../../test/helpers'

const item = file('notes.txt', { mime_type: 'text/plain' })

function editor() {
  return mount(CodeEditor, { attachTo: document.body, props: { item } })
}

function ctrlS() {
  window.dispatchEvent(new KeyboardEvent('keydown', { key: 's', ctrlKey: true }))
}

beforeEach(() => {
  usePinia(DESKTOP)
  vi.spyOn(api, 'getContent').mockResolvedValue({ content: 'hello' })
})

afterEach(() => {
  document.body.innerHTML = ''
})

describe('CodeEditor', () => {
  it('loads the file and saves changes with the button', async () => {
    const save = vi.spyOn(api, 'saveContent').mockResolvedValue({ success: true })
    const w = editor()
    await flushPromises()
    expect((w.get('textarea').element as HTMLTextAreaElement).value).toBe('hello')
    await w.get('textarea').setValue('hello world')
    expect(w.find('[title="Unsaved changes"]').exists()).toBe(true)
    await w.findAll('button').find((b) => b.text().includes('Save'))!.trigger('click')
    await flushPromises()
    expect(save).toHaveBeenCalledWith('/notes.txt', 'hello world')
    expect(w.text()).toContain('Saved!')
  })

  it('saves with Ctrl+S', async () => {
    const save = vi.spyOn(api, 'saveContent').mockResolvedValue({ success: true })
    const w = editor()
    await flushPromises()
    await w.get('textarea').setValue('changed')
    ctrlS()
    await flushPromises()
    expect(save).toHaveBeenCalledTimes(1)
  })

  it('stops listening for Ctrl+S once it is closed', async () => {
    const save = vi.spyOn(api, 'saveContent').mockResolvedValue({ success: true })
    const w = editor()
    await flushPromises()
    await w.get('textarea').setValue('changed')
    w.unmount()
    ctrlS()
    await flushPromises()
    expect(save).not.toHaveBeenCalled()
  })

  it('does not save an unchanged file', async () => {
    const save = vi.spyOn(api, 'saveContent')
    const w = editor()
    await flushPromises()
    ctrlS()
    await flushPromises()
    expect(save).not.toHaveBeenCalled()
    expect(w.findAll('button').find((b) => b.text().includes('Save'))!.attributes('disabled')).toBeDefined()
  })

  it('shows why a save failed and keeps the text', async () => {
    vi.spyOn(api, 'saveContent').mockRejectedValue(new Error('Permission denied'))
    const w = editor()
    await flushPromises()
    await w.get('textarea').setValue('changed')
    ctrlS()
    await flushPromises()
    expect(w.text()).toContain('Permission denied')
    expect((w.get('textarea').element as HTMLTextAreaElement).value).toBe('changed')
  })

  it('asks before throwing away unsaved edits', async () => {
    const w = editor()
    await flushPromises()
    await w.get('textarea').setValue('changed')
    await w.get('button[aria-label="Close editor"]').trigger('click')
    await flushPromises()
    expect(w.emitted('close')).toBeUndefined()
    const dialog = document.querySelector('[role=alertdialog]')!
    expect(dialog.textContent).toContain('unsaved changes')
    Array.from(dialog.querySelectorAll('button')).find((b) => b.textContent?.includes('Keep editing'))!.click()
    await flushPromises()
    expect(w.emitted('close')).toBeUndefined()

    await w.get('button[aria-label="Close editor"]').trigger('click')
    await flushPromises()
    Array.from(document.querySelectorAll('button')).find((b) => b.textContent?.trim() === 'Discard')!.click()
    await flushPromises()
    expect(w.emitted('close')).toHaveLength(1)
  })

  it('closes straight away when nothing was changed', async () => {
    const w = editor()
    await flushPromises()
    await w.get('button[aria-label="Close editor"]').trigger('click')
    expect(w.emitted('close')).toHaveLength(1)
  })

  it('says why the file could not be read', async () => {
    vi.spyOn(api, 'getContent').mockRejectedValue(new Error('File not found'))
    const w = editor()
    await flushPromises()
    expect(w.text()).toContain('File not found')
  })

  it('toggles word wrap, which long lines need on a phone', async () => {
    const w = editor()
    await flushPromises()
    expect(w.get('textarea').attributes('wrap')).toBe('soft')
    await w.get('button[title="Toggle Word Wrap"]').trigger('click')
    expect(w.get('textarea').attributes('wrap')).toBe('off')
  })
})
