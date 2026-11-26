import { describe, it, expect, vi, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import RenameModal from './RenameModal.vue'
import { usePinia, file } from '../../test/helpers'
import { api } from '../../api/client'
import { useFileStore } from '../../stores/files'

describe('RenameModal', () => {
  beforeEach(() => {
    usePinia()
  })

  it('validates invalid names and refuses to call the API', async () => {
    const renameSpy = vi.spyOn(api, 'renameItem').mockResolvedValue({ success: true, new_path: '/renamed.txt' })
    const wrapper = mount(RenameModal, {
      props: { item: file('notes.txt') },
      global: { stubs: { teleport: true } }
    })

    await wrapper.find('input').setValue('../escape.txt')
    await wrapper.find('form').trigger('submit')
    await flushPromises()

    expect(wrapper.find('[role=alert]').text()).toContain('..')
    expect(renameSpy).not.toHaveBeenCalled()
  })

  it('closes without calling API when the name is unchanged', async () => {
    const renameSpy = vi.spyOn(api, 'renameItem').mockResolvedValue({ success: true, new_path: '/renamed.txt' })
    const wrapper = mount(RenameModal, {
      props: { item: file('notes.txt') },
      global: { stubs: { teleport: true } }
    })

    await wrapper.find('form').trigger('submit')
    await flushPromises()

    expect(renameSpy).not.toHaveBeenCalled()
    expect(wrapper.emitted('close')).toBeTruthy()
  })

  it('renames the item, refreshes the file store, and emits renamed + close', async () => {
    const renameSpy = vi.spyOn(api, 'renameItem').mockResolvedValue({ success: true, new_path: '/renamed.txt' })
    const fileStore = useFileStore()
    const refreshSpy = vi.spyOn(fileStore, 'refresh').mockResolvedValue(undefined)

    const wrapper = mount(RenameModal, {
      props: { item: file('notes.txt') },
      global: { stubs: { teleport: true } }
    })

    await wrapper.find('input').setValue('renamed.txt')
    await wrapper.find('form').trigger('submit')
    await flushPromises()

    expect(renameSpy).toHaveBeenCalledWith('/notes.txt', 'renamed.txt')
    expect(refreshSpy).toHaveBeenCalledTimes(1)
    expect(wrapper.emitted('renamed')?.[0]).toEqual(['renamed.txt'])
    expect(wrapper.emitted('close')).toBeTruthy()
  })

  it('displays API errors without closing', async () => {
    vi.spyOn(api, 'renameItem').mockRejectedValueOnce(new Error('Destination already exists'))
    const wrapper = mount(RenameModal, {
      props: { item: file('notes.txt') },
      global: { stubs: { teleport: true } }
    })

    await wrapper.find('input').setValue('conflict.txt')
    await wrapper.find('form').trigger('submit')
    await flushPromises()

    expect(wrapper.find('[role=alert]').text()).toBe('Destination already exists')
    expect(wrapper.emitted('close')).toBeFalsy()
  })
})
