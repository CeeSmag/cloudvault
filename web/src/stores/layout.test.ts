import { describe, it, expect, beforeEach } from 'vitest'
import { setActivePinia, createPinia } from 'pinia'
import { useLayoutStore } from './layout'
import { setViewport, PHONE, DESKTOP } from '../test/helpers'

describe('layout store', () => {
  beforeEach(() => {
    setViewport(PHONE)
    setActivePinia(createPinia())
  })

  it('starts in phone mode on a narrow screen', () => {
    expect(useLayoutStore().isMobile).toBe(true)
  })

  it('follows rotation and window resizing', () => {
    const store = useLayoutStore()
    setViewport(DESKTOP)
    expect(store.isMobile).toBe(false)
    setViewport(PHONE)
    expect(store.isMobile).toBe(true)
  })

  it('opens and closes the drawer, and closes it when the screen gets wide', () => {
    const store = useLayoutStore()
    store.toggleMobileSidebar()
    expect(store.isMobileSidebarOpen).toBe(true)
    store.closeMobileSidebar()
    expect(store.isMobileSidebarOpen).toBe(false)
    store.toggleMobileSidebar()
    setViewport(DESKTOP)
    expect(store.isMobileSidebarOpen).toBe(false)
  })
})
