import { describe, it, expect, vi, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import MarkdownViewer from './MarkdownViewer.vue'
import { api } from '../../api/client'
import { usePinia } from '../../test/helpers'

const item = { name: 'x.md', path: '/x.md', is_dir: false, size: 1, mime_type: 'text/markdown', created_at: 0, modified_at: 0, permissions: '' }

describe('MarkdownViewer', () => {
  beforeEach(() => {
    usePinia()
  })
  it('renders markdown but strips scripts and event handlers', async () => {
    vi.spyOn(api, 'getContent').mockResolvedValue({
      content: '# Title\n\n<script>alert(1)</script><img src=x onerror="alert(2)"><a href="javascript:alert(3)">x</a>'
    })
    const w = mount(MarkdownViewer, { props: { item } })
    await flushPromises()
    const html = w.find('article').html()
    expect(html).toContain('<h1')
    expect(html).not.toContain('<script')
    expect(html).not.toContain('onerror')
    expect(html).not.toContain('javascript:')
  })
})
