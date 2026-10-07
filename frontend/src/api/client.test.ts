import { describe, it, expect, vi } from 'vitest'
import { api, ApiError } from './client'

describe('api URL helpers', () => {
  it('encodes paths', () => {
    expect(api.getRawUrl('/a b/c&d.txt')).toBe('/api/fs/raw?path=%2Fa%20b%2Fc%26d.txt')
    expect(api.getThumbnailUrl('/p.png')).toBe('/api/fs/thumbnail?path=%2Fp.png')
  })
  it('sends one paths parameter per item so commas survive', () => {
    expect(api.getArchiveDownloadUrl(['/a,b.txt', '/c.txt'])).toBe('/api/fs/download?paths=%2Fa%2Cb.txt&paths=%2Fc.txt')
  })
})

describe('request error handling', () => {
  it('surfaces the server error message', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify({ error: 'Invalid directory path', request_id: 'abc' }), {
      status: 400, headers: { 'Content-Type': 'application/json' }
    })))
    await expect(api.listFiles('/x')).rejects.toMatchObject({ message: 'Invalid directory path', status: 400 })
  })
  it('flags expired sessions', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => new Response('', { status: 401 })))
    const err = await api.listFiles('/').catch((e) => e)
    expect(err).toBeInstanceOf(ApiError)
    expect(err.status).toBe(401)
  })
})
