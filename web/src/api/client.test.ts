import { describe, it, expect, vi } from 'vitest'
import { api, ApiError } from './client'

describe('api URL helpers', () => {
  it('encodes paths', () => {
    expect(api.getRawUrl('/a b/c&d.txt')).toBe('/api/fs/raw?path=%2Fa%20b%2Fc%26d.txt')
    expect(api.getThumbnailUrl('/p.png')).toBe('/api/fs/thumbnail?path=%2Fp.png')
  })
  it('sends one paths parameter per item so commas survive', () => {
    expect(api.getArchiveDownloadUrl(['/a,b.txt', '/c.txt'])).toBe('/api/fs/download?paths=%2Fa%2Cb.txt&paths=%2Fc.txt&zip=1')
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

describe('session expiry', () => {
  it('notifies the app once a request comes back 401', async () => {
    const { setUnauthorizedHandler } = await import('./client')
    const handler = vi.fn()
    setUnauthorizedHandler(handler)
    vi.stubGlobal('fetch', vi.fn(async () => new Response('', { status: 401 })))
    await api.listFiles('/').catch(() => {})
    expect(handler).toHaveBeenCalledTimes(1)
  })
  it('does not treat a blocked cross-site request (403) as logged out', async () => {
    const { setUnauthorizedHandler } = await import('./client')
    const handler = vi.fn()
    setUnauthorizedHandler(handler)
    vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify({ error: 'Cross-site request blocked' }), { status: 403 })))
    await expect(api.listFiles('/')).rejects.toMatchObject({ status: 403 })
    expect(handler).not.toHaveBeenCalled()
  })
})

describe('getContent', () => {
  it('reads the plain-text body the server sends (viewers/editor used to get "")', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => new Response('# Title\nbody', {
      status: 200, headers: { 'Content-Type': 'text/plain; charset=utf-8' }
    })))
    await expect(api.getContent('/notes.md')).resolves.toEqual({ content: '# Title\nbody' })
  })
  it('reports server errors', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify({ error: 'File not found', code: 'not_found', request_id: 'r-1' }), { status: 404 })))
    await expect(api.getContent('/x.md')).rejects.toMatchObject({
      message: 'File not found',
      status: 404,
      code: 'not_found',
      requestId: 'r-1'
    })
  })
})

describe('response validation and batch trash', () => {
  it('rejects unexpected HTML on JSON endpoints instead of returning {}', async () => {
    vi.stubGlobal(
      'fetch',
      vi.fn(async () => new Response('<html>502 Bad Gateway</html>', { status: 200, headers: { 'Content-Type': 'text/html' } }))
    )
    await expect(api.listFiles('/')).rejects.toMatchObject({ code: 'invalid_response', status: 200 })
  })

  it('sends a single POST /api/fs/batch request for batchMoveToTrash', async () => {
    const fetchMock = vi.fn(async () =>
      new Response(
        JSON.stringify({
          results: [
            { id: '0', ok: true },
            { id: '1', ok: false, error: 'Locked' }
          ]
        }),
        { status: 200, headers: { 'Content-Type': 'application/json' } }
      )
    )
    vi.stubGlobal('fetch', fetchMock)
    const res = await api.batchMoveToTrash(['/a.txt', '/b.txt'])
    expect(fetchMock).toHaveBeenCalledTimes(1)
    expect(res).toEqual({ moved: 1, failed: [{ path: '/b.txt', message: 'Locked' }] })
  })

  it('forwards If-Match header on conditional mutations', async () => {
    const fetchMock = vi.fn(async () =>
      new Response(JSON.stringify({ success: true, new_path: '/b.txt' }), {
        status: 200,
        headers: { 'Content-Type': 'application/json' }
      })
    )
    vi.stubGlobal('fetch', fetchMock)
    await api.renameItem('/a.txt', 'b.txt', '"etag-123"')
    const init = (fetchMock.mock.calls[0] as unknown[])[1] as RequestInit
    expect((init.headers as Record<string, string>)['If-Match']).toBe('"etag-123"')
  })
})
