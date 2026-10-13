import { describe, it, expect } from 'vitest'
import { errorMessage, formatBytes, getFileCategory, isPreviewable } from './index'
import { ApiError } from '../api/client'

describe('formatBytes', () => {
  it('formats sizes with binary units', () => {
    expect(formatBytes(0)).toBe('0 B')
    expect(formatBytes(-5)).toBe('0 B')
    expect(formatBytes(1536)).toBe('1.5 KB')
    expect(formatBytes(5 * 1024 ** 3)).toBe('5 GB')
  })
})

describe('getFileCategory', () => {
  const f = (name: string, is_dir = false) => ({ name, is_dir })
  it('classifies by extension', () => {
    expect(getFileCategory(f('docs', true))).toBe('folder')
    expect(getFileCategory(f('a.JPG'))).toBe('image')
    expect(getFileCategory(f('clip.mkv'))).toBe('video')
    expect(getFileCategory(f('notes.md'))).toBe('markdown')
    expect(getFileCategory(f('main.go'))).toBe('code')
    expect(getFileCategory(f('report.pdf'))).toBe('pdf')
    expect(getFileCategory(f('blob'))).toBe('binary')
  })
  it('only marks viewable files as previewable', () => {
    const base = { path: '/x', size: 1, mime_type: '', created_at: 0, modified_at: 0, permissions: '' }
    expect(isPreviewable({ ...base, name: 'a.png', is_dir: false })).toBe(true)
    expect(isPreviewable({ ...base, name: 'a.zip', is_dir: false })).toBe(false)
    expect(isPreviewable({ ...base, name: 'dir', is_dir: true })).toBe(false)
  })
})

describe('errorMessage', () => {
  it('prefers the server message', () => {
    expect(errorMessage(new ApiError('Name already exists', 409), 'x')).toBe('Name already exists')
  })
  it('explains network failures', () => {
    expect(errorMessage(new TypeError('Failed to fetch'))).toMatch(/Can't reach CloudVault/)
  })
  it('falls back for unknown values', () => {
    expect(errorMessage('boom', 'Upload failed')).toBe('Upload failed')
    expect(errorMessage(undefined)).toMatch(/Something went wrong/)
  })
})

describe('validateItemName', () => {
  it('accepts normal names', async () => {
    const { validateItemName } = await import('./index')
    expect(validateItemName('Invoices 2026')).toBeNull()
    expect(validateItemName('notes.v2.txt')).toBeNull()
  })
  it('explains what is wrong', async () => {
    const { validateItemName } = await import('./index')
    expect(validateItemName('   ')).toMatch(/Enter a name/)
    expect(validateItemName('a/b')).toMatch(/“\/”/)
    expect(validateItemName('a\\b')).toMatch(/“\/”/)
    expect(validateItemName('..')).toMatch(/“\.\.”/)
    expect(validateItemName('x'.repeat(256))).toMatch(/too long/)
  })
})
