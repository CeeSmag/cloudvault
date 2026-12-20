import { describe, it, expect } from 'vitest'
import { sanitizeMarkdownHtml } from './sanitize'

describe('sanitizeMarkdownHtml', () => {
  it('strips same-origin form injection elements and attributes', () => {
    const dirty = '<form method="POST" action="/api/logout"><input name="x"><button formaction="/api/fs/trash">Go</button></form><p>Safe</p>'
    const clean = sanitizeMarkdownHtml(dirty)
    expect(clean).not.toContain('<form')
    expect(clean).not.toContain('<input')
    expect(clean).not.toContain('<button')
    expect(clean).not.toContain('formaction')
    expect(clean).toContain('<p>Safe</p>')
  })

  it('hardens external links and blocks same-origin /api/ links and images', () => {
    const dirty = '<a href="https://example.com">Docs</a><a href="/api/logout">Trap</a><img src="/api/fs/raw?path=/a">'
    const clean = sanitizeMarkdownHtml(dirty)
    expect(clean).toContain('rel="noopener noreferrer"')
    expect(clean).toContain('target="_blank"')
    expect(clean).not.toContain('/api/logout')
    expect(clean).not.toContain('/api/fs/raw')
  })
})
