import { describe, it, expect, vi, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import CsvViewer from './CsvViewer.vue'
import { usePinia, file } from '../../test/helpers'
import { api } from '../../api/client'

describe('CsvViewer', () => {
  beforeEach(() => {
    usePinia()
  })

  it('parses quoted CSV rows and filters interactively', async () => {
    vi.spyOn(api, 'getContent').mockResolvedValueOnce({
      content: 'Name,Role,Note\nAlice,Admin,"Lead, Security"\nBob,User,"Reads ""docs"""\n'
    })

    const wrapper = mount(CsvViewer, {
      props: { item: file('team.csv', { mime_type: 'text/csv' }) }
    })
    await flushPromises()

    expect(wrapper.text()).toContain('(2 rows, 3 cols)')
    expect(wrapper.text()).toContain('Lead, Security')
    expect(wrapper.text()).toContain('Reads "docs"')

    await wrapper.find('input[type="text"]').setValue('alice')
    const rows = wrapper.findAll('tbody tr')
    expect(rows).toHaveLength(1)
    expect(rows[0].text()).toContain('Alice')
  })

  it('supports semicolon-delimited CSV and displays load errors cleanly', async () => {
    vi.spyOn(api, 'getContent').mockResolvedValueOnce({
      content: 'ColA;ColB\n10;20\n'
    })
    const okWrapper = mount(CsvViewer, {
      props: { item: file('euro.csv') }
    })
    await flushPromises()
    expect(okWrapper.text()).toContain('ColA')
    expect(okWrapper.text()).toContain('20')

    vi.spyOn(api, 'getContent').mockRejectedValueOnce(new Error('Unable to read CSV'))
    const errWrapper = mount(CsvViewer, {
      props: { item: file('broken.csv') }
    })
    await flushPromises()
    expect(errWrapper.text()).toContain('Unable to read CSV')
  })
})
