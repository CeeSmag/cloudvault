import { describe, it, expect, vi, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import PropertiesModal from './PropertiesModal.vue'
import { usePinia, file } from '../../test/helpers'
import { api } from '../../api/client'
import * as clipboard from '../../utils/clipboard'

describe('PropertiesModal', () => {
  beforeEach(() => {
    usePinia()
  })

  it('loads detailed properties including SHA-256 checksum and copies it', async () => {
    const item = file('archive.tar.gz', { size: 4096, mime_type: 'application/gzip' })
    const sha = 'a'.repeat(64)
    vi.spyOn(api, 'getProperties').mockResolvedValueOnce({
      ...item,
      sha256: sha
    })
    const copySpy = vi.spyOn(clipboard, 'copyText').mockResolvedValueOnce(true)

    const wrapper = mount(PropertiesModal, {
      props: { item },
      global: { stubs: { teleport: true } }
    })
    await flushPromises()

    expect(wrapper.text()).toContain('archive.tar.gz')
    expect(wrapper.text()).toContain('application/gzip')
    expect(wrapper.text()).toContain(sha)

    const copyBtn = wrapper.findAll('button').find((b) => b.text().includes('Copy'))
    expect(copyBtn).toBeDefined()
    await copyBtn!.trigger('click')
    await flushPromises()

    expect(copySpy).toHaveBeenCalledWith(sha)
    expect(wrapper.text()).toContain('Copied')
  })

  it('falls back gracefully to item props when API properties request fails', async () => {
    const item = file('fallback.txt', { size: 512, mime_type: 'text/plain' })
    vi.spyOn(api, 'getProperties').mockRejectedValueOnce(new Error('500'))

    const wrapper = mount(PropertiesModal, {
      props: { item },
      global: { stubs: { teleport: true } }
    })
    await flushPromises()

    expect(wrapper.text()).toContain('fallback.txt')
    expect(wrapper.text()).toContain('512 bytes')
    expect(wrapper.text()).not.toContain('SHA-256 Checksum')
  })
})
