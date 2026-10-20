import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import Sidebar from './Sidebar.vue'
import { api } from '../../api/client'
import { router } from '../../router'
import { useLayoutStore } from '../../stores/layout'
import { useToastStore } from '../../stores/toast'
import { usePinia, PHONE, DESKTOP, touchEvent } from '../../test/helpers'
import type { StorageStats } from '../../types'

const stats = (extra: Partial<StorageStats> = {}): StorageStats => ({
  vault_bytes: 5 * 1024 ** 3,
  disk_total_bytes: 100 * 1024 ** 3,
  disk_free_bytes: 80 * 1024 ** 3,
  disk_used_bytes: 20 * 1024 ** 3,
  disk_reserve_bytes: 10 * 1024 ** 3,
  upload_available_bytes: 70 * 1024 ** 3,
  storage_mode: 'max',
  storage_limit_bytes: 0,
  storage_used_bytes: 6 * 1024 ** 3,
  file_count: 42,
  dir_count: 7,
  trash_count: 3,
  ...extra
})

function sidebar() {
  return mount(Sidebar, { attachTo: document.body, global: { plugins: [router] } })
}

beforeEach(async () => {
  // A Pinia has to be active before the router guard runs; each describe
  // block then replaces it with one for its own screen size.
  usePinia(DESKTOP)
  vi.spyOn(api, 'checkAuth').mockResolvedValue(true)
  vi.spyOn(api, 'listFiles').mockResolvedValue([])
  vi.spyOn(api, 'getStats').mockResolvedValue(stats())
  await router.push('/')
})

afterEach(() => {
  document.body.innerHTML = ''
})

describe('Sidebar content', () => {
  beforeEach(() => usePinia(DESKTOP))

  it('shows the storage gauge, counts and the trash badge', async () => {
    const w = sidebar()
    await flushPromises()
    expect(w.text()).toContain('5 GB')
    expect(w.text()).toContain('42 files, 7 folders')
    expect(w.text()).toContain('100 GB')
    const bar = w.get('[style*="width"]')
    expect(bar.attributes('style')).toContain('20%') // 20 of 100 GB used
  })

  it('fills the bar up to the storage limit and says when it is full', async () => {
    vi.spyOn(api, 'getStats').mockResolvedValue(
      stats({ storage_mode: 'limit', storage_limit_bytes: 20 * 1024 ** 3, storage_used_bytes: 5 * 1024 ** 3 })
    )
    let w = sidebar()
    await flushPromises()
    expect(w.text()).toContain('20 GB limit')
    expect(w.get('[style*="width"]').attributes('style')).toContain('25%')
    expect(w.text()).not.toContain('Storage is full')
    w.unmount()

    vi.spyOn(api, 'getStats').mockResolvedValue(
      stats({
        storage_mode: 'limit',
        storage_limit_bytes: 20 * 1024 ** 3,
        storage_used_bytes: 20 * 1024 ** 3,
        upload_available_bytes: 0
      })
    )
    w = sidebar()
    await flushPromises()
    expect(w.text()).toContain('Storage is full')
    expect(w.get('[style*="width"]').attributes('style')).toContain('100%')
  })

  it('shows the Tailscale state and copies the address over plain HTTP', async () => {
    vi.spyOn(api, 'getStats').mockResolvedValue(
      stats({ tailscale: { online: true, description: '', url: 'https://cloudvault.example.ts.net' } })
    )
    // No navigator.clipboard on an http:// LAN origin.
    Object.defineProperty(navigator, 'clipboard', { value: undefined, configurable: true })
    Object.defineProperty(document, 'execCommand', { value: vi.fn().mockReturnValue(true), configurable: true })
    const w = sidebar()
    await flushPromises()
    expect(w.text()).toContain('Connected')
    expect(w.text()).toContain('cloudvault.example.ts.net')
    await w.get('button[title="Copy Tailscale Address"]').trigger('click')
    await flushPromises()
    expect(document.execCommand).toHaveBeenCalledWith('copy')
    expect(useToastStore().toasts).toHaveLength(0)
  })

  it('says so when copying is not possible at all', async () => {
    vi.spyOn(api, 'getStats').mockResolvedValue(
      stats({ tailscale: { online: false, description: '', url: 'https://cloudvault.example.ts.net' } })
    )
    Object.defineProperty(navigator, 'clipboard', { value: undefined, configurable: true })
    Object.defineProperty(document, 'execCommand', { value: vi.fn().mockReturnValue(false), configurable: true })
    const w = sidebar()
    await flushPromises()
    await w.get('button[title="Copy Tailscale Address"]').trigger('click')
    await flushPromises()
    expect(useToastStore().toasts[0].kind).toBe('error')
  })

  it('navigates between All Files and the trash', async () => {
    const push = vi.spyOn(router, 'push').mockResolvedValue()
    const w = sidebar()
    await flushPromises()
    const buttons = w.findAll('nav button')
    await buttons[1].trigger('click')
    expect(push).toHaveBeenCalledWith('/trash')
  })

  it('refreshes the numbers only while the tab is visible', async () => {
    vi.useFakeTimers()
    const w = sidebar()
    await flushPromises()
    const before = vi.mocked(api.getStats).mock.calls.length
    Object.defineProperty(document, 'hidden', { value: true, configurable: true })
    await vi.advanceTimersByTimeAsync(61_000)
    expect(vi.mocked(api.getStats).mock.calls.length).toBe(before)
    Object.defineProperty(document, 'hidden', { value: false, configurable: true })
    await vi.advanceTimersByTimeAsync(61_000)
    expect(vi.mocked(api.getStats).mock.calls.length).toBeGreaterThan(before)
    vi.useRealTimers()
    w.unmount()
  })
})

describe('Sidebar as a phone drawer', () => {
  beforeEach(() => usePinia(PHONE))

  it('is out of reach of Tab and screen readers while closed', async () => {
    const w = sidebar()
    await flushPromises()
    const aside = w.get('aside')
    expect(aside.attributes('inert')).toBeDefined()
    expect(aside.attributes('aria-hidden')).toBe('true')
    expect(aside.classes()).toContain('-translate-x-full')
  })

  it('slides in when opened and is reachable again', async () => {
    const layout = useLayoutStore()
    const w = sidebar()
    layout.toggleMobileSidebar()
    await w.vm.$nextTick()
    const aside = w.get('aside')
    expect(aside.attributes('inert')).toBeUndefined()
    expect(aside.classes()).toContain('translate-x-0')
  })

  it('closes on Escape, on the X button and on a tap outside', async () => {
    const layout = useLayoutStore()
    const w = sidebar()
    layout.isMobileSidebarOpen = true
    await w.vm.$nextTick()
    window.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }))
    expect(layout.isMobileSidebarOpen).toBe(false)

    layout.isMobileSidebarOpen = true
    await w.vm.$nextTick()
    await w.get('button[title="Close Menu"]').trigger('click')
    expect(layout.isMobileSidebarOpen).toBe(false)

    layout.isMobileSidebarOpen = true
    await w.vm.$nextTick()
    const backdrop = w.get('.fixed.inset-0')
    backdrop.element.dispatchEvent(touchEvent('touchstart', [{ x: 300, y: 300 }]))
    expect(layout.isMobileSidebarOpen).toBe(false)
  })

  it('closes itself after following a link', async () => {
    vi.spyOn(router, 'push').mockResolvedValue()
    const layout = useLayoutStore()
    const w = sidebar()
    layout.isMobileSidebarOpen = true
    await w.vm.$nextTick()
    await w.findAll('nav button')[1].trigger('click')
    expect(layout.isMobileSidebarOpen).toBe(false)
  })
})
