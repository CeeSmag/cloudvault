import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { mount, flushPromises, type VueWrapper } from '@vue/test-utils'
import TrashView from './TrashView.vue'
import { api } from '../api/client'
import { router } from '../router'
import { useLayoutStore } from '../stores/layout'
import { useToastStore } from '../stores/toast'
import { usePinia, PHONE, DESKTOP, trashItem } from '../test/helpers'

let mounted: VueWrapper[] = []

async function trash() {
  const w = mount(TrashView, { attachTo: document.body, global: { plugins: [router] } })
  mounted.push(w)
  await flushPromises()
  return w
}

function dialogButton(label: string): HTMLButtonElement {
  const dialog = document.querySelector('[role=alertdialog]')
  const b = Array.from((dialog ?? document.body).querySelectorAll('button')).find((n) =>
    n.textContent?.trim().startsWith(label)
  )
  if (!b) throw new Error(`no button "${label}"`)
  return b as HTMLButtonElement
}

beforeEach(() => {
  usePinia(DESKTOP)
  vi.spyOn(api, 'checkAuth').mockResolvedValue(true)
  vi.spyOn(api, 'getStats').mockResolvedValue({} as never)
  vi.spyOn(api, 'listTrash').mockResolvedValue([trashItem('old.txt'), trashItem('Album', { is_dir: true })])
})

afterEach(() => {
  mounted.forEach((w) => w.unmount())
  mounted = []
  document.body.innerHTML = ''
})

describe('TrashView', () => {
  it('lists what is in the trash with its retention', async () => {
    const w = await trash()
    expect(w.text()).toContain('old.txt')
    expect(w.text()).toContain('Album')
    expect(w.text()).toContain('29d left')
    expect(w.text()).toContain('Trash Bin')
  })

  it('shows an empty state when there is nothing to restore', async () => {
    vi.spyOn(api, 'listTrash').mockResolvedValue([])
    const w = await trash()
    expect(w.text()).toContain('Trash is empty')
    expect(w.find('button:has(svg)').exists()).toBe(true)
    // Nothing to empty, so no Empty Trash button.
    expect(w.text()).not.toContain('Empty Trash')
  })

  it('explains a failed load and retries', async () => {
    vi.spyOn(api, 'listTrash').mockRejectedValue(new TypeError('Failed to fetch'))
    const w = await trash()
    expect(w.get('[role=alert]').text()).toContain("Can't reach CloudVault")
    vi.mocked(api.listTrash).mockResolvedValue([trashItem('old.txt')])
    await w.get('[role=alert] button').trigger('click')
    await flushPromises()
    expect(w.text()).toContain('old.txt')
  })

  it('restores an item and confirms where it went', async () => {
    const restore = vi.spyOn(api, 'restoreTrash').mockResolvedValue({ success: true, message: '' })
    const w = await trash()
    await w.get('button[aria-label="Restore old.txt"]').trigger('click')
    await flushPromises()
    expect(restore).toHaveBeenCalledWith('id-old.txt')
    expect(useToastStore().toasts.at(-1)?.message).toContain('Restored “old.txt” to /docs')
  })

  it('says why a restore failed instead of failing silently', async () => {
    vi.spyOn(api, 'restoreTrash').mockRejectedValue(new Error('already exists'))
    const w = await trash()
    await w.get('button[aria-label="Restore old.txt"]').trigger('click')
    await flushPromises()
    const toast = useToastStore().toasts.at(-1)!
    expect(toast.kind).toBe('error')
    expect(toast.message).toContain('already exists')
  })

  it('asks twice before deleting one item forever', async () => {
    const del = vi.spyOn(api, 'deleteTrashPermanently').mockResolvedValue({ success: true })
    const w = await trash()
    await w.get('button[aria-label="Delete old.txt permanently"]').trigger('click')
    await flushPromises()
    expect(document.querySelector('[role=alertdialog]')!.textContent).toContain('erased forever')
    dialogButton('Delete Forever').click()
    await flushPromises()
    expect(del).toHaveBeenCalledWith('id-old.txt')
    expect(useToastStore().toasts.at(-1)?.message).toContain('Deleted “old.txt” permanently')
  })

  it('can be backed out of without deleting anything', async () => {
    const del = vi.spyOn(api, 'deleteTrashPermanently')
    const w = await trash()
    await w.get('button[aria-label="Delete old.txt permanently"]').trigger('click')
    await flushPromises()
    dialogButton('Cancel').click()
    await flushPromises()
    expect(del).not.toHaveBeenCalled()
    expect(document.querySelector('[role=alertdialog]')).toBeNull()
  })

  it('empties the whole trash after a confirmation', async () => {
    const empty = vi.spyOn(api, 'emptyTrash').mockResolvedValue({ success: true })
    const w = await trash()
    await w.findAll('button').find((b) => b.text().includes('Empty'))!.trigger('click')
    await flushPromises()
    dialogButton('Empty Trash').click()
    await flushPromises()
    expect(empty).toHaveBeenCalled()
    expect(useToastStore().toasts.at(-1)?.message).toContain('Emptied the trash (2 items)')
  })

  it('shows the details of a trashed item, including where it came from', async () => {
    const w = await trash()
    await w.get('button[aria-label="Details for old.txt"]').trigger('click')
    await flushPromises()
    const dialog = document.querySelector('[role=dialog]')!
    expect(dialog.textContent).toContain('/docs/old.txt')
    expect(dialog.textContent).toContain('2 KB')
    expect(dialog.textContent).toContain('days remaining')
  })

  it('has the drawer button on a phone', async () => {
    usePinia(PHONE)
    const w = await trash()
    await w.get('button[aria-label="Open navigation menu"]').trigger('click')
    expect(useLayoutStore().isMobileSidebarOpen).toBe(true)
  })
})
