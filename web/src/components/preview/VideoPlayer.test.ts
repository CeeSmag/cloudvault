import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { mount, flushPromises, type VueWrapper } from '@vue/test-utils'
import VideoPlayer from './VideoPlayer.vue'
import { api } from '../../api/client'
import { usePinia, DESKTOP, file } from '../../test/helpers'

// A stand-in for hls.js that lets the test fire its error event.
type ErrorHandler = (event: string, data: unknown) => void
const hls = vi.hoisted(() => ({ onError: null as ErrorHandler | null, loaded: [] as string[] }))
vi.mock('hls.js', () => {
  class FakeHls {
    static isSupported() {
      return true
    }
    static Events = { ERROR: 'error', MANIFEST_PARSED: 'parsed' }
    static ErrorTypes = { MEDIA_ERROR: 'media', NETWORK_ERROR: 'network' }
    on(event: string, fn: ErrorHandler) {
      if (event === 'error') hls.onError = fn
    }
    loadSource(url: string) {
      hls.loaded.push(url)
    }
    attachMedia() {}
    recoverMediaError() {}
    destroy() {}
  }
  return { default: FakeHls }
})

let mounted: VueWrapper[] = []

async function play(name: string, meta: Record<string, unknown>) {
  vi.spyOn(api, 'getVideoInfo').mockResolvedValue(meta as never)
  const w = mount(VideoPlayer, { attachTo: document.body, props: { item: file(name, { mime_type: 'video/x-matroska' }) } })
  mounted.push(w)
  await flushPromises()
  return w
}

const noRoom = { fatal: true, type: 'network', response: { code: 507, text: '' } }

beforeEach(() => {
  usePinia(DESKTOP)
  hls.onError = null
  hls.loaded = []
  vi.spyOn(api, 'stopHLSStream').mockResolvedValue()
  vi.spyOn(HTMLMediaElement.prototype, 'play').mockResolvedValue()
  vi.spyOn(HTMLMediaElement.prototype, 'load').mockImplementation(() => {})
  vi.spyOn(HTMLMediaElement.prototype, 'pause').mockImplementation(() => {})
})

afterEach(() => {
  mounted.forEach((w) => w.unmount())
  mounted = []
  document.body.innerHTML = ''
})

describe('VideoPlayer on a server whose disk is full', () => {
  it('plays the file directly when it can, instead of a lower quality', async () => {
    // A big MP4 without fast start is streamed, but browsers can play it as it is.
    const w = await play('big.mp4', { can_direct_play: true, needs_stream: true })
    expect(hls.loaded).toHaveLength(1)
    hls.onError?.('error', noRoom)
    await flushPromises()
    expect(w.get('video').attributes('src')).toBe('/api/fs/raw?path=%2Fbig.mp4')
    expect(hls.loaded).toHaveLength(1) // no 720p attempt
  })

  it('says the disk is full when the file needs preparing', async () => {
    const w = await play('movie.mkv', { can_direct_play: false })
    hls.onError?.('error', noRoom)
    await flushPromises()
    expect(w.text()).toContain("server's disk is too full to prepare this video")
    expect(hls.loaded).toHaveLength(1)
  })

  it('still tries 720p after an ordinary stream failure', async () => {
    await play('movie.mkv', { can_direct_play: false })
    hls.onError?.('error', { fatal: true, type: 'network', response: { code: 500, text: '' } })
    await flushPromises()
    expect(hls.loaded).toHaveLength(2)
    expect(hls.loaded[1]).toContain('quality=720p')
  })
})
