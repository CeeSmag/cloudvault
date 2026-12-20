import { describe, it, expect } from 'vitest'
import fc from 'fast-check'
import { formatBytes, getFileCategory, validateItemName, errorMessage } from './index'

describe('format and upload property-based invariants (fast-check)', () => {
  it('formatBytes always returns a non-empty "<number> <unit>" string for finite numbers', () => {
    fc.assert(
      fc.property(
        fc.double({ min: -1e9, max: 1e15, noNaN: true, noDefaultInfinity: true }),
        fc.integer({ min: -2, max: 4 }),
        (bytes, decimals) => {
          const out = formatBytes(bytes, decimals)
          expect(out).toMatch(/^\d+(\.\d+)? (B|KB|MB|GB|TB|PB)$/)
        }
      )
    )
  })

  it('validateItemName always rejects path separators, NUL bytes, and ".." segments', () => {
    fc.assert(
      fc.property(
        fc.string({ minLength: 0, maxLength: 60 }),
        fc.constantFrom('/', '\\', '\0', '..'),
        fc.string({ minLength: 0, maxLength: 60 }),
        (prefix, bad, suffix) => {
          const msg = validateItemName(`${prefix}${bad}${suffix}`)
          expect(msg).not.toBeNull()
        }
      )
    )
  })

  it('validateItemName accepts ordinary ASCII filenames up to 255 bytes', () => {
    const safeChar = fc.constantFrom(
      ...'abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_- '
    )
    fc.assert(
      fc.property(
        fc.string({ unit: safeChar, minLength: 1, maxLength: 120 }).filter((s) => s.trim().length > 0),
        (name) => {
          expect(validateItemName(name)).toBeNull()
        }
      )
    )
  })

  it('getFileCategory always classifies directories as "folder" regardless of name or mime', () => {
    fc.assert(
      fc.property(fc.string(), fc.string(), (name, mime) => {
        expect(getFileCategory({ name, is_dir: true, mime_type: mime })).toBe('folder')
      })
    )
  })

  it('errorMessage always returns a non-empty string for any thrown value', () => {
    fc.assert(
      fc.property(fc.anything(), (thrown) => {
        const msg = errorMessage(thrown, 'Fallback error')
        expect(typeof msg).toBe('string')
        expect(msg.length).toBeGreaterThan(0)
      })
    )
  })
})
