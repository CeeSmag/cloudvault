import { describe, it, expect, beforeEach, afterEach } from 'vitest'
import { mount } from '@vue/test-utils'
import ImageLightbox from './ImageLightbox.vue'
import { useFileStore } from '../../stores/files'
import { usePinia, PHONE, DESKTOP, file, touchEvent, mouse } from '../../test/helpers'

const photos = [file('a.jpg'), file('b.jpg'), file('c.png'), file('notes.txt')]

function lightbox(name = 'b.jpg') {
  const store = useFileStore()
  store.rawItems = photos
  return mount(ImageLightbox, { attachTo: document.body, props: { item: photos.find((p) => p.name === name)! } })
}

function transform(w: ReturnType<typeof lightbox>) {
  return w.get('img').attributes('style') || ''
}

/** A one-finger swipe across the stage. */
async function swipe(w: ReturnType<typeof lightbox>, fromX: number, toX: number, y = 400) {
  w.element.dispatchEvent(touchEvent('touchstart', [{ x: fromX, y }]))
  w.element.dispatchEvent(touchEvent('touchend', [{ x: toX, y }]))
  await w.vm.$nextTick()
}

afterEach(() => {
  document.body.innerHTML = ''
})

describe('ImageLightbox on a phone', () => {
  beforeEach(() => usePinia(PHONE))

  it('counts only the images in the folder', () => {
    expect(lightbox().text()).toContain('(2/3)')
  })

  it('swipes right for the previous image and left for the next', async () => {
    const w = lightbox()
    await swipe(w, 300, 60)
    expect(w.emitted('change-item')![0][0]).toMatchObject({ name: 'c.png' })
    await swipe(w, 60, 300)
    expect(w.emitted('change-item')![1][0]).toMatchObject({ name: 'a.jpg' })
  })

  it('ignores a short swipe and a mostly vertical one (page scrolling)', async () => {
    const w = lightbox()
    await swipe(w, 200, 170)
    w.element.dispatchEvent(touchEvent('touchstart', [{ x: 200, y: 100 }]))
    w.element.dispatchEvent(touchEvent('touchend', [{ x: 120, y: 500 }]))
    await w.vm.$nextTick()
    expect(w.emitted('change-item')).toBeUndefined()
  })

  it('does not swipe past the first or last image', async () => {
    const first = lightbox('a.jpg')
    await swipe(first, 60, 300)
    expect(first.emitted('change-item')).toBeUndefined()
    const last = lightbox('c.png')
    await swipe(last, 300, 60)
    expect(last.emitted('change-item')).toBeUndefined()
  })

  it('pinches to zoom', async () => {
    const w = lightbox()
    w.element.dispatchEvent(touchEvent('touchstart', [{ x: 100, y: 400 }, { x: 200, y: 400 }]))
    w.element.dispatchEvent(touchEvent('touchmove', [{ x: 50, y: 400 }, { x: 250, y: 400 }]))
    await w.vm.$nextTick()
    expect(transform(w)).toContain('scale(2)')
    expect(w.text()).toContain('200%')
  })

  it('drags the zoomed image around instead of swiping away from it', async () => {
    const w = lightbox()
    await w.get('button[title="Zoom In"]').trigger('click')
    await w.get('button[title="Zoom In"]').trigger('click')
    expect(transform(w)).toContain('scale(1.5)')
    w.element.dispatchEvent(touchEvent('touchstart', [{ x: 200, y: 400 }]))
    w.element.dispatchEvent(touchEvent('touchmove', [{ x: 260, y: 350 }]))
    await w.vm.$nextTick()
    expect(transform(w)).toContain('translate(60px, -50px)')
    w.element.dispatchEvent(touchEvent('touchend', [{ x: 260, y: 350 }]))
    await w.vm.$nextTick()
    expect(w.emitted('change-item')).toBeUndefined()
  })

  it('a double tap zooms in and out again, recentring the image', async () => {
    const w = lightbox()
    await mouse(w.get('img').element, 'dblclick')
    expect(transform(w)).toContain('scale(2)')
    await mouse(w.get('img').element, 'dblclick')
    expect(transform(w)).toContain('scale(1)')
    expect(transform(w)).toContain('translate(0px, 0px)')
  })

  it('keeps the image inside the visible area, not the browser chrome', () => {
    // dvh, not vh: the phone address bar must not cut the photo off.
    expect(lightbox().get('img').classes()).toContain('max-h-[85dvh]')
  })
})

describe('ImageLightbox on a PC', () => {
  beforeEach(() => usePinia(DESKTOP))

  it('steps through images with the arrow buttons and the arrow keys', async () => {
    const w = lightbox()
    await w.get('button[title="Next"]').trigger('click')
    expect(w.emitted('change-item')![0][0]).toMatchObject({ name: 'c.png' })
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowLeft' }))
    expect(w.emitted('change-item')![1][0]).toMatchObject({ name: 'a.jpg' })
  })

  it('zooms with the buttons and the keyboard, and resets with 0', async () => {
    const w = lightbox()
    await w.get('button[title="Zoom In"]').trigger('click')
    expect(transform(w)).toContain('scale(1.25)')
    window.dispatchEvent(new KeyboardEvent('keydown', { key: '-' }))
    await w.vm.$nextTick()
    expect(transform(w)).toContain('scale(1)')
    window.dispatchEvent(new KeyboardEvent('keydown', { key: '+' }))
    await w.vm.$nextTick()
    await w.get('button[aria-label="Reset zoom"]').trigger('click')
    expect(transform(w)).toContain('scale(1)')
  })

  it('never zooms out past a quarter or in past four times', async () => {
    const w = lightbox()
    for (let i = 0; i < 20; i++) await w.get('button[title="Zoom Out"]').trigger('click')
    expect(transform(w)).toContain('scale(0.25)')
    for (let i = 0; i < 40; i++) await w.get('button[title="Zoom In"]').trigger('click')
    expect(transform(w)).toContain('scale(4)')
  })

  it('rotates in quarter turns', async () => {
    const w = lightbox()
    await w.get('button[aria-label="Rotate 90 degrees"]').trigger('click')
    expect(transform(w)).toContain('rotate(90deg)')
  })

  it('drags a zoomed image with the mouse', async () => {
    const w = lightbox()
    await w.get('button[title="Zoom In"]').trigger('click')
    await mouse(w.get('img').element, 'mousedown', { clientX: 500, clientY: 400 })
    await mouse(window as unknown as Element, 'mousemove', { clientX: 540, clientY: 430 })
    expect(transform(w)).toContain('translate(40px, 30px)')
  })

  it('closes with Esc, the X button and offers a download', async () => {
    const w = lightbox()
    expect(w.get('a[download]').attributes('href')).toBe('/api/fs/raw?path=%2Fb.jpg')
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }))
    expect(w.emitted('close')).toHaveLength(1)
    await w.get('button[title="Close (Esc)"]').trigger('click')
    expect(w.emitted('close')).toHaveLength(2)
  })
})
