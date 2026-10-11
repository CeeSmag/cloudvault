import { describe, it, expect, vi, afterEach } from 'vitest'
import { copyText } from './clipboard'

const originalClipboard = navigator.clipboard

function setClipboard(value: unknown) {
  Object.defineProperty(navigator, 'clipboard', { value, configurable: true, writable: true })
}

afterEach(() => {
  setClipboard(originalClipboard)
  delete (document as unknown as { execCommand?: unknown }).execCommand
})

describe('copyText', () => {
  it('uses the clipboard API when the page is in a secure context', async () => {
    const writeText = vi.fn().mockResolvedValue(undefined)
    setClipboard({ writeText })
    await expect(copyText('cloudvault.example.ts.net')).resolves.toBe(true)
    expect(writeText).toHaveBeenCalledWith('cloudvault.example.ts.net')
  })

  it('falls back over plain HTTP, where navigator.clipboard does not exist', async () => {
    // How CloudVault is normally reached on the LAN: http://192.0.2.10:8080
    setClipboard(undefined)
    const execCommand = vi.fn().mockReturnValue(true)
    Object.defineProperty(document, 'execCommand', { value: execCommand, configurable: true, writable: true })
    await expect(copyText('abc123')).resolves.toBe(true)
    expect(execCommand).toHaveBeenCalledWith('copy')
    // The scratch textarea is cleaned up.
    expect(document.querySelectorAll('textarea')).toHaveLength(0)
  })

  it('falls back when the clipboard API rejects (document not focused)', async () => {
    setClipboard({ writeText: vi.fn().mockRejectedValue(new Error('NotAllowedError')) })
    Object.defineProperty(document, 'execCommand', { value: vi.fn().mockReturnValue(true), configurable: true, writable: true })
    await expect(copyText('abc123')).resolves.toBe(true)
  })

  it('reports failure so the UI can tell the user to copy by hand', async () => {
    setClipboard(undefined)
    Object.defineProperty(document, 'execCommand', { value: vi.fn().mockReturnValue(false), configurable: true, writable: true })
    await expect(copyText('abc123')).resolves.toBe(false)
  })

  it('does nothing for empty text', async () => {
    await expect(copyText('')).resolves.toBe(false)
  })
})
