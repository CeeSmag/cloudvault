/**
 * Shared helpers for the component tests. The webapp has to work both with a
 * mouse on a PC and with a finger on a phone, so the tests drive the same
 * components twice: once at a desktop width with mouse events, once at a
 * phone width with touch events.
 */
import { vi } from 'vitest'
import { nextTick } from 'vue'
import { setActivePinia, createPinia } from 'pinia'
import { useLayoutStore } from '../stores/layout'
import type { FileItem, TrashItem } from '../types'

export const PHONE = { width: 390, height: 844 } // iPhone 14
export const DESKTOP = { width: 1440, height: 900 }

/** Set the window size and tell the app about it, as a rotation would. */
export function setViewport({ width, height }: { width: number; height: number }) {
  Object.defineProperty(window, 'innerWidth', { value: width, configurable: true, writable: true })
  Object.defineProperty(window, 'innerHeight', { value: height, configurable: true, writable: true })
  window.dispatchEvent(new Event('resize'))
}

/** Fresh store state for one test, at the given screen size. */
export function usePinia(viewport = DESKTOP) {
  setViewport(viewport)
  setActivePinia(createPinia())
  // The layout store reads the width when it is first used.
  useLayoutStore().isMobile = viewport.width < 768
  return useLayoutStore()
}

export function file(name: string, extra: Partial<FileItem> = {}): FileItem {
  return {
    name,
    path: '/' + name,
    is_dir: false,
    size: 1024,
    mime_type: '',
    created_at: 1_700_000_000_000,
    modified_at: 1_700_000_000_000,
    permissions: '-rw-r--r--',
    ...extra
  }
}

export function dir(name: string, extra: Partial<FileItem> = {}): FileItem {
  return file(name, { is_dir: true, size: 0, mime_type: 'inode/directory', item_count: 3, ...extra })
}

export function trashItem(name: string, extra: Partial<TrashItem> = {}): TrashItem {
  const now = Math.floor(Date.now() / 1000)
  return {
    id: 'id-' + name,
    name,
    original_path: '/docs/' + name,
    is_dir: false,
    size_bytes: 2048,
    deleted_at: now - 86400,
    expires_at: now + 29 * 86400,
    ...extra
  }
}

/** A touch event with the given finger positions (jsdom has no TouchEvent). */
export function touchEvent(type: string, points: { x: number; y: number }[]): Event {
  const list = points.map((p) => ({ clientX: p.x, clientY: p.y, identifier: 0 }))
  const e = new Event(type, { bubbles: true, cancelable: true })
  Object.defineProperty(e, 'touches', { value: type === 'touchend' ? [] : list })
  Object.defineProperty(e, 'changedTouches', { value: list })
  return e
}

/** Records every <a download> click, which is how the app downloads files. */
export function captureDownloads(): { href: string; download: string }[] {
  const clicks: { href: string; download: string }[] = []
  vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(function (this: HTMLAnchorElement) {
    clicks.push({ href: this.getAttribute('href') || '', download: this.download })
  })
  return clicks
}

/**
 * Real MouseEvents, because `detail` (the click counter the app uses to spot
 * a double click) is read-only and cannot be faked through `trigger`.
 */
export async function mouse(el: Element, type: string, init: MouseEventInit = {}): Promise<void> {
  el.dispatchEvent(new MouseEvent(type, { bubbles: true, cancelable: true, detail: 1, ...init }))
  await nextTick()
}

/** One tap / click. */
export function tap(el: Element, init: MouseEventInit = {}): Promise<void> {
  return mouse(el, 'click', { detail: 1, ...init })
}

/**
 * A full double tap / double click as a browser delivers it: a second click
 * carrying detail 2, followed by dblclick.
 */
export async function doubleTap(el: Element): Promise<void> {
  await mouse(el, 'click', { detail: 1 })
  await mouse(el, 'click', { detail: 2 })
  await mouse(el, 'dblclick', { detail: 2 })
}
