import { describe, it, expect } from 'vitest'
import { parseCsvText } from './csv'

describe('parseCsvText (RFC 4180)', () => {
  it('handles quoted commas, escaped quotes, and embedded newlines', () => {
    const input = 'Name,Note\nAlice,"Line 1\nLine 2, with ""quotes"""\nBob,Plain\n'
    const parsed = parseCsvText(input)
    expect(parsed.headers).toEqual(['Name', 'Note'])
    expect(parsed.rows).toEqual([
      ['Alice', 'Line 1\nLine 2, with "quotes"'],
      ['Bob', 'Plain']
    ])
  })

  it('auto-detects semicolon and tab delimiters and strips UTF-8 BOM', () => {
    expect(parseCsvText('\uFEFFA;B\n1;2')).toEqual({ headers: ['A', 'B'], rows: [['1', '2']] })
    expect(parseCsvText('A\tB\n1\t2')).toEqual({ headers: ['A', 'B'], rows: [['1', '2']] })
  })
})
