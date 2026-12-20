import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { mount, flushPromises, type VueWrapper } from '@vue/test-utils'
import PreviewModal from './PreviewModal.vue'
import { api } from '../../api/client'
import { usePinia, DESKTOP, file, dir } from '../../test/helpers'

let mounted: VueWrapper[] = []

async function preview(item: ReturnType<typeof file>) {
  const w = mount(PreviewModal, { attachTo: document.body, props: { item } })
  mounted.push(w)
  await vi.dynamicImportSettled()
  await flushPromises()
  return w
}

beforeEach(() => {
  usePinia(DESKTOP)
  vi.spyOn(api, 'getContent').mockResolvedValue({ content: 'a,b\n1,2' })
  // jsdom has no media pipeline.
  vi.spyOn(HTMLMediaElement.prototype, 'play').mockResolvedValue()
  vi.spyOn(HTMLMediaElement.prototype, 'load').mockImplementation(() => {})
  vi.spyOn(HTMLMediaElement.prototype, 'pause').mockImplementation(() => {})
})

afterEach(() => {
  mounted.forEach((w) => w.unmount())
  mounted = []
  document.body.innerHTML = ''
})

describe('PreviewModal picks a viewer per file type', () => {
  it('images open in the lightbox', async () => {
    const w = await preview(file('photo.jpg', { mime_type: 'image/jpeg' }))
    expect(w.get('img').attributes('src')).toBe('/api/fs/raw?path=%2Fphoto.jpg')
  })

  it('videos open in the player, with the native controls', async () => {
    vi.spyOn(api, 'getVideoInfo').mockResolvedValue({} as never)
    const w = await preview(file('clip.mp4', { mime_type: 'video/mp4' }))
    const video = w.get('video')
    expect(video.attributes('controls')).toBeDefined()
    // playsinline keeps iPhones from taking the video fullscreen on play.
    expect(video.attributes('playsinline')).toBeDefined()
  })

  it('MKV videos stream on the fly via HLS and attach embedded subtitle tracks', async () => {
    vi.spyOn(api, 'getVideoInfo').mockResolvedValue({
      duration: 120,
      width: 1920,
      height: 1080,
      video_codec: 'h264',
      audio_codec: 'ac3',
      format_name: 'matroska,webm',
      bitrate: 5000000,
      is_faststart: false,
      can_direct_play: false,
      can_direct_remux: true,
      needs_stream: true,
      recommended: 'stream',
      subtitles: [{ index: 0, codec: 'subrip', language: 'en', title: 'English' }]
    })
    const stopSpy = vi.spyOn(api, 'stopHLSStream').mockResolvedValue()
    const w = await preview(file('movie.mkv', { mime_type: 'video/x-matroska' }))
    await flushPromises()
    const track = w.get('video track')
    expect(track.attributes('src')).toBe('/api/fs/video/subtitles?path=%2Fmovie.mkv&track=0')
    expect(track.attributes('label')).toBe('English (EN)')

    // Open stream mode dropdown and switch to Direct Play (Raw File)
    await w.get('button[title="Change video stream mode"]').trigger('click')
    const directBtn = w.findAll('button').find((b) => b.text().includes('Direct Play (Raw File)'))!
    expect(directBtn.text()).toContain('Unsupported')
    await directBtn.trigger('click')
    await flushPromises()

    // Should display the Direct Play Not Supported error card instead of silently reverting or hanging
    expect(w.text()).toContain('Direct Play Not Supported')
    expect(w.text()).toContain('Direct Play (Raw File) is not supported for .MKV files in your browser.')

    // Recover by clicking "Switch to Instant Stream (HLS)"
    const switchHlsBtn = w.findAll('button').find((b) => b.text().includes('Switch to Instant Stream (HLS)'))!
    await switchHlsBtn.trigger('click')
    await flushPromises()
    expect(w.text()).not.toContain('Direct Play Not Supported')

    w.unmount()
    expect(stopSpy).toHaveBeenCalledWith('/movie.mkv')
  })

  it('audio opens in the small player', async () => {
    const w = await preview(file('song.mp3', { mime_type: 'audio/mpeg' }))
    expect(w.get('audio').attributes('src')).toBe('/api/fs/raw?path=%2Fsong.mp3')
  })

  it('markdown is rendered, and can be switched to raw or edited', async () => {
    vi.spyOn(api, 'getContent').mockResolvedValue({ content: '# Title' })
    const w = await preview(file('notes.md', { mime_type: 'text/markdown' }))
    expect(w.get('article').html()).toContain('<h1')
    await w.findAll('button').find((b) => b.text() === 'Raw')!.trigger('click')
    expect(w.get('pre').text()).toBe('# Title')
    await w.findAll('button').find((b) => b.text().includes('Edit File'))!.trigger('click')
    await vi.dynamicImportSettled()
    await flushPromises()
    expect(w.find('textarea').exists()).toBe(true)
  })

  it('a CSV becomes a filterable table', async () => {
    vi.spyOn(api, 'getContent').mockResolvedValue({ content: 'name,qty\napples,3\npears,5' })
    const w = await preview(file('stock.csv', { mime_type: 'text/csv' }))
    expect(w.findAll('thead th').map((t) => t.text())).toEqual(['#', 'name', 'qty'])
    expect(w.findAll('tbody tr')).toHaveLength(2)
    await w.get('input[type=text]').setValue('pears')
    expect(w.findAll('tbody tr')).toHaveLength(1)
  })

  it('code and text open in the editor', async () => {
    vi.spyOn(api, 'getContent').mockResolvedValue({ content: 'package main' })
    const w = await preview(file('main.go', { mime_type: 'text/x-go' }))
    expect((w.get('textarea').element as HTMLTextAreaElement).value).toBe('package main')
  })

  it('anything else offers a download', async () => {
    const w = await preview(file('setup.bin'))
    expect(w.text()).toContain('No Preview Available')
    expect(w.get('a').attributes('href')).toBe('/api/fs/raw?path=%2Fsetup.bin')
    expect(w.get('a').attributes('download')).toBe('setup.bin')
  })

  it('is a labelled modal dialog', async () => {
    const w = await preview(file('photo.jpg', { mime_type: 'image/jpeg' }))
    expect(w.get('[role=dialog]').attributes('aria-modal')).toBe('true')
    expect(w.get('[role=dialog]').attributes('aria-label')).toContain('photo.jpg')
  })

  it('Esc closes it, but never while text is being typed', async () => {
    vi.spyOn(api, 'getContent').mockResolvedValue({ content: 'x' })
    const w = await preview(file('main.go'))
    const textarea = w.get('textarea').element
    textarea.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }))
    expect(w.emitted('close')).toBeUndefined()
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }))
    expect(w.emitted('close')).toHaveLength(1)
  })

  it('a folder is never previewed (the explorer opens it instead)', async () => {
    const w = await preview(dir('Photos'))
    expect(w.text()).toContain('No Preview Available')
  })
})
