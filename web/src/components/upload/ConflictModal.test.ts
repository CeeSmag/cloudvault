import { describe, it, expect, vi, beforeEach } from 'vitest'
import { mount } from '@vue/test-utils'
import ConflictModal from './ConflictModal.vue'
import { usePinia, file } from '../../test/helpers'
import { useUploadStore } from '../../stores/upload'

describe('ConflictModal', () => {
  beforeEach(() => {
    usePinia()
  })

  it('renders nothing when no conflict is active', () => {
    const wrapper = mount(ConflictModal, { global: { stubs: { teleport: true } } })
    expect(wrapper.text()).toBe('')
  })

  it('resolves overwrite, rename, skip with applyToAll state and supports abortAll', async () => {
    const store = useUploadStore()
    const resolveSpy = vi.fn()
    const abortSpy = vi.spyOn(store, 'abortAll').mockImplementation(() => {})

    store.activeConflict = {
      item: {
        file: new File(['pdf-bytes'], 'duplicate.pdf', { type: 'application/pdf' }),
        targetPath: '/duplicate.pdf',
        name: 'duplicate.pdf',
        size: 2048,
        lastModified: 1_700_000_000_000,
        isFolder: false,
        existingItem: file('duplicate.pdf', { size: 1024 })
      },
      remainingCount: 3,
      resolve: resolveSpy
    }

    const wrapper = mount(ConflictModal, { global: { stubs: { teleport: true } } })
    expect(wrapper.text()).toContain('File Already Exists')
    expect(wrapper.text()).toContain('duplicate.pdf')
    expect(wrapper.text()).toContain('Apply to all remaining conflicts (3 files)')

    await wrapper.find('input[type="checkbox"]').setValue(true)
    const renameBtn = wrapper.findAll('button').find((b) => b.text().includes('Auto-rename'))
    await renameBtn!.trigger('click')
    expect(resolveSpy).toHaveBeenCalledWith('rename', true)

    const overwriteBtn = wrapper.findAll('button').find((b) => b.text().includes('Overwrite'))
    await overwriteBtn!.trigger('click')
    expect(resolveSpy).toHaveBeenCalledWith('overwrite', true)

    const skipBtn = wrapper.findAll('button').find((b) => b.text().includes('Skip this file'))
    await skipBtn!.trigger('click')
    expect(resolveSpy).toHaveBeenCalledWith('skip', true)

    const abortBtn = wrapper.findAll('button').find((b) => b.text().includes('Abort all uploads'))
    await abortBtn!.trigger('click')
    expect(abortSpy).toHaveBeenCalledTimes(1)
  })
})
