import { defineStore } from 'pinia'
import { ref, onScopeDispose } from 'vue'

const MOBILE_QUERY = '(max-width: 767px)'

export const useLayoutStore = defineStore('layout', () => {
  const isMobileSidebarOpen = ref<boolean>(false)
  const isMobile = ref<boolean>(window.innerWidth < 768)

  function toggleMobileSidebar() {
    isMobileSidebarOpen.value = !isMobileSidebarOpen.value
  }

  function closeMobileSidebar() {
    isMobileSidebarOpen.value = false
  }

  function applyMobile(mobile: boolean) {
    isMobile.value = mobile
    if (!mobile) {
      isMobileSidebarOpen.value = false
    }
  }

  // Prefer matchMedia (fires only when crossing the 768px breakpoint, zero
  // per-pixel work during window drags). Fall back to resize in headless test
  // environments (jsdom) where matchMedia is absent.
  if (typeof window.matchMedia === 'function') {
    const mql = window.matchMedia(MOBILE_QUERY)
    const onChange = (e: MediaQueryListEvent) => applyMobile(e.matches)
    mql.addEventListener('change', onChange)
    onScopeDispose(() => mql.removeEventListener('change', onChange))
  } else {
    const onResize = () => applyMobile(window.innerWidth < 768)
    window.addEventListener('resize', onResize)
    onScopeDispose(() => window.removeEventListener('resize', onResize))
  }

  return {
    isMobileSidebarOpen,
    isMobile,
    toggleMobileSidebar,
    closeMobileSidebar
  }
})
